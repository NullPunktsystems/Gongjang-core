package bench

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	// MaxSigrokArchiveBytes caps both the compressed .sr archive size and the
	// total uncompressed bytes read across all zip entries (zip-bomb defense).
	MaxSigrokArchiveBytes = 32 << 20 // 32 MiB

	maxSigrokEntries  = 1024
	maxSigrokChannels = 64
)

var (
	// ErrSigrokTooLarge is returned when a .sr archive or its decompressed
	// payload exceeds MaxSigrokArchiveBytes.
	ErrSigrokTooLarge = errors.New("bench: sigrok archive exceeds 32 MiB limit")

	// ErrSigrokZipSlip is returned when a .sr zip entry contains path traversal,
	// absolute paths, backslashes, symlinks, or control characters.
	ErrSigrokZipSlip = errors.New("bench: sigrok archive contains unsafe zip entry path")

	// ErrSigrokFormat is returned when a .sr archive is missing metadata or
	// contains malformed headers/chunks.
	ErrSigrokFormat = errors.New("bench: invalid sigrok archive format")
)

// LogicChannel holds the decoded binary samples and edge/frequency/PWM analysis
// for a single digital logic analyzer channel.
type LogicChannel struct {
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	Samples       []uint8 `json:"samples"`
	RisingEdges   int     `json:"rising_edges"`
	FallingEdges  int     `json:"falling_edges"`
	Transitions   int     `json:"transitions"`
	FrequencyHz   float64 `json:"frequency_hz"`
	DutyCyclePct  float64 `json:"duty_cycle_pct"`
	HighDurationS float64 `json:"high_duration_s"`
	LowDurationS  float64 `json:"low_duration_s"`
	IsPWM         bool    `json:"is_pwm"`
	DominantState string  `json:"dominant_state"` // HIGH, LOW, PWM, TOGGLING
}

// LogicCapture represents a parsed Sigrok .sr multi-channel digital capture.
type LogicCapture struct {
	Version      string         `json:"version"`
	CaptureFile  string         `json:"capture_file"`
	SampleRateHz float64        `json:"sample_rate_hz"`
	UnitSize     int            `json:"unit_size"`
	TotalSamples int            `json:"total_samples"`
	DurationSec  float64        `json:"duration_sec"`
	Channels     []LogicChannel `json:"channels"`
}

// ParseSigrokFile opens and parses a Sigrok .sr zip archive from disk.
func ParseSigrokFile(filePath string) (*LogicCapture, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("stat sigrok file: %w", err)
	}
	if info.Size() > MaxSigrokArchiveBytes {
		return nil, ErrSigrokTooLarge
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open sigrok file: %w", err)
	}
	defer func() { _ = f.Close() }()
	return ParseSigrokReader(f, info.Size())
}

// ParseSigrokBytes parses an in-memory Sigrok .sr zip archive.
func ParseSigrokBytes(data []byte) (*LogicCapture, error) {
	if int64(len(data)) > MaxSigrokArchiveBytes {
		return nil, ErrSigrokTooLarge
	}
	return ParseSigrokReader(bytes.NewReader(data), int64(len(data)))
}

