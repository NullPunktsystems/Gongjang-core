package license

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Feature enumerates commercial capabilities gated behind a verified .nplic license.
type Feature string

const (
	FeatureNeural          Feature = "neural_surrogates"
	FeatureCodeToPCB       Feature = "code_to_pcb"
	FeatureMCP             Feature = "mcp_automation"
	FeatureOEMCatalog      Feature = "oem_catalog"
	FeatureCollabServer    Feature = "collab_server"
	FeatureLocalPeerCollab Feature = "local_peer_collab"
)

// ProMaxLocalPeers is the hard concurrent peer cap for Pro/TrialPro local
// LAN/SSH-tunnel collaboration mode (zero hosted Enterprise server).
const ProMaxLocalPeers = 3

// EvalWatermarkText is the mandatory ASME Y14.5 / CAM evaluation banner stamped
// onto UTF-8 fabrication outputs when Status.RequiresWatermark() is true.
const EvalWatermarkText = "EVALUATION — NOT FOR COMMERCIAL FABRICATION"

// EvalWatermarkASCII is the pure 7-bit ASCII evaluation banner stamped onto
// strict-ASCII CAD/CAM formats (ISO 10303-21 STEP and RS-274X Gerber).
const EvalWatermarkASCII = "EVALUATION - NOT FOR COMMERCIAL FABRICATION"

// ErrLocked is the sentinel wrapped by ErrFeatureLocked for errors.Is checks.
var ErrLocked = errors.New("license: feature locked")

// Allows reports whether st authorizes execution of commercial feature f.
// Public Free Evaluation Mode (unlicensed/expired/invalid) blocks all commercial
// features while keeping parametric CAD/PCB modeling and deterministic physics unlocked.
// FeatureCollabServer additionally requires Payload.ServerEnabled == true and Seats >= 1.
func (st Status) Allows(f Feature) bool {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return false
	}
	switch f {
	case FeatureNeural, FeatureCodeToPCB, FeatureMCP, FeatureOEMCatalog:
		return true
	case FeatureLocalPeerCollab:
		return st.LocalPeerCollabAllowed()
	case FeatureCollabServer:
		return st.Payload.ServerEnabled && st.Payload.Seats >= 1
	default:
		return false
	}
}

// LocalPeerCollabAllowed reports whether st authorizes local LAN/SSH-tunnel
// peer collaboration without a hosted Enterprise collaboration server.
// Free/unlicensed/expired evaluation returns false; active Pro/TrialPro
// (up to ProMaxLocalPeers=3 peers) and Enterprise/TrialEnt/EvalEnt return true.
func (st Status) LocalPeerCollabAllowed() bool {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return false
	}
	switch st.Payload.Tier {
	case TierPro, TierTrialPro, TierEnterprise, TierTrialEnt, TierEvalEnt:
		return true
	default:
		return false
	}
}

// MaxLocalPeers returns the maximum number of concurrent local LAN/SSH peers
// permitted by st: 0 for Free/Eval/invalid licenses, ProMaxLocalPeers (3) for
// Pro and TrialPro, and max(Seats, ProMaxLocalPeers) for Enterprise tiers.
func (st Status) MaxLocalPeers() int {
	if !st.LocalPeerCollabAllowed() {
		return 0
	}
	switch st.Payload.Tier {
	case TierPro, TierTrialPro:
		return ProMaxLocalPeers
	case TierEnterprise, TierTrialEnt, TierEvalEnt:
		if st.Payload.Seats > ProMaxLocalPeers {
			return st.Payload.Seats
		}
		return ProMaxLocalPeers
	default:
		return 0
	}
}

// RequiresWatermark reports whether fabrication and drawing exports must carry
// EvalWatermarkText. Watermarks apply when unlicensed/expired (any non-OK
// license status) and for legacy offline Enterprise Evaluation trials (eval_ent).
// Active pro, enterprise, trial_pro, and trial_ent licenses are unlocked without watermarks.
func (st Status) RequiresWatermark() bool {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return true
	}
	return st.Payload.Tier == TierEvalEnt
}

