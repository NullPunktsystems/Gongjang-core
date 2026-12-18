// Package license implements Nullpunkt's zero-email ("Mullvad-style") offline
// Ed25519 cryptographic license verifier (.nplic), feature-gate checks,
// ASME Y14.5 evaluation watermarks, and explicit user-triggered token refresh.
//
// Desktop IDEs and CLIs perform zero background network calls. Verification is
// purely deterministic over raw JWS-style ASCII bytes (kid + "." + payload_b64)
// using Go stdlib crypto/ed25519 and an injectable compile-time BuildTimestamp.
package license

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Code identifies the deterministic outcome of license verification.
type Code string

const (
	CodeOK                      Code = "OK"
	CodeNoLicense               Code = "ERR_NO_LICENSE"
	CodeCorruptFile             Code = "ERR_CORRUPT_FILE"
	CodeBadSignature            Code = "ERR_BAD_SIGNATURE"
	CodeKeyScopeViolation       Code = "ERR_KEY_SCOPE_VIOLATION"
	CodeClockBeforeBuild        Code = "ERR_CLOCK_BEFORE_BUILD"
	CodeExpired                 Code = "ERR_EXPIRED"
	CodeBuildNewerThanPerpetual Code = "ERR_BUILD_NEWER_THAN_PERPETUAL"
	CodeRevoked                 Code = "ERR_REVOKED"
)

const (
	KeyClassOnlinePro     = "online_pro"
	KeyClassOfflineMaster = "offline_master"

	TierTrialPro   = "trial_pro"
	TierTrialEnt   = "trial_ent"
	TierPro        = "pro"
	TierEnterprise = "enterprise"
	TierEvalEnt    = "eval_ent"

	// BundleStandard is the generic bundle identifier granted by standard Pro,
	// Enterprise, and legacy .nplic licenses without an explicit Apps claim.
	BundleStandard = "bundle:standard"

	DefaultOnlineProKID     = "pro-online-2026-v1"
	DefaultOfflineMasterKID = "master-offline-2026-v1"

	// MaxOnlineProDuration caps online-minted Pro/Enterprise licenses to 375 days (365d + 10d grace)
	// to bound blast radius if the online API signing key is ever compromised.
	MaxOnlineProDuration = 375 * 24 * time.Hour

	// MaxOnlineTrialProDuration caps online-minted 14-day Pro trials to 15 days (14d + 1d skew).
	MaxOnlineTrialProDuration = 15 * 24 * time.Hour

	// MaxOnlineTrialEntDuration caps online-minted 30-day Enterprise trials to 31 days (30d + 1d skew).
	MaxOnlineTrialEntDuration = 31 * 24 * time.Hour

	// PaymentGraceDuration is the 3-day (72h) payment overstretch grace window.
	PaymentGraceDuration = 72 * time.Hour

	// MaxGiftMessageRunes caps custom in-app gift messages embedded in .nplic payloads.
	MaxGiftMessageRunes = 500

	// IssuedAtClockSkewTolerance allows up to 24 hours of local clock lag behind issued_at.
	IssuedAtClockSkewTolerance = 24 * time.Hour
)

// BuildTimestamp is injected in release builds via:
//
//	-ldflags "-X github.com/NullPunktsystems/Gongjang-core/pkg/license.BuildTimestamp=2026-12-12T00:00:00Z"
//
// In local development builds it defaults to "". Call RequireBuildTimestamp() in
// release binaries to fail closed when unset.
var BuildTimestamp string

// ErrMissingBuildTimestamp is returned by RequireBuildTimestamp when BuildTimestamp
// was not injected at link time.
var ErrMissingBuildTimestamp = errors.New("license: compile-time BuildTimestamp is not set")

// RequireBuildTimestamp validates that BuildTimestamp was injected via -ldflags
// and parses as a valid RFC3339 or YYYY-MM-DD UTC timestamp.
func RequireBuildTimestamp() error {
	raw := strings.TrimSpace(BuildTimestamp)
	if raw == "" {
		return ErrMissingBuildTimestamp
	}
	if _, err := parseFlexibleTimestamp(raw, false); err != nil {
		return fmt.Errorf("license: invalid BuildTimestamp %q: %w", raw, err)
	}
	return nil
}