// ParseSigrokReader parses a Sigrok .sr zip archive from r with strict zip-slip
// and 32 MiB decompressed-size caps.
func ParseSigrokReader(r io.ReaderAt, size int64) (*LogicCapture, error) {
	if r == nil || size <= 0 {
		return nil, fmt.Errorf("%w: empty reader", ErrSigrokFormat)
	}
	if size > MaxSigrokArchiveBytes {
		return nil, ErrSigrokTooLarge
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: open zip: %w", ErrSigrokFormat, err)
	}
	if len(zr.File) > maxSigrokEntries {
		return nil, fmt.Errorf("%w: too many zip entries (%d)", ErrSigrokFormat, len(zr.File))
	}

	entries := make(map[string]*zip.File, len(zr.File))
	for _, zf := range zr.File {
		if err := validateSigrokEntry(zf); err != nil {
			return nil, err
		}
		cleanName := path.Clean(zf.Name)
		entries[cleanName] = zf
	}

	var totalRead int64

	version := "2"
	if vf, ok := entries["version"]; ok {
		vb, err := readZipEntryBounded(vf, &totalRead, MaxSigrokArchiveBytes)
		if err != nil {
			return nil, fmt.Errorf("read version: %w", err)
		}
		if v := strings.TrimSpace(string(vb)); v != "" {
			version = v
		}
	}

	metaFile, ok := entries["metadata"]
	if !ok {
		return nil, fmt.Errorf("%w: missing metadata entry", ErrSigrokFormat)
	}
	metaBytes, err := readZipEntryBounded(metaFile, &totalRead, MaxSigrokArchiveBytes)
	if err != nil {
		return nil, fmt.Errorf("read metadata: %w", err)
	}
	meta, err := parseSigrokMetadata(metaBytes)
	if err != nil {
		return nil, err
	}

	type logicChunk struct {
		index int
		file  *zip.File
	}
	prefix := meta.captureFile + "-"
	chunks := []logicChunk{}
	for name, zf := range entries {
		if zf.FileInfo().IsDir() {
			continue
		}
		if name == meta.captureFile {
			chunks = append(chunks, logicChunk{index: 0, file: zf})
			continue
		}
		if strings.HasPrefix(name, prefix) {
			idxStr := strings.TrimPrefix(name, prefix)
			idx, convErr := strconv.Atoi(idxStr)
			if convErr == nil && idx >= 0 {
				chunks = append(chunks, logicChunk{index: idx, file: zf})
			}
		}
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("%w: no %s chunks found", ErrSigrokFormat, meta.captureFile)
	}
	sort.Slice(chunks, func(i, j int) bool {
		return chunks[i].index < chunks[j].index
	})

	var rawLogic bytes.Buffer
	for _, ch := range chunks {
		chunkData, err := readZipEntryBounded(ch.file, &totalRead, MaxSigrokArchiveBytes)
		if err != nil {
			return nil, fmt.Errorf("read chunk %s: %w", ch.file.Name, err)
		}
		rawLogic.Write(chunkData)
	}

	rawBytes := rawLogic.Bytes()
	unitSize := meta.unitSize
	if unitSize <= 0 {
		unitSize = (meta.totalProbes + 7) / 8
	}
	if unitSize <= 0 || unitSize > 8 {
		return nil, fmt.Errorf("%w: unsupported unitsize %d", ErrSigrokFormat, unitSize)
	}
	if len(rawBytes)%unitSize != 0 {
		return nil, fmt.Errorf("%w: logic payload %d bytes not divisible by unitsize %d", ErrSigrokFormat, len(rawBytes), unitSize)
	}

	totalSamples := len(rawBytes) / unitSize
	numProbes := meta.totalProbes
	if numProbes <= 0 {
		numProbes = unitSize * 8
	}
	if numProbes > maxSigrokChannels {
		return nil, fmt.Errorf("%w: channel count %d exceeds limit %d", ErrSigrokFormat, numProbes, maxSigrokChannels)
	}

	channels := make([]LogicChannel, numProbes)
	for ch := range numProbes {
		name := meta.probeNames[ch+1]
		if name == "" {
			name = fmt.Sprintf("D%d", ch)
		}
		samples := make([]uint8, totalSamples)
		byteOffset := ch / 8
		bitMask := byte(1 << uint(ch%8))
		for s := range totalSamples {
			if rawBytes[s*unitSize+byteOffset]&bitMask != 0 {
				samples[s] = 1
			}
		}
		channels[ch] = analyzeLogicChannel(ch, name, samples, meta.sampleRateHz)
	}

	durationSec := 0.0
	if meta.sampleRateHz > 0 && totalSamples > 0 {
		durationSec = float64(totalSamples) / meta.sampleRateHz
	}

	return &LogicCapture{
		Version:      version,
		CaptureFile:  meta.captureFile,
		SampleRateHz: meta.sampleRateHz,
		UnitSize:     unitSize,
		TotalSamples: totalSamples,
		DurationSec:  durationSec,
		Channels:     channels,
	}, nil
}

type sigrokMetadata struct {
	captureFile  string
	totalProbes  int
	unitSize     int
	sampleRateHz float64
	probeNames   map[int]string
}

func parseSigrokMetadata(data []byte) (sigrokMetadata, error) {
	meta := sigrokMetadata{
		captureFile: "logic-1",
		probeNames:  map[int]string{},
	}

	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "[") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])

		switch {
		case key == "capturefile":
			if val != "" {
				meta.captureFile = val
			}
		case key == "total probes":
			n, err := strconv.Atoi(val)
			if err != nil || n <= 0 || n > maxSigrokChannels {
				return meta, fmt.Errorf("%w: invalid total probes %q", ErrSigrokFormat, val)
			}
			meta.totalProbes = n
		case key == "unitsize":
			n, err := strconv.Atoi(val)
			if err != nil || n <= 0 || n > 8 {
				return meta, fmt.Errorf("%w: invalid unitsize %q", ErrSigrokFormat, val)
			}
			meta.unitSize = n
		case key == "samplerate":
			hz, err := parseSigrokSampleRate(val)
			if err != nil {
				return meta, fmt.Errorf("%w: invalid samplerate %q: %w", ErrSigrokFormat, val, err)
			}
			meta.sampleRateHz = hz
		case strings.HasPrefix(key, "probe"):
			idxStr := strings.TrimPrefix(key, "probe")
			idx, err := strconv.Atoi(idxStr)
			if err == nil && idx >= 1 && idx <= maxSigrokChannels {
				meta.probeNames[idx] = val
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return meta, fmt.Errorf("%w: scan metadata: %w", ErrSigrokFormat, err)
	}
	if meta.totalProbes == 0 && len(meta.probeNames) > 0 {
		for idx := range meta.probeNames {
			if idx > meta.totalProbes {
				meta.totalProbes = idx
			}
		}
	}
	if meta.totalProbes == 0 && meta.unitSize == 0 {
		return meta, fmt.Errorf("%w: metadata missing total probes and unitsize", ErrSigrokFormat)
	}
	return meta, nil
}