// ErrFeatureLocked returns a descriptive error wrapping ErrLocked explaining why
// feature f is unavailable under st and how to activate or refresh a license.
func ErrFeatureLocked(f Feature, st Status) error {
	if f == FeatureCollabServer && st.Valid && st.Unlocked && st.Payload != nil && !st.Payload.ServerEnabled {
		return fmt.Errorf("%w: feature %q requires an Enterprise license with server_enabled=true (current tier: %s)", ErrLocked, f, st.Payload.Tier)
	}
	code := st.Code
	if code == "" {
		code = CodeNoLicense
	}
	if st.Message != "" {
		return fmt.Errorf("%w: feature %q requires a valid Nullpunkt license (%s: %s)", ErrLocked, f, code, st.Message)
	}
	return fmt.Errorf("%w: feature %q requires a valid Nullpunkt license (%s)", ErrLocked, f, code)
}

const svgWatermarkGroupID = `id="nullpunkt-eval-watermark"`

// StampWatermarkSVG deterministically and idempotently injects an ASME Y14.5
// evaluation notice before the closing </svg> tag, scaling coordinates to the
// document viewBox when present.
func StampWatermarkSVG(svg []byte) []byte {
	if len(svg) == 0 {
		return []byte{}
	}
	if bytes.Contains(svg, []byte(svgWatermarkGroupID)) || bytes.Contains(svg, []byte(EvalWatermarkText)) {
		return bytes.Clone(svg)
	}

	xAttr := "50%"
	yAttr := "98%"
	fontSize := "14"
	if minX, minY, w, h, ok := parseSVGViewBox(svg); ok && w > 0 && h > 0 {
		cx := minX + w*0.5
		cy := minY + h*0.985
		fs := h * 0.018
		if fs < 10 {
			fs = 10
		}
		xAttr = strconv.FormatFloat(cx, 'f', 2, 64)
		yAttr = strconv.FormatFloat(cy, 'f', 2, 64)
		fontSize = strconv.FormatFloat(fs, 'f', 2, 64)
	}

	stamp := `<g ` + svgWatermarkGroupID + ` pointer-events="none"><text x="` + xAttr + `" y="` + yAttr +
		`" text-anchor="middle" font-family="monospace" font-weight="700" font-size="` + fontSize +
		`" fill="#B03020" fill-opacity="0.78">` + EvalWatermarkText + `</text></g>` + "\n"

	idx := lastIndexFoldASCII(svg, "</svg>")
	if idx < 0 {
		comment := "<!-- " + EvalWatermarkText + " -->\n"
		out := make([]byte, 0, len(svg)+len(comment)+1)
		out = append(out, svg...)
		if svg[len(svg)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, comment...)
		return out
	}

	out := make([]byte, 0, len(svg)+len(stamp))
	out = append(out, svg[:idx]...)
	out = append(out, stamp...)
	out = append(out, svg[idx:]...)
	return out
}

// StampWatermarkDXF deterministically and idempotently stamps a TEXT entity on
// universal layer "0" inside the DXF ENTITIES section (falling back to a 999
// comment record when ENTITIES is absent) without shifting section framing.
func StampWatermarkDXF(dxf []byte) []byte {
	if len(dxf) == 0 {
		return []byte{}
	}
	if bytes.Contains(dxf, []byte(EvalWatermarkText)) {
		return bytes.Clone(dxf)
	}

	nl := detectNewline(dxf)
	entHeader := "0" + nl + "SECTION" + nl + "2" + nl + "ENTITIES" + nl
	if entIdx := bytes.Index(dxf, []byte(entHeader)); entIdx >= 0 {
		bodyStart := entIdx + len(entHeader)
		endSecToken := []byte("0" + nl + "ENDSEC")
		if relEnd := bytes.Index(dxf[bodyStart:], endSecToken); relEnd >= 0 {
			insertAt := bodyStart + relEnd
			entity := "0" + nl + "TEXT" + nl +
				"8" + nl + "0" + nl +
				"10" + nl + "10.000000" + nl +
				"20" + nl + "5.000000" + nl +
				"30" + nl + "0.0" + nl +
				"40" + nl + "3.500000" + nl +
				"1" + nl + EvalWatermarkText + nl
			out := make([]byte, 0, len(dxf)+len(entity))
			out = append(out, dxf[:insertAt]...)
			out = append(out, entity...)
			out = append(out, dxf[insertAt:]...)
			return out
		}
	}

	comment := "999" + nl + EvalWatermarkText + nl
	out := make([]byte, 0, len(comment)+len(dxf))
	out = append(out, comment...)
	out = append(out, dxf...)
	return out
}