// EffectiveBuildTime returns the parsed compile-time BuildTimestamp when set,
// or the Unix epoch (1970-01-01T00:00:00Z) in local development builds where
// BuildTimestamp is empty. If BuildTimestamp is non-empty but malformed, an
// error is returned.
func EffectiveBuildTime() (time.Time, error) {
	raw := strings.TrimSpace(BuildTimestamp)
	if raw == "" {
		return time.Unix(0, 0).UTC(), nil
	}
	t, err := parseFlexibleTimestamp(raw, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("license: invalid BuildTimestamp %q: %w", raw, err)
	}
	return t, nil
}

// KeyEntry binds a key identifier (KID) to a 32-byte Ed25519 public key,
// optional FIPS 204 ML-DSA-65 public key, blast-radius KeyClass, and optional
// minimum issuance Unix epoch.
type KeyEntry struct {
	KID        string
	PubKey     ed25519.PublicKey
	MLDSA65Pub []byte
	RequirePQ  bool
	KeyClass   string
	MinEpoch   int64
}

// Keyring maps key identifiers (KID) to trusted Ed25519 public key entries.
type Keyring map[string]KeyEntry

var (
	// Static 32-byte Ed25519 public keys embedded for the two-tier Nullpunkt keyring.
	// Replace via cmd/np-keygen -gen-keys ceremony output before production tag cut.
	defaultOnlineProPub = [ed25519.PublicKeySize]byte{
		0xea, 0x12, 0xdc, 0xda, 0x66, 0x2f, 0x2b, 0x9b,
		0xe3, 0x7a, 0x89, 0x72, 0xb6, 0xe4, 0x8d, 0xa9,
		0x20, 0x5f, 0x63, 0xca, 0x29, 0xc4, 0x8a, 0x27,
		0xeb, 0x3d, 0xce, 0x43, 0x5a, 0x4e, 0xc6, 0xfd,
	}
	defaultOfflineMasterPub = [ed25519.PublicKeySize]byte{
		0xfb, 0x5a, 0xe8, 0x7e, 0xc3, 0x0a, 0xd6, 0x23,
		0x8a, 0x05, 0xda, 0x4d, 0xc4, 0xfa, 0x61, 0x08,
		0x48, 0x49, 0xa9, 0x8c, 0xeb, 0x9e, 0x63, 0x78,
		0x24, 0xe4, 0x6d, 0xa8, 0xd8, 0x2f, 0x6c, 0x8e,
	}
)

// DefaultKeyring returns a fresh copy of the built-in static two-tier keyring
// containing Key A (pro-online-2026-v1, online_pro) and Key B
// (master-offline-2026-v1, offline_master).
func DefaultKeyring() Keyring {
	onlinePub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(onlinePub, defaultOnlineProPub[:])

	masterPub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(masterPub, defaultOfflineMasterPub[:])

	return Keyring{
		DefaultOnlineProKID: {
			KID:      DefaultOnlineProKID,
			PubKey:   onlinePub,
			KeyClass: KeyClassOnlinePro,
			MinEpoch: 0,
		},
		DefaultOfflineMasterKID: {
			KID:      DefaultOfflineMasterKID,
			PubKey:   masterPub,
			KeyClass: KeyClassOfflineMaster,
			MinEpoch: 0,
		},
	}
}

// File represents the outer JWS-style JSON envelope of a .nplic license file.
type File struct {
	KID        string `json:"kid"`
	PayloadB64 string `json:"payload_b64"`
	SigB64     string `json:"sig_b64"`
	PQAlg      string `json:"pq_alg,omitempty"`
	PQSigB64   string `json:"pq_sig_b64,omitempty"`
}

