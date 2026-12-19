package projectingest

import (
	_ "embed"
	"fmt"
	"path"
	"regexp"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

//go:embed data/detectors.json
var defaultDetectorsJSON []byte

type languageRule struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

type buildRule struct {
	Name       string   `json:"name"`
	Filenames  []string `json:"filenames"`
	Extensions []string `json:"extensions"`
}

type frameworkRule struct {
	Name      string   `json:"name"`
	Markers   []string `json:"markers"`
	MCUFamily string   `json:"mcu_family"`
	Languages []string `json:"languages"`
}

type mcuRule struct {
	Family   string   `json:"family"`
	Keywords []string `json:"keywords"`
}

type peripheralRule struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Markers []string `json:"markers"`
}

type pinRule struct {
	Name        string   `json:"name"`
	Regex       string   `json:"regex"`
	PinGroup    int      `json:"pin_group"`
	SignalGroup int      `json:"signal_group"`
	Signal      string   `json:"signal"`
	PinPrefix   string   `json:"pin_prefix"`
	Uppercase   bool     `json:"uppercase"`
	Files       []string `json:"files"`
	re          *regexp.Regexp
}

type sensorRule struct {
	PartNumber string   `json:"part_number"`
	Kind       string   `json:"kind"`
	Bus        string   `json:"bus"`
	Address    uint8    `json:"address"`
	Keywords   []string `json:"keywords"`
}

type railRule struct {
	Name        string   `json:"name"`
	VoltageV    float64  `json:"voltage_v"`
	MaxCurrentA float64  `json:"max_current_a"`
	Markers     []string `json:"markers"`
}

// Registry is a compiled, immutable detector table loaded from JSON.
type Registry struct {
	SkipDirs    []string         `json:"skip_dirs"`
	Languages   []languageRule   `json:"languages"`
	BuildSys    []buildRule      `json:"build_systems"`
	Frameworks  []frameworkRule  `json:"frameworks"`
	MCUFamilies []mcuRule        `json:"mcu_families"`
	Peripherals []peripheralRule `json:"peripherals"`
	PinPatterns []pinRule        `json:"pin_patterns"`
	Sensors     []sensorRule     `json:"sensors"`
	PowerRails  []railRule       `json:"power_rails"`
	ClockRegex  string           `json:"clock_regex"`

	clockRe     *regexp.Regexp
	langByExt   map[string]string
	buildByName map[string][]string
	buildByExt  map[string][]string
	skip        map[string]bool
}

var (
	defaultOnce sync.Once
	defaultReg  *Registry
	defaultErr  error
)

// DefaultRegistry returns the registry compiled from the embedded detectors.json.
func DefaultRegistry() (*Registry, error) {
	defaultOnce.Do(func() { defaultReg, defaultErr = LoadRegistry(defaultDetectorsJSON) })
	return defaultReg, defaultErr
}

// LoadRegistry parses and validates a detector table. Callers can pass their
// own JSON to extend or replace the embedded defaults.
func LoadRegistry(data []byte) (*Registry, error) {
	var r Registry
	if err := fastjson.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("projectingest: parse detectors: %w", err)
	}
	r.langByExt = map[string]string{}
	for _, l := range r.Languages {
		if l.Name == "" {
			return nil, fmt.Errorf("projectingest: language rule without name")
		}
		for _, e := range l.Extensions {
			r.langByExt[strings.ToLower(e)] = l.Name
		}
	}
	r.buildByName = map[string][]string{}
	r.buildByExt = map[string][]string{}
	for _, b := range r.BuildSys {
		if b.Name == "" {
			return nil, fmt.Errorf("projectingest: build rule without name")
		}
		for _, f := range b.Filenames {
			r.buildByName[strings.ToLower(f)] = append(r.buildByName[strings.ToLower(f)], b.Name)
		}
		for _, e := range b.Extensions {
			r.buildByExt[strings.ToLower(e)] = append(r.buildByExt[strings.ToLower(e)], b.Name)
		}
	}
	for i := range r.PinPatterns {
		p := &r.PinPatterns[i]
		re, err := regexp.Compile(p.Regex)
		if err != nil {
			return nil, fmt.Errorf("projectingest: pin pattern %q: %w", p.Name, err)
		}
		if p.PinGroup < 1 || p.PinGroup > re.NumSubexp() || p.SignalGroup > re.NumSubexp() {
			return nil, fmt.Errorf("projectingest: pin pattern %q: group out of range", p.Name)
		}
		for _, g := range p.Files {
			if _, err := path.Match(g, ""); err != nil {
				return nil, fmt.Errorf("projectingest: pin pattern %q: glob %q: %w", p.Name, g, err)
			}
		}
		p.re = re
	}
	if r.ClockRegex != "" {
		re, err := regexp.Compile(r.ClockRegex)
		if err != nil || re.NumSubexp() < 1 {
			return nil, fmt.Errorf("projectingest: invalid clock_regex")
		}
		r.clockRe = re
	}
	r.skip = map[string]bool{}
	for _, d := range r.SkipDirs {
		r.skip[d] = true
	}
	for i := range r.Frameworks {
		lowerAll(r.Frameworks[i].Markers)
	}
	for i := range r.MCUFamilies {
		lowerAll(r.MCUFamilies[i].Keywords)
	}
	for i := range r.Peripherals {
		lowerAll(r.Peripherals[i].Markers)
	}
	for i := range r.Sensors {
		lowerAll(r.Sensors[i].Keywords)
	}
	for i := range r.PowerRails {
		lowerAll(r.PowerRails[i].Markers)
	}
	return &r, nil
}