func parseSigrokSampleRate(raw string) (float64, error) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return 0, errors.New("empty samplerate")
	}

	numPart := fields[0]
	unitPart := ""
	if len(fields) >= 2 {
		unitPart = strings.ToLower(fields[1])
	} else {
		splitIdx := len(numPart)
		for i, r := range numPart {
			if (r < '0' || r > '9') && r != '.' && r != 'e' && r != 'E' && r != '+' && r != '-' {
				splitIdx = i
				break
			}
		}
		unitPart = strings.ToLower(numPart[splitIdx:])
		numPart = numPart[:splitIdx]
	}

	val, err := strconv.ParseFloat(numPart, 64)
	if err != nil || !isFinite(val) || val <= 0 {
		return 0, fmt.Errorf("invalid numeric rate %q", numPart)
	}

	mult := 1.0
	switch unitPart {
	case "", "hz":
		mult = 1.0
	case "khz":
		mult = 1e3
	case "mhz":
		mult = 1e6
	case "ghz":
		mult = 1e9
	default:
		return 0, fmt.Errorf("unknown frequency unit %q", unitPart)
	}
	return val * mult, nil
}

func analyzeLogicChannel(index int, name string, samples []uint8, sampleRateHz float64) LogicChannel {
	ch := LogicChannel{
		Index:         index,
		Name:          name,
		Samples:       samples,
		DominantState: "LOW",
	}
	if len(samples) == 0 {
		return ch
	}

	highCount := 0
	var risingIndices []int
	prev := samples[0]
	if prev != 0 {
		highCount++
	}
	for i := 1; i < len(samples); i++ {
		cur := samples[i]
		if cur != 0 {
			highCount++
		}
		if prev == 0 && cur != 0 {
			ch.RisingEdges++
			risingIndices = append(risingIndices, i)
		} else if prev != 0 && cur == 0 {
			ch.FallingEdges++
		}
		prev = cur
	}

	ch.Transitions = ch.RisingEdges + ch.FallingEdges
	ch.DutyCyclePct = (float64(highCount) / float64(len(samples))) * 100.0
	if sampleRateHz > 0 {
		ch.HighDurationS = float64(highCount) / sampleRateHz
		ch.LowDurationS = float64(len(samples)-highCount) / sampleRateHz
	}

	if sampleRateHz > 0 && len(risingIndices) >= 2 {
		totalSpan := risingIndices[len(risingIndices)-1] - risingIndices[0]
		if totalSpan > 0 {
			avgPeriodSamples := float64(totalSpan) / float64(len(risingIndices)-1)
			ch.FrequencyHz = sampleRateHz / avgPeriodSamples
		}
	} else if sampleRateHz > 0 && ch.Transitions >= 2 {
		ch.FrequencyHz = (float64(ch.Transitions) / 2.0) * (sampleRateHz / float64(len(samples)))
	}

	switch {
	case ch.Transitions == 0 && highCount == len(samples):
		ch.DominantState = "HIGH"
	case ch.Transitions == 0 && highCount == 0:
		ch.DominantState = "LOW"
	case len(risingIndices) >= 2 && ch.DutyCyclePct > 1.0 && ch.DutyCyclePct < 99.0:
		ch.IsPWM = true
		ch.DominantState = "PWM"
	default:
		ch.DominantState = "TOGGLING"
	}

	return ch
}

func validateSigrokEntry(zf *zip.File) error {
	name := zf.Name
	if name == "" {
		return fmt.Errorf("%w: empty entry name", ErrSigrokZipSlip)
	}
	if zf.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symlink entry %q", ErrSigrokZipSlip, name)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || strings.Contains(name, "\\") {
		return fmt.Errorf("%w: unsafe path %q", ErrSigrokZipSlip, name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7F {
			return fmt.Errorf("%w: control char in %q", ErrSigrokZipSlip, name)
		}
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: path traversal in %q", ErrSigrokZipSlip, name)
		}
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("%w: normalized traversal in %q", ErrSigrokZipSlip, name)
	}
	if zf.UncompressedSize64 > MaxSigrokArchiveBytes {
		return ErrSigrokTooLarge
	}
	return nil
}

func readZipEntryBounded(zf *zip.File, totalRead *int64, limit int64) ([]byte, error) {
	remaining := limit - *totalRead
	if remaining < 0 {
		return nil, ErrSigrokTooLarge
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, remaining+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > remaining {
		return nil, ErrSigrokTooLarge
	}
	*totalRead += int64(len(data))
	return data, nil
}