// Payload represents the cryptographically signed claims inside payload_b64.
type Payload struct {
	LicenseID             string   `json:"license_id"`
	Tier                  string   `json:"tier"`
	Seats                 int      `json:"seats"`
	IssuedAt              string   `json:"issued_at"`
	ValidUntil            string   `json:"valid_until"`
	PerpetualMaxBuildDate *string  `json:"perpetual_max_build_date"`
	ServerEnabled         bool     `json:"server_enabled"`
	AccountID             string   `json:"account_id,omitempty"`
	OrgID                 string   `json:"org_id,omitempty"`
	Apps                  []string `json:"apps,omitempty"`
	GraceUntil            string   `json:"grace_until,omitempty"`
	PaymentStatus         string   `json:"payment_status,omitempty"`
	GiftID                string   `json:"gift_id,omitempty"`
	GiftMessage           string   `json:"gift_message,omitempty"`
	GiftDays              int      `json:"gift_days,omitempty"`
	Infinite              bool     `json:"infinite,omitempty"`
}

// Status describes the full deterministic verification outcome for a license.
type Status struct {
	Code              Code     `json:"code"`
	Valid             bool     `json:"valid"`
	Unlocked          bool     `json:"unlocked"`
	PerpetualFallback bool     `json:"perpetual_fallback"`
	Payload           *Payload `json:"payload,omitempty"`
	KID               string   `json:"kid,omitempty"`
	KeyClass          string   `json:"key_class,omitempty"`
	Source            string   `json:"source,omitempty"`
	Message           string   `json:"message,omitempty"`
}

// IsTrial reports whether st carries a trial tier payload (trial_pro, trial_ent, or eval_ent).
func (st Status) IsTrial() bool {
	if st.Payload == nil {
		return false
	}
	switch st.Payload.Tier {
	case TierTrialPro, TierTrialEnt, TierEvalEnt:
		return true
	default:
		return false
	}
}

// IsAccountBacked reports whether st is bound to a Nullpunkt account or organization.
func (st Status) IsAccountBacked() bool {
	if st.Payload == nil {
		return false
	}
	return strings.TrimSpace(st.Payload.AccountID) != "" || strings.TrimSpace(st.Payload.OrgID) != ""
}

// AllowsApp reports whether st authorizes execution of the application identified
// by appID. Legacy .nplic payloads with an empty Apps claim authorize standard-bundle
// applications (inStandardBundle == true) only and never standalone non-bundle apps.
func (st Status) AllowsApp(appID string, inStandardBundle bool) bool {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return false
	}
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return true
	}
	if len(st.Payload.Apps) == 0 {
		return inStandardBundle
	}
	for _, entry := range st.Payload.Apps {
		e := strings.TrimSpace(entry)
		if e == "*" || e == appID || (e == BundleStandard && inStandardBundle) {
			return true
		}
	}
	return false
}

// HasGift reports whether st carries a verified license gift identifier.
func (st Status) HasGift() bool {
	return st.Valid && st.Unlocked && st.Code == CodeOK && st.Payload != nil && strings.TrimSpace(st.Payload.GiftID) != ""
}

// IsInfinite reports whether st is an infinite/founder rolling license.
func (st Status) IsInfinite() bool {
	return st.Valid && st.Unlocked && st.Code == CodeOK && st.Payload != nil && st.Payload.Infinite
}

// InPaymentGrace reports whether st is currently active inside a 3-day payment
// overstretch grace period (either past ValidUntil within GraceUntil, or marked
// PaymentStatus=="past_due" with an active GraceUntil window).
func (st Status) InPaymentGrace(now time.Time) bool {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return false
	}
	if strings.TrimSpace(st.Payload.GraceUntil) == "" {
		return false
	}
	graceUntil, err := parseRFC3339Strict(st.Payload.GraceUntil)
	if err != nil {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if now.After(graceUntil) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(st.Payload.PaymentStatus), "past_due") {
		return true
	}
	if validUntil, vErr := parseRFC3339Strict(st.Payload.ValidUntil); vErr == nil && now.After(validUntil) {
		return true
	}
	return false
}