// StampWatermarkSTEP deterministically and idempotently injects a pure 7-bit
// ASCII ISO 10303-21 block comment immediately after ISO-10303-21; (or at the
// start of the stream) without renumbering #ID entities.
func StampWatermarkSTEP(step []byte) []byte {
	if len(step) == 0 {
		return []byte{}
	}
	if bytes.Contains(step, []byte(EvalWatermarkASCII)) || bytes.Contains(step, []byte(EvalWatermarkText)) {
		return bytes.Clone(step)
	}

	nl := detectNewline(step)
	comment := "/* " + EvalWatermarkASCII + " */" + nl
	const magic = "ISO-10303-21;"
	if idx := bytes.Index(step, []byte(magic)); idx >= 0 {
		insertAt := idx + len(magic)
		if insertAt < len(step) && step[insertAt] == '\r' {
			insertAt++
		}
		if insertAt < len(step) && step[insertAt] == '\n' {
			insertAt++
		} else {
			comment = nl + comment
		}
		out := make([]byte, 0, len(step)+len(comment))
		out = append(out, step[:insertAt]...)
		out = append(out, comment...)
		out = append(out, step[insertAt:]...)
		return out
	}

	out := make([]byte, 0, len(comment)+len(step))
	out = append(out, comment...)
	out = append(out, step...)
	return out
}

// StampWatermarkGerber deterministically and idempotently prepends a pure 7-bit
// ASCII RS-274X G04 comment block without altering %FS/%MO parameter headers or
// D-code apertures.
func StampWatermarkGerber(gbr []byte) []byte {
	if len(gbr) == 0 {
		return []byte{}
	}
	if bytes.Contains(gbr, []byte(EvalWatermarkASCII)) || bytes.Contains(gbr, []byte(EvalWatermarkText)) {
		return bytes.Clone(gbr)
	}

	nl := detectNewline(gbr)
	comment := "G04 " + EvalWatermarkASCII + "*" + nl
	out := make([]byte, 0, len(comment)+len(gbr))
	out = append(out, comment...)
	out = append(out, gbr...)
	return out
}

// StampWatermarkPDFComment deterministically and idempotently inserts a PDF
// trailer comment immediately before startxref (or before %%EOF if startxref
// is absent) so every indirect object offset in xref AND the startxref byte
// offset remain 100% intact while keeping %%EOF as the terminal token.
func StampWatermarkPDFComment(pdf []byte) []byte {
	if len(pdf) == 0 {
		return []byte{}
	}
	if bytes.Contains(pdf, []byte(EvalWatermarkText)) {
		return bytes.Clone(pdf)
	}

	nl := detectNewline(pdf)
	comment := "% " + EvalWatermarkText + nl

	if idx := bytes.LastIndex(pdf, []byte("startxref")); idx >= 0 {
		out := make([]byte, 0, len(pdf)+len(comment)+2)
		out = append(out, pdf[:idx]...)
		if idx > 0 && pdf[idx-1] != '\n' && pdf[idx-1] != '\r' {
			out = append(out, nl...)
		}
		out = append(out, comment...)
		out = append(out, pdf[idx:]...)
		return out
	}

	if idx := bytes.LastIndex(pdf, []byte("%%EOF")); idx >= 0 {
		out := make([]byte, 0, len(pdf)+len(comment)+2)
		out = append(out, pdf[:idx]...)
		if idx > 0 && pdf[idx-1] != '\n' && pdf[idx-1] != '\r' {
			out = append(out, nl...)
		}
		out = append(out, comment...)
		out = append(out, pdf[idx:]...)
		return out
	}

	out := make([]byte, 0, len(pdf)+len(comment)+2)
	out = append(out, pdf...)
	if pdf[len(pdf)-1] != '\n' && pdf[len(pdf)-1] != '\r' {
		out = append(out, nl...)
	}
	out = append(out, comment...)
	return out
}

