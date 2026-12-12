package projectingest

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// ValidateRulesetJSON parses and validates a JSON detector ruleset without
// modifying any active registry.
func ValidateRulesetJSON(data []byte) error {
	_, err := LoadRegistry(data)
	return err
}

// ExtendDefaultRegistry merges one or more custom JSON detector rulesets on
// top of the embedded default detectors.json and returns a freshly compiled
// Registry.
func ExtendDefaultRegistry(extraJSON ...[]byte) (*Registry, error) {
	base, err := DefaultRegistry()
	if err != nil {
		return nil, err
	}
	overlays := make([]*Registry, 0, len(extraJSON))
	for i, raw := range extraJSON {
		if len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		ov, err := LoadRegistry(raw)
		if err != nil {
			return nil, fmt.Errorf("projectingest: overlay[%d]: %w", i, err)
		}
		overlays = append(overlays, ov)
	}
	return MergeRegistries(base, overlays...)
}

// MergeRegistries combines base with one or more overlay registries into a
// single newly compiled immutable Registry.
func MergeRegistries(base *Registry, overlays ...*Registry) (*Registry, error) {
	if base == nil {
		return nil, errors.New("projectingest: nil base registry")
	}
	merged := Registry{
		SkipDirs:    append([]string(nil), base.SkipDirs...),
		Languages:   append([]languageRule(nil), base.Languages...),
		BuildSys:    append([]buildRule(nil), base.BuildSys...),
		Frameworks:  append([]frameworkRule(nil), base.Frameworks...),
		MCUFamilies: append([]mcuRule(nil), base.MCUFamilies...),
		Peripherals: append([]peripheralRule(nil), base.Peripherals...),
		PinPatterns: append([]pinRule(nil), base.PinPatterns...),
		Sensors:     append([]sensorRule(nil), base.Sensors...),
		PowerRails:  append([]railRule(nil), base.PowerRails...),
		ClockRegex:  base.ClockRegex,
	}
	for _, ov := range overlays {
		if ov == nil {
			continue
		}
		merged.SkipDirs = append(merged.SkipDirs, ov.SkipDirs...)
		merged.Languages = append(merged.Languages, ov.Languages...)
		merged.BuildSys = append(merged.BuildSys, ov.BuildSys...)
		merged.Frameworks = append(merged.Frameworks, ov.Frameworks...)
		merged.MCUFamilies = append(merged.MCUFamilies, ov.MCUFamilies...)
		merged.Peripherals = append(merged.Peripherals, ov.Peripherals...)
		merged.PinPatterns = append(merged.PinPatterns, ov.PinPatterns...)
		merged.Sensors = append(merged.Sensors, ov.Sensors...)
		merged.PowerRails = append(merged.PowerRails, ov.PowerRails...)
		if ov.ClockRegex != "" {
			merged.ClockRegex = ov.ClockRegex
		}
	}
	raw, err := json.Marshal(&merged)
	if err != nil {
		return nil, fmt.Errorf("projectingest: marshal merged registry: %w", err)
	}
	return LoadRegistry(raw)
}

// RulesetRegistry is a concurrency-safe store where host applications can
// register named JSON detector rulesets on top of the embedded defaults.
type RulesetRegistry struct {
	mu       sync.RWMutex
	rulesets map[string][]byte
	cached   *Registry
}

// NewRulesetRegistry constructs an empty RulesetRegistry backed by DefaultRegistry.
func NewRulesetRegistry() *RulesetRegistry {
	return &RulesetRegistry{
		rulesets: make(map[string][]byte),
	}
}

// RegisterJSON validates and registers a named JSON detector ruleset.
func (rr *RulesetRegistry) RegisterJSON(name string, data []byte) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("projectingest: ruleset name is required")
	}
	if err := ValidateRulesetJSON(data); err != nil {
		return fmt.Errorf("projectingest: ruleset %q: %w", name, err)
	}
	cp := make([]byte, len(data))
	copy(cp, data)

	rr.mu.Lock()
	rr.rulesets[name] = cp
	rr.cached = nil
	rr.mu.Unlock()
	return nil
}

// Unregister removes a previously registered ruleset by name.
func (rr *RulesetRegistry) Unregister(name string) {
	rr.mu.Lock()
	delete(rr.rulesets, strings.TrimSpace(name))
	rr.cached = nil
	rr.mu.Unlock()
}

// Names returns the sorted list of registered custom ruleset names.
func (rr *RulesetRegistry) Names() []string {
	rr.mu.RLock()
	defer rr.mu.RUnlock()
	out := make([]string, 0, len(rr.rulesets))
	for k := range rr.rulesets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Compiled returns the cached merged Registry combining DefaultRegistry with
// all registered custom JSON rulesets in deterministic name order.
func (rr *RulesetRegistry) Compiled() (*Registry, error) {
	rr.mu.RLock()
	if rr.cached != nil {
		c := rr.cached
		rr.mu.RUnlock()
		return c, nil
	}
	names := make([]string, 0, len(rr.rulesets))
	for k := range rr.rulesets {
		names = append(names, k)
	}
	sort.Strings(names)
	blobs := make([][]byte, 0, len(names))
	for _, n := range names {
		blobs = append(blobs, rr.rulesets[n])
	}
	rr.mu.RUnlock()

	reg, err := ExtendDefaultRegistry(blobs...)
	if err != nil {
		return nil, err
	}
	rr.mu.Lock()
	rr.cached = reg
	rr.mu.Unlock()
	return reg, nil
}

// IngestFiles scans an in-memory map of relative slash-separated file paths to
// contents using the same containment and resource limits as IngestDirectory.
func IngestFiles(projectName string, files map[string][]byte, opts Options) (*Report, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("%w: empty file map", ErrInvalidPath)
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(projectName) == "" {
		projectName = "memory_project"
	}

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	acc := newAccumulator("files", projectName, projectName, opts.Registry)
	var total int64
	var scanned int

	for _, rawPath := range paths {
		rel, err := zipEntryPath(rawPath, opts.MaxDepth)
		if err != nil {
			return nil, err
		}
		// Skip files inside excluded directories.
		skip := false
		for _, seg := range strings.Split(path.Dir(rel), "/") {
			if seg != "." && opts.Registry.ShouldSkipDir(seg) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}

		data := files[rawPath]
		scanned++
		if scanned > opts.MaxFiles {
			return nil, fmt.Errorf("%w: more than %d files", ErrLimitExceeded, opts.MaxFiles)
		}
		if int64(len(data)) > opts.MaxFileBytes {
			return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrLimitExceeded, rel, opts.MaxFileBytes)
		}
		total += int64(len(data))
		if total > opts.MaxTotalBytes {
			return nil, fmt.Errorf("%w: total bytes exceed %d", ErrLimitExceeded, opts.MaxTotalBytes)
		}
		if opts.Registry.IsRelevant(rel) {
			acc.addFile(rel, data)
		}
	}
	acc.rep.FilesScanned = scanned
	acc.rep.TotalBytes = total
	return acc.finalize(), nil
}