// GraceRemainingDays returns the ceiling number of days (1..3) remaining in the
// payment grace window, or 0 if st is not in payment grace.
func (st Status) GraceRemainingDays(now time.Time) int {
	if !st.InPaymentGrace(now) {
		return 0
	}
	graceUntil, err := parseRFC3339Strict(st.Payload.GraceUntil)
	if err != nil {
		return 0
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rem := graceUntil.Sub(now)
	if rem <= 0 {
		return 0
	}
	days := int(math.Ceil(rem.Hours() / 24.0))
	if days < 1 {
		return 1
	}
	return days
}

// RemainingDays returns the ceiling number of full days remaining until ValidUntil,
// or 0 if the status is invalid, expired, or has an unparseable ValidUntil timestamp.
func (st Status) RemainingDays(now time.Time) int {
	if !st.Valid || !st.Unlocked || st.Code != CodeOK || st.Payload == nil {
		return 0
	}
	validUntil, err := parseRFC3339Strict(st.Payload.ValidUntil)
	if err != nil {
		return 0
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rem := validUntil.Sub(now)
	if rem <= 0 {
		return 0
	}
	days := int(math.Ceil(rem.Hours() / 24.0))
	if days < 1 {
		return 1
	}
	return days
}

// VerifyOptions provides injectable clock, build timestamp, keyring, and
// revocation list overrides for deterministic verification and testing. Zero
// fields fall back to time.Now().UTC(), EffectiveBuildTime(), DefaultKeyring(),
// and DefaultRevokedLicenseIDs() respectively.
type VerifyOptions struct {
	Now        time.Time
	BuildTime  time.Time
	Keyring    Keyring
	RevokedIDs map[string]string
	RequirePQ  bool
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Sign marshals payload once to JSON, encodes it with unpadded Base64URL, signs
// the exact ASCII string kid + "." + payload_b64 with Ed25519, and returns the
// pretty-printed .nplic JSON envelope.
func Sign(priv ed25519.PrivateKey, kid string, payload Payload) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("license: invalid ed25519 private key length %d", len(priv))
	}
	kid = strings.TrimSpace(kid)
	if kid == "" {
		return nil, errors.New("license: kid must not be empty")
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("license: marshal payload: %w", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)

	signingInput := make([]byte, 0, len(kid)+1+len(payloadB64))
	signingInput = append(signingInput, kid...)
	signingInput = append(signingInput, '.')
	signingInput = append(signingInput, payloadB64...)

	sig := ed25519.Sign(priv, signingInput)
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)

	env := File{
		KID:        kid,
		PayloadB64: payloadB64,
		SigB64:     sigB64,
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("license: marshal envelope: %w", err)
	}
	out = append(out, '\n')
	return out, nil
}

// stripBOMAndSpace removes any UTF-8 BOM and surrounding ASCII/Unicode whitespace
// (including Windows CRLF) before JSON parsing.
func stripBOMAndSpace(raw []byte) []byte {
	clean := bytes.TrimPrefix(raw, utf8BOM)
	clean = bytes.TrimSpace(clean)
	clean = bytes.TrimPrefix(clean, utf8BOM)
	return bytes.TrimSpace(clean)
}

// VerifyBytes verifies raw .nplic bytes without ever re-marshaling Payload.
// It enforces Ed25519 signature authenticity over kid + "." + payload_b64 first,
// then validates key blast-radius scope and deterministic build/wall-clock bounds.
func VerifyBytes(raw []byte, opts VerifyOptions) Status {
	clean := stripBOMAndSpace(raw)
	if len(clean) == 0 {
		return Status{
			Code:    CodeCorruptFile,
			Message: "license file is empty",
		}
	}

	var f File
	if err := json.Unmarshal(clean, &f); err != nil {
		return Status{
			Code:    CodeCorruptFile,
			Message: fmt.Sprintf("malformed license JSON: %v", err),
		}
	}
	if f.KID == "" || f.PayloadB64 == "" || f.SigB64 == "" {
		return Status{
			Code:    CodeCorruptFile,
			Message: "license envelope missing required kid, payload_b64, or sig_b64 field",
		}
	}

	kr := opts.Keyring
	if kr == nil {
		kr = DefaultKeyring()
	}
	entry, ok := kr[f.KID]
	if !ok || len(entry.PubKey) != ed25519.PublicKeySize {
		return Status{
			Code:    CodeBadSignature,
			KID:     f.KID,
			Message: fmt.Sprintf("untrusted or invalid key id %q", f.KID),
		}
	}

	sig, err := base64.RawURLEncoding.DecodeString(f.SigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Status{
			Code:     CodeBadSignature,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  "invalid ed25519 signature encoding or length",
		}
	}

	signingInput := make([]byte, 0, len(f.KID)+1+len(f.PayloadB64))
	signingInput = append(signingInput, f.KID...)
	signingInput = append(signingInput, '.')
	signingInput = append(signingInput, f.PayloadB64...)

	if !ed25519.Verify(entry.PubKey, signingInput, sig) {
		return Status{
			Code:     CodeBadSignature,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  "ed25519 signature verification failed",
		}
	}

	if pqErr := verifyLicensePQ(entry, f, signingInput, opts.RequirePQ); pqErr != nil {
		return Status{
			Code:     CodeBadSignature,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  pqErr.Error(),
		}
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(f.PayloadB64)
	if err != nil {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("invalid payload_b64 encoding: %v", err),
		}
	}

	var p Payload
	if err := json.Unmarshal(payloadJSON, &p); err != nil {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("malformed license payload JSON: %v", err),
		}
	}
	if strings.TrimSpace(p.LicenseID) == "" || strings.TrimSpace(p.Tier) == "" {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  "license payload missing license_id or tier",
		}
	}
	if utf8.RuneCountInString(p.GiftMessage) > MaxGiftMessageRunes {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("gift_message exceeds %d-rune maximum", MaxGiftMessageRunes),
		}
	}

	issuedAt, err := parseRFC3339Strict(p.IssuedAt)
	if err != nil {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("invalid issued_at timestamp: %v", err),
		}
	}
	validUntil, err := parseRFC3339Strict(p.ValidUntil)
	if err != nil {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("invalid valid_until timestamp: %v", err),
		}
	}
	if validUntil.Before(issuedAt) {
		return Status{
			Code:     CodeCorruptFile,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  "valid_until precedes issued_at",
		}
	}

	var perpetualMax *time.Time
	if p.PerpetualMaxBuildDate != nil {
		pt, err := parseFlexibleTimestamp(*p.PerpetualMaxBuildDate, true)
		if err != nil {
			return Status{
				Code:     CodeCorruptFile,
				KID:      f.KID,
				KeyClass: entry.KeyClass,
				Message:  fmt.Sprintf("invalid perpetual_max_build_date: %v", err),
			}
		}
		perpetualMax = &pt
	}

	var graceUntil *time.Time
	if strings.TrimSpace(p.GraceUntil) != "" {
		gt, err := parseRFC3339Strict(p.GraceUntil)
		if err != nil {
			return Status{
				Code:     CodeCorruptFile,
				KID:      f.KID,
				KeyClass: entry.KeyClass,
				Message:  fmt.Sprintf("invalid grace_until timestamp: %v", err),
			}
		}
		graceUntil = &gt
	}

	pCopy := clonePayload(p)

	revokedIDs := opts.RevokedIDs
	if revokedIDs == nil {
		revokedIDs = DefaultRevokedLicenseIDs()
	}
	if reason, revoked := revokedIDs[strings.TrimSpace(p.LicenseID)]; revoked {
		msg := fmt.Sprintf("license %s has been revoked", p.LicenseID)
		if strings.TrimSpace(reason) != "" {
			msg = fmt.Sprintf("license %s revoked: %s", p.LicenseID, strings.TrimSpace(reason))
		}
		return Status{
			Code:     CodeRevoked,
			Valid:    false,
			Unlocked: false,
			Payload:  &pCopy,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  msg,
		}
	}

	if scopeMsg := checkKeyScope(entry, p, issuedAt, validUntil, perpetualMax, graceUntil); scopeMsg != "" {
		return Status{
			Code:     CodeKeyScopeViolation,
			Payload:  &pCopy,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  scopeMsg,
		}
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	buildTime := opts.BuildTime
	if buildTime.IsZero() {
		bt, err := EffectiveBuildTime()
		if err != nil {
			return Status{
				Code:     CodeClockBeforeBuild,
				Payload:  &pCopy,
				KID:      f.KID,
				KeyClass: entry.KeyClass,
				Message:  err.Error(),
			}
		}
		buildTime = bt
	}

	if now.Before(buildTime) {
		return Status{
			Code:     CodeClockBeforeBuild,
			Payload:  &pCopy,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("system clock (%s) precedes binary build timestamp (%s)", now.UTC().Format(time.RFC3339), buildTime.UTC().Format(time.RFC3339)),
		}
	}
	if now.Add(IssuedAtClockSkewTolerance).Before(issuedAt) {
		return Status{
			Code:     CodeClockBeforeBuild,
			Payload:  &pCopy,
			KID:      f.KID,
			KeyClass: entry.KeyClass,
			Message:  fmt.Sprintf("system clock (%s) precedes license issued_at (%s) beyond 24h skew tolerance", now.UTC().Format(time.RFC3339), issuedAt.UTC().Format(time.RFC3339)),
		}
	}

	if !now.After(validUntil) {
		return Status{
			Code:              CodeOK,
			Valid:             true,
			Unlocked:          true,
			PerpetualFallback: false,
			Payload:           &pCopy,
			KID:               f.KID,
			KeyClass:          entry.KeyClass,
			Message:           "license active",
		}
	}

	if graceUntil != nil && !now.After(*graceUntil) {
		return Status{
			Code:              CodeOK,
			Valid:             true,
			Unlocked:          true,
			PerpetualFallback: false,
			Payload:           &pCopy,
			KID:               f.KID,
			KeyClass:          entry.KeyClass,
			Message:           "license active in payment grace period",
		}
	}

	if perpetualMax != nil {
		if !buildTime.After(*perpetualMax) {
			return Status{
				Code:              CodeOK,
				Valid:             true,
				Unlocked:          true,
				PerpetualFallback: true,
				Payload:           &pCopy,
				KID:               f.KID,
				KeyClass:          entry.KeyClass,
				Message:           "subscription expired; valid via perpetual fallback for this build",
			}
		}
		return Status{
			Code:              CodeBuildNewerThanPerpetual,
			Valid:             false,
			Unlocked:          false,
			PerpetualFallback: false,
			Payload:           &pCopy,
			KID:               f.KID,
			KeyClass:          entry.KeyClass,
			Message:           fmt.Sprintf("binary build (%s) is newer than perpetual fallback max build date (%s)", buildTime.UTC().Format(time.RFC3339), perpetualMax.UTC().Format(time.RFC3339)),
		}
	}

	return Status{
		Code:              CodeExpired,
		Valid:             false,
		Unlocked:          false,
		PerpetualFallback: false,
		Payload:           &pCopy,
		KID:               f.KID,
		KeyClass:          entry.KeyClass,
		Message:           fmt.Sprintf("license expired at %s", validUntil.UTC().Format(time.RFC3339)),
	}
}

