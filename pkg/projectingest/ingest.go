// Package projectingest walks firmware and hardware projects (a directory, a
// zip archive, or a single snippet), and reports languages, build systems,
// frameworks, MCU family, peripherals, pin assignments, sensors and power
// rails. All detection rules live in data/detectors.json and are compiled
// into a Registry; no language- or vendor-specific logic is hard-coded here.
package projectingest

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// DefaultMaxTotalBytes caps total ingested bytes.
	DefaultMaxTotalBytes int64 = 64 << 20
	// DefaultMaxFiles caps scanned files per project.
	DefaultMaxFiles = 2000
	// DefaultMaxFileBytes caps a single source file.
	DefaultMaxFileBytes int64 = 4 << 20
	// DefaultMaxDepth caps path nesting.
	DefaultMaxDepth = 16
)

var (
	ErrInvalidPath     = errors.New("projectingest: invalid or escaping path")
	ErrSymlinkRejected = errors.New("projectingest: symlink rejected")
	ErrLimitExceeded   = errors.New("projectingest: resource limit exceeded")
)

// Options bounds resource use and optionally supplies a custom Registry.
type Options struct {
	MaxTotalBytes int64
	MaxFiles      int
	MaxFileBytes  int64
	MaxDepth      int
	// Registry overrides the embedded detector table.
	Registry *Registry
}

func (o Options) normalized() (Options, error) {
	if o.MaxTotalBytes <= 0 || o.MaxTotalBytes > DefaultMaxTotalBytes {
		o.MaxTotalBytes = DefaultMaxTotalBytes
	}
	if o.MaxFiles <= 0 || o.MaxFiles > DefaultMaxFiles {
		o.MaxFiles = DefaultMaxFiles
	}
	if o.MaxFileBytes <= 0 || o.MaxFileBytes > DefaultMaxFileBytes {
		o.MaxFileBytes = DefaultMaxFileBytes
	}
	if o.MaxDepth <= 0 || o.MaxDepth > DefaultMaxDepth {
		o.MaxDepth = DefaultMaxDepth
	}
	if o.Registry == nil {
		reg, err := DefaultRegistry()
		if err != nil {
			return o, err
		}
		o.Registry = reg
	}
	return o, nil
}

// DetectedPeripheral is a hardware peripheral seen in project files.
type DetectedPeripheral struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

// PinAssignment is an explicit or inferred pin mapping.
type PinAssignment struct {
	Pin    string `json:"pin"`
	Signal string `json:"signal"`
	Source string `json:"source"`
}

// DetectedSensor is an external sensor or companion IC referenced in the project.
type DetectedSensor struct {
	PartNumber string `json:"part_number"`
	Kind       string `json:"kind"`
	Bus        string `json:"bus"`
	Address    uint8  `json:"address,omitempty"`
	Source     string `json:"source"`
}

// PowerRail is an inferred supply rail.
type PowerRail struct {
	Name        string  `json:"name"`
	VoltageV    float64 `json:"voltage_v"`
	MaxCurrentA float64 `json:"max_current_a"`
	Source      string  `json:"source"`
}

// Report summarises everything detected in a project. Slices are sorted and
// deduplicated so output is stable across runs.
type Report struct {
	SourceKind   string               `json:"source_kind"` // "directory", "zip", "snippet"
	SourceRef    string               `json:"source_ref"`
	ProjectName  string               `json:"project_name"`
	Languages    []string             `json:"languages"`
	BuildSystems []string             `json:"build_systems"`
	Frameworks   []string             `json:"frameworks"`
	MCUFamily    string               `json:"mcu_family"`
	ClockFreqMHz float64              `json:"clock_freq_mhz"`
	Peripherals  []DetectedPeripheral `json:"peripherals"`
	Pins         []PinAssignment      `json:"pin_assignments"`
	Sensors      []DetectedSensor     `json:"sensors"`
	PowerRails   []PowerRail          `json:"power_rails"`
	FilesScanned int                  `json:"files_scanned"`
	TotalBytes   int64                `json:"total_bytes"`
	Confidence   float64              `json:"confidence"`
}

type accumulator struct {
	rep     Report
	reg     *Registry
	langs   map[string]bool
	builds  map[string]bool
	frames  map[string]bool
	votes   map[string]int
	periphs map[string]DetectedPeripheral
	pins    map[string]PinAssignment
	sensors map[string]DetectedSensor
	rails   map[string]PowerRail
}