func lowerAll(s []string) {
	for i := range s {
		s[i] = strings.ToLower(s[i])
	}
}

// ShouldSkipDir reports whether a directory name is excluded from walks.
func (r *Registry) ShouldSkipDir(name string) bool { return r.skip[name] }

// Language returns the language for a slash-separated relative path, or "".
func (r *Registry) Language(rel string) string {
	return r.langByExt[strings.ToLower(path.Ext(rel))]
}

func (r *Registry) buildSystems(rel string) []string {
	base := strings.ToLower(path.Base(rel))
	out := append([]string(nil), r.buildByName[base]...)
	return append(out, r.buildByExt[strings.ToLower(path.Ext(base))]...)
}

// IsRelevant reports whether a file should be read and analysed.
func (r *Registry) IsRelevant(rel string) bool {
	return r.Language(rel) != "" || len(r.buildSystems(rel)) > 0
}

// Finding is the set of facts detected in one file.
type Finding struct {
	Language     string
	BuildSystems []string
	Frameworks   []string
	FamilyVotes  map[string]int
	Peripherals  []DetectedPeripheral
	Pins         []PinAssignment
	Sensors      []DetectedSensor
	PowerRails   []PowerRail
	ClockMHz     float64
}

const (
	voteFramework = 5
	voteKeyword   = 3
)

// Analyze runs every detector against one file's text.
func (r *Registry) Analyze(rel, text string) Finding {
	f := Finding{Language: r.Language(rel), BuildSystems: r.buildSystems(rel), FamilyVotes: map[string]int{}}
	lower := strings.ToLower(text)

	for _, fw := range r.Frameworks {
		if len(fw.Languages) > 0 && !contains(fw.Languages, f.Language) {
			continue
		}
		if anyMarker(lower, fw.Markers) {
			f.Frameworks = append(f.Frameworks, fw.Name)
			if fw.MCUFamily != "" {
				f.FamilyVotes[fw.MCUFamily] += voteFramework
			}
		}
	}
	for _, m := range r.MCUFamilies {
		if anyMarker(lower, m.Keywords) {
			f.FamilyVotes[m.Family] += voteKeyword
		}
	}
	for _, p := range r.Peripherals {
		if anyMarker(lower, p.Markers) {
			f.Peripherals = append(f.Peripherals, DetectedPeripheral{Name: p.Name, Kind: p.Kind, Source: rel})
		}
	}
	base := strings.ToLower(path.Base(rel))
	for _, p := range r.PinPatterns {
		if !globMatch(p.Files, base) {
			continue
		}
		for _, m := range p.re.FindAllStringSubmatch(text, -1) {
			pin := strings.TrimSpace(m[p.PinGroup])
			if pin == "" {
				continue
			}
			if p.Uppercase {
				pin = strings.ToUpper(pin)
			}
			if p.PinPrefix != "" && !strings.HasPrefix(pin, p.PinPrefix) {
				pin = p.PinPrefix + pin
			}
			sig := p.Signal
			if p.SignalGroup > 0 {
				sig = strings.TrimSpace(m[p.SignalGroup])
				if p.Uppercase {
					sig = strings.ToUpper(sig)
				}
			}
			f.Pins = append(f.Pins, PinAssignment{Pin: pin, Signal: sig, Source: rel})
		}
	}
	for _, s := range r.Sensors {
		if anyMarker(lower, s.Keywords) {
			f.Sensors = append(f.Sensors, DetectedSensor{PartNumber: s.PartNumber, Kind: s.Kind, Bus: s.Bus, Address: s.Address, Source: rel})
		}
	}
	for _, p := range r.PowerRails {
		if anyMarker(lower, p.Markers) {
			f.PowerRails = append(f.PowerRails, PowerRail{Name: p.Name, VoltageV: p.VoltageV, MaxCurrentA: p.MaxCurrentA, Source: rel})
		}
	}
	if r.clockRe != nil {
		if m := r.clockRe.FindStringSubmatch(text); m != nil {
			var mhz float64
			if _, err := fmt.Sscanf(m[1], "%g", &mhz); err == nil {
				f.ClockMHz = mhz
			}
		}
	}
	return f
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func anyMarker(lowerText string, markers []string) bool {
	for _, m := range markers {
		if m != "" && strings.Contains(lowerText, m) {
			return true
		}
	}
	return false
}

func globMatch(globs []string, base string) bool {
	if len(globs) == 0 {
		return true
	}
	for _, g := range globs {
		if ok, _ := path.Match(g, base); ok {
			return true
		}
	}
	return false
}