// VerifyFile reads a .nplic file from disk and verifies it with VerifyBytes.
// Missing files return CodeNoLicense; unreadable paths return CodeCorruptFile.
func VerifyFile(path string, opts VerifyOptions) Status {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Status{
				Code:    CodeNoLicense,
				Source:  path,
				Message: fmt.Sprintf("license file not found at %s", path),
			}
		}
		return Status{
			Code:    CodeCorruptFile,
			Source:  path,
			Message: fmt.Sprintf("read license file %s: %v", path, err),
		}
	}
	st := VerifyBytes(raw, opts)
	st.Source = path
	return st
}

func checkKeyScope(entry KeyEntry, p Payload, issuedAt, validUntil time.Time, perpetualMax, graceUntil *time.Time) string {
	if entry.MinEpoch > 0 && issuedAt.Unix() < entry.MinEpoch {
		return fmt.Sprintf("license issued_at (%d) precedes key MinEpoch (%d)", issuedAt.Unix(), entry.MinEpoch)
	}

	switch entry.KeyClass {
	case KeyClassOnlinePro:
		dur := validUntil.Sub(issuedAt)
		switch p.Tier {
		case TierPro:
			if p.ServerEnabled {
				return "online_pro key cannot sign server_enabled=true pro licenses"
			}
			if p.Seats != 1 {
				return fmt.Sprintf("online_pro key cannot sign seats=%d for pro (exact seats=1 required)", p.Seats)
			}
			if dur > MaxOnlineProDuration {
				return fmt.Sprintf("online_pro key validity (%s) exceeds 375-day maximum", dur)
			}
			if perpetualMax != nil && perpetualMax.After(validUntil) {
				return "online_pro key perpetual_max_build_date cannot exceed valid_until"
			}
			if graceUntil != nil && graceUntil.After(validUntil.Add(PaymentGraceDuration+24*time.Hour)) {
				return "online_pro key grace_until exceeds 3-day payment grace bound"
			}
			return ""
		case TierTrialPro:
			if p.ServerEnabled {
				return "online_pro key cannot sign server_enabled=true trial_pro licenses"
			}
			if p.Seats != 1 {
				return fmt.Sprintf("online_pro key cannot sign seats=%d for trial_pro (exact seats=1 required)", p.Seats)
			}
			if dur > MaxOnlineTrialProDuration {
				return fmt.Sprintf("online_pro key trial_pro validity (%s) exceeds 15-day maximum", dur)
			}
			if perpetualMax != nil {
				return "online_pro key cannot set perpetual_max_build_date on trial_pro"
			}
			if graceUntil != nil {
				return "online_pro key cannot set grace_until on trial_pro"
			}
			if p.Infinite {
				return "online_pro key cannot set infinite=true on trial_pro"
			}
			return ""
		case TierTrialEnt:
			if p.Seats < 1 {
				return fmt.Sprintf("invalid seat count %d (must be >= 1)", p.Seats)
			}
			if dur > MaxOnlineTrialEntDuration {
				return fmt.Sprintf("online_pro key trial_ent validity (%s) exceeds 31-day maximum", dur)
			}
			if perpetualMax != nil {
				return "online_pro key cannot set perpetual_max_build_date on trial_ent"
			}
			if graceUntil != nil {
				return "online_pro key cannot set grace_until on trial_ent"
			}
			if p.Infinite {
				return "online_pro key cannot set infinite=true on trial_ent"
			}
			return ""
		case TierEnterprise:
			if strings.TrimSpace(p.AccountID) == "" && strings.TrimSpace(p.OrgID) == "" {
				return "online_pro key cannot sign non-account enterprise licenses (account_id or org_id required)"
			}
			if p.Seats < 1 {
				return fmt.Sprintf("invalid seat count %d (must be >= 1)", p.Seats)
			}
			if dur > MaxOnlineProDuration {
				return fmt.Sprintf("online_pro key enterprise validity (%s) exceeds 375-day maximum", dur)
			}
			if perpetualMax != nil {
				if !p.Infinite || perpetualMax.After(validUntil) {
					return "online_pro key cannot set unbounded perpetual_max_build_date on enterprise"
				}
			}
			if graceUntil != nil && graceUntil.After(validUntil.Add(PaymentGraceDuration+24*time.Hour)) {
				return "online_pro key grace_until exceeds 3-day payment grace bound"
			}
			return ""
		default:
			return fmt.Sprintf("online_pro key cannot sign tier %q", p.Tier)
		}

	case KeyClassOfflineMaster:
		switch p.Tier {
		case TierPro, TierEnterprise, TierEvalEnt, TierTrialPro, TierTrialEnt:
		default:
			return fmt.Sprintf("unknown license tier %q", p.Tier)
		}
		if p.Seats < 1 {
			return fmt.Sprintf("invalid seat count %d (must be >= 1)", p.Seats)
		}
		return ""

	default:
		return fmt.Sprintf("unrecognized key class %q", entry.KeyClass)
	}
}

func clonePayload(p Payload) Payload {
	cp := p
	if p.PerpetualMaxBuildDate != nil {
		s := *p.PerpetualMaxBuildDate
		cp.PerpetualMaxBuildDate = &s
	}
	if len(p.Apps) > 0 {
		cp.Apps = append([]string(nil), p.Apps...)
	}
	return cp
}

func parseRFC3339Strict(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func parseFlexibleTimestamp(s string, endOfDayForDateOnly bool) (time.Time, error) {
	if t, err := parseRFC3339Strict(s); err == nil {
		return t, nil
	}
	s = strings.TrimSpace(s)
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, err
	}
	d = d.UTC()
	if endOfDayForDateOnly {
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, int(time.Second-time.Nanosecond), time.UTC), nil
	}
	return d, nil
}