func newAccumulator(kind, ref, name string, reg *Registry) *accumulator {
	return &accumulator{
		rep:     Report{SourceKind: kind, SourceRef: ref, ProjectName: name},
		reg:     reg,
		langs:   map[string]bool{},
		builds:  map[string]bool{},
		frames:  map[string]bool{},
		votes:   map[string]int{},
		periphs: map[string]DetectedPeripheral{},
		pins:    map[string]PinAssignment{},
		sensors: map[string]DetectedSensor{},
		rails:   map[string]PowerRail{},
	}
}

func (a *accumulator) addFile(rel string, data []byte) {
	if len(data) == 0 || bytes.IndexByte(data[:min(len(data), 512)], 0) >= 0 {
		return
	}
	f := a.reg.Analyze(rel, string(data))
	if f.Language != "" {
		a.langs[f.Language] = true
	}
	for _, b := range f.BuildSystems {
		a.builds[b] = true
	}
	for _, fw := range f.Frameworks {
		a.frames[fw] = true
	}
	for fam, v := range f.FamilyVotes {
		a.votes[fam] += v
	}
	for _, p := range f.Peripherals {
		if _, ok := a.periphs[p.Name]; !ok {
			a.periphs[p.Name] = p
		}
	}
	for _, p := range f.Pins {
		k := p.Pin + "|" + p.Signal
		if _, ok := a.pins[k]; !ok {
			a.pins[k] = p
		}
	}
	for _, s := range f.Sensors {
		if _, ok := a.sensors[s.PartNumber]; !ok {
			a.sensors[s.PartNumber] = s
		}
	}
	for _, r := range f.PowerRails {
		if _, ok := a.rails[r.Name]; !ok {
			a.rails[r.Name] = r
		}
	}
	if f.ClockMHz > 0 && a.rep.ClockFreqMHz == 0 {
		a.rep.ClockFreqMHz = f.ClockMHz
	}
}

func (a *accumulator) finalize() *Report {
	r := a.rep
	r.Languages = sortedKeys(a.langs)
	r.BuildSystems = sortedKeys(a.builds)
	r.Frameworks = sortedKeys(a.frames)

	best, bestVotes := "", 0
	for fam, v := range a.votes {
		if v > bestVotes || (v == bestVotes && fam < best) {
			best, bestVotes = fam, v
		}
	}
	r.MCUFamily = best

	r.Peripherals = sortedValues(a.periphs, func(x, y DetectedPeripheral) bool { return x.Name < y.Name })
	r.Pins = sortedValues(a.pins, func(x, y PinAssignment) bool {
		if x.Pin != y.Pin {
			return x.Pin < y.Pin
		}
		return x.Signal < y.Signal
	})
	r.Sensors = sortedValues(a.sensors, func(x, y DetectedSensor) bool { return x.PartNumber < y.PartNumber })
	r.PowerRails = sortedValues(a.rails, func(x, y PowerRail) bool { return x.Name < y.Name })

	conf := 0.0
	for _, ok := range []bool{
		len(r.Languages) > 0, r.MCUFamily != "", len(r.Peripherals) > 0,
		len(r.Pins) > 0, len(r.Sensors) > 0 || len(r.BuildSystems) > 0,
	} {
		if ok {
			conf += 0.2
		}
	}
	r.Confidence = conf
	return &r
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedValues[T any](m map[string]T, less func(a, b T) bool) []T {
	out := make([]T, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

// IngestDirectory scans dir. Symlinks, escaping paths, and anything beyond the
// configured file-count, size, or depth limits are rejected.
func IngestDirectory(dir string, opts Options) (*Report, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: empty directory path", ErrInvalidPath)
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: root %q", ErrSymlinkRejected, dir)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", dir, err)
	}

	acc := newAccumulator("directory", abs, filepath.Base(abs), opts.Registry)
	var total int64
	var files int
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == abs {
			return nil
		}
		rel, err := filepath.Rel(abs, p)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidPath, err)
		}
		rel = filepath.ToSlash(rel)
		if err := checkRel(rel, opts.MaxDepth); err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if opts.Registry.ShouldSkipDir(d.Name()) {
				return nil
			}
			return fmt.Errorf("%w: %s", ErrSymlinkRejected, rel)
		}
		if d.IsDir() {
			if opts.Registry.ShouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		files++
		if files > opts.MaxFiles {
			return fmt.Errorf("%w: more than %d files", ErrLimitExceeded, opts.MaxFiles)
		}
		if !opts.Registry.IsRelevant(rel) {
			return nil
		}
		data, err := readBounded(p, min(opts.MaxFileBytes, opts.MaxTotalBytes-total))
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		total += int64(len(data))
		acc.addFile(rel, data)
		return nil
	})
	if err != nil {
		return nil, err
	}
	acc.rep.FilesScanned, acc.rep.TotalBytes = files, total
	return acc.finalize(), nil
}