func detectNewline(b []byte) string {
	if bytes.Contains(b, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func parseSVGViewBox(svg []byte) (minX, minY, w, h float64, ok bool) {
	const key = `viewBox="`
	idx := bytes.Index(svg, []byte(key))
	if idx < 0 {
		return 0, 0, 0, 0, false
	}
	rest := svg[idx+len(key):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return 0, 0, 0, 0, false
	}
	fields := strings.Fields(strings.ReplaceAll(string(rest[:end]), ",", " "))
	if len(fields) != 4 {
		return 0, 0, 0, 0, false
	}
	var vals [4]float64
	for i, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return 0, 0, 0, 0, false
		}
		vals[i] = v
	}
	return vals[0], vals[1], vals[2], vals[3], true
}

func lastIndexFoldASCII(haystack []byte, needleLower string) int {
	n := len(needleLower)
	if len(haystack) < n {
		return -1
	}
	for i := len(haystack) - n; i >= 0; i-- {
		match := true
		for j := 0; j < n; j++ {
			c := haystack[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needleLower[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// ProcessGate holds a thread-safe process-wide Mullvad offline license gate
// and ASME Y14.5 evaluation watermark helpers shared across Nullpunkt desktop
// apps, CLIs, MCP servers, and collaboration servers.
//
// Under `go test`, an uninitialized gate defaults to unlocked so pre-existing
// unit tests continue to run without a license file; calling InitFromDiscovery,
// SetStatus, or EnforceInTests(true) activates full cryptographic enforcement.
type ProcessGate struct {
	mu               sync.RWMutex
	activeStatus     Status
	initialized      bool
	enforceInTests   bool
	flagPath         string
	appID            string
	inStandardBundle bool
}

// NewProcessGate constructs a new ProcessGate ready for process-wide use.
func NewProcessGate() *ProcessGate {
	return &ProcessGate{}
}

func (g *ProcessGate) shouldBypassInTestsLocked() bool {
	return !g.initialized && !g.enforceInTests && testing.Testing()
}

// InitFromDiscovery locates and cryptographically verifies a .nplic license
// using strict precedence (--license flag > NULLPUNKT_LICENSE > XDG default)
// and installs the resulting status on g.
func (g *ProcessGate) InitFromDiscovery(flagPath string) Status {
	return g.InitFromDiscoveryWithOptions(flagPath, VerifyOptions{})
}

// InitFromDiscoveryWithOptions behaves like InitFromDiscovery with explicit
// VerifyOptions (clock, build timestamp, or keyring overrides).
func (g *ProcessGate) InitFromDiscoveryWithOptions(flagPath string, opts VerifyOptions) Status {
	st := Discover(flagPath, opts)
	g.mu.Lock()
	g.activeStatus = st
	g.initialized = true
	g.flagPath = flagPath
	g.mu.Unlock()
	return st
}

// SetStatus installs st as the active license status and enables enforcement.
func (g *ProcessGate) SetStatus(st Status) {
	g.mu.Lock()
	g.activeStatus = st
	g.initialized = true
	g.mu.Unlock()
}

// SetAppIdentity configures the application identifier and bundle membership
// checked by Allows and AllowsApp on this ProcessGate.
func (g *ProcessGate) SetAppIdentity(appID string, inStandardBundle bool) {
	g.mu.Lock()
	g.appID = strings.TrimSpace(appID)
	g.inStandardBundle = inStandardBundle
	g.mu.Unlock()
}

// AllowsApp reports whether the active license authorizes appID.
func (g *ProcessGate) AllowsApp(appID string, inStandardBundle bool) bool {
	return g.Active().AllowsApp(appID, inStandardBundle)
}

// Reset clears the active license status back to its uninitialized state.
func (g *ProcessGate) Reset() {
	g.mu.Lock()
	g.activeStatus = Status{}
	g.initialized = false
	g.enforceInTests = false
	g.flagPath = ""
	g.appID = ""
	g.inStandardBundle = false
	g.mu.Unlock()
}

// EnforceInTests controls whether uninitialized `go test` runs enforce
// Evaluation Mode instead of defaulting to unlocked.
func (g *ProcessGate) EnforceInTests(enforce bool) {
	g.mu.Lock()
	g.enforceInTests = enforce
	g.mu.Unlock()
}

// LicenseFlagPath returns the explicit --license path passed to the most recent
// InitFromDiscovery call, or "" when auto-discovery was used.
func (g *ProcessGate) LicenseFlagPath() string {
	g.mu.RLock()
	p := g.flagPath
	g.mu.RUnlock()
	return p
}

// Active returns the currently active license verification status.
func (g *ProcessGate) Active() Status {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if g.shouldBypassInTestsLocked() {
		return Status{
			Code:     CodeOK,
			Valid:    true,
			Unlocked: true,
			Source:   "go-test-default",
			Message:  "unlocked for unit tests",
			Payload: &Payload{
				LicenseID:     "test-default",
				Tier:          TierEnterprise,
				Seats:         1,
				ServerEnabled: true,
				Apps:          []string{"*"},
			},
		}
	}

	st := g.activeStatus
	if st.Code == "" {
		st.Code = CodeNoLicense
		if st.Message == "" {
			st.Message = "no license configured (evaluation mode)"
		}
	}
	return st
}

// Allows reports whether the active license authorizes commercial feature feat.
func (g *ProcessGate) Allows(feat Feature) bool {
	g.mu.RLock()
	appID := g.appID
	inStd := g.inStandardBundle
	g.mu.RUnlock()
	st := g.Active()
	if appID != "" && !st.AllowsApp(appID, inStd) {
		return false
	}
	return st.Allows(feat)
}

// CheckFeature returns nil when the active license authorizes feat, or a
// descriptive error wrapping ErrLocked otherwise.
func (g *ProcessGate) CheckFeature(feat Feature) error {
	st := g.Active()
	if st.Allows(feat) {
		return nil
	}
	return ErrFeatureLocked(feat, st)
}

// LocalPeerCollabAllowed reports whether the active license authorizes local
// LAN/SSH-tunnel peer collaboration.
func (g *ProcessGate) LocalPeerCollabAllowed() bool {
	return g.Active().LocalPeerCollabAllowed()
}

// MaxLocalPeers returns the maximum number of concurrent local LAN/SSH peers
// authorized by the active license.
func (g *ProcessGate) MaxLocalPeers() int {
	return g.Active().MaxLocalPeers()
}

// RequiresWatermark reports whether fabrication and drawing exports must carry
// the mandatory ASME Y14.5 evaluation watermark.
func (g *ProcessGate) RequiresWatermark() bool {
	return g.Active().RequiresWatermark()
}

// WatermarkSVG stamps the evaluation banner onto svg when RequiresWatermark() is true.
func (g *ProcessGate) WatermarkSVG(svg []byte) []byte {
	if !g.RequiresWatermark() {
		return svg
	}
	return StampWatermarkSVG(svg)
}

// WatermarkDXF stamps the evaluation banner onto dxf when RequiresWatermark() is true.
func (g *ProcessGate) WatermarkDXF(dxf []byte) []byte {
	if !g.RequiresWatermark() {
		return dxf
	}
	return StampWatermarkDXF(dxf)
}

// WatermarkSTEP stamps the evaluation comment onto step when RequiresWatermark() is true.
func (g *ProcessGate) WatermarkSTEP(step []byte) []byte {
	if !g.RequiresWatermark() {
		return step
	}
	return StampWatermarkSTEP(step)
}

// WatermarkGerber stamps the RS-274X evaluation comment onto gbr when RequiresWatermark() is true.
func (g *ProcessGate) WatermarkGerber(gbr []byte) []byte {
	if !g.RequiresWatermark() {
		return gbr
	}
	return StampWatermarkGerber(gbr)
}

// WatermarkPDF stamps the PDF trailer evaluation comment onto pdf when RequiresWatermark() is true.
func (g *ProcessGate) WatermarkPDF(pdf []byte) []byte {
	if !g.RequiresWatermark() {
		return pdf
	}
	return StampWatermarkPDFComment(pdf)
}