// IngestZip scans an in-memory zip archive with zip-slip containment and
// decompression-bomb limits.
func IngestZip(data []byte, opts Options) (*Report, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty zip archive", ErrInvalidPath)
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > opts.MaxTotalBytes {
		return nil, fmt.Errorf("%w: archive exceeds %d bytes", ErrLimitExceeded, opts.MaxTotalBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// zip.ErrInsecurePath still yields a usable reader; every entry is
	// re-validated by zipEntryPath below.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("open zip: %w", err)
	}
	acc := newAccumulator("zip", "memory.zip", "zip_project", opts.Registry)
	var total int64
	var files int
	for _, f := range zr.File {
		rel, err := zipEntryPath(f.Name, opts.MaxDepth)
		if err != nil {
			return nil, err
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: entry %q", ErrSymlinkRejected, f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&(fs.ModeDevice|fs.ModeCharDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0 {
			return nil, fmt.Errorf("%w: special file %q", ErrInvalidPath, f.Name)
		}
		files++
		if files > opts.MaxFiles {
			return nil, fmt.Errorf("%w: more than %d files", ErrLimitExceeded, opts.MaxFiles)
		}
		relevant := opts.Registry.IsRelevant(rel)
		n, content, err := readEntry(f, min(opts.MaxFileBytes, opts.MaxTotalBytes-total), relevant)
		if err != nil {
			return nil, fmt.Errorf("extract %q: %w", rel, err)
		}
		total += n
		if relevant {
			acc.addFile(rel, content)
		}
	}
	acc.rep.FilesScanned, acc.rep.TotalBytes = files, total
	return acc.finalize(), nil
}

// IngestSnippet analyses one pasted source file. filename decides which
// detectors apply; it must have a recognised extension.
func IngestSnippet(filename, code string, opts Options) (*Report, error) {
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("%w: empty snippet", ErrInvalidPath)
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if int64(len(code)) > opts.MaxFileBytes {
		return nil, fmt.Errorf("%w: snippet exceeds %d bytes", ErrLimitExceeded, opts.MaxFileBytes)
	}
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if name == "." || name == "/" || name == ".." || strings.ContainsRune(name, 0) {
		return nil, fmt.Errorf("%w: bad snippet filename %q", ErrInvalidPath, filename)
	}
	acc := newAccumulator("snippet", name, strings.TrimSuffix(name, path.Ext(name)), opts.Registry)
	acc.addFile(name, []byte(code))
	acc.rep.FilesScanned, acc.rep.TotalBytes = 1, int64(len(code))
	return acc.finalize(), nil
}

func checkRel(rel string, maxDepth int) error {
	if rel == "" || strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	if n := strings.Count(rel, "/") + 1; n > maxDepth {
		return fmt.Errorf("%w: depth %d exceeds %d (%q)", ErrLimitExceeded, n, maxDepth, rel)
	}
	return nil
}

func zipEntryPath(name string, maxDepth int) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: empty or NUL entry name", ErrInvalidPath)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || (len(name) >= 2 && name[1] == ':') {
		return "", fmt.Errorf("%w: absolute entry %q", ErrInvalidPath, name)
	}
	norm := strings.ReplaceAll(name, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: traversal in %q", ErrInvalidPath, name)
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." {
		return "", fmt.Errorf("%w: entry %q", ErrInvalidPath, name)
	}
	if err := checkRel(cleaned, maxDepth); err != nil {
		return "", err
	}
	return cleaned, nil
}

func readBounded(p string, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, ErrLimitExceeded
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: file exceeds %d bytes", ErrLimitExceeded, limit)
	}
	return data, nil
}

// readEntry decompresses up to limit bytes, always counting them so lying
// headers cannot hide a bomb in files whose content is discarded.
func readEntry(f *zip.File, limit int64, keep bool) (int64, []byte, error) {
	if limit < 0 {
		return 0, nil, ErrLimitExceeded
	}
	rc, err := f.Open()
	if err != nil {
		return 0, nil, err
	}
	defer rc.Close()
	lr := io.LimitReader(rc, limit+1)
	if !keep {
		n, err := io.Copy(io.Discard, lr)
		if err != nil {
			return 0, nil, err
		}
		if n > limit {
			return 0, nil, fmt.Errorf("%w: entry exceeds %d bytes", ErrLimitExceeded, limit)
		}
		return n, nil, nil
	}
	data, err := io.ReadAll(lr)
	if err != nil {
		return 0, nil, err
	}
	if int64(len(data)) > limit {
		return 0, nil, fmt.Errorf("%w: entry exceeds %d bytes", ErrLimitExceeded, limit)
	}
	return int64(len(data)), data, nil
}
