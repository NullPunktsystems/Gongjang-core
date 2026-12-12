// Package bench provides live laboratory bench instrumentation (SCPI/VISA,
// Sigrok logic captures), hardware-vs-simulation overlay analysis, and offline
// interactive assembly & rework guides.
package bench

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultSCPITimeout is the per-operation network deadline applied when no
	// tighter context deadline is set.
	DefaultSCPITimeout = 3 * time.Second

	// DefaultMaxSCPIResponseBytes bounds a single SCPI response to prevent
	// unbounded memory allocation from malformed or hostile instruments.
	DefaultMaxSCPIResponseBytes = 4 << 20 // 4 MiB

	// MaxSCPIResponseCapBytes is the hard upper ceiling for configured read limits.
	MaxSCPIResponseCapBytes = 32 << 20 // 32 MiB

	// maxSCPICommandLen bounds outgoing SCPI command frames.
	maxSCPICommandLen = 4096

	// Safety bounds for programmable bench power supplies.
	maxPSUVoltageV = 1000.0
	maxPSUCurrentA = 500.0
)

var (
	// ErrInvalidCommand is returned when a SCPI command is empty, too long, or
	// contains embedded control/newline characters.
	ErrInvalidCommand = errors.New("bench: invalid scpi command")

	// ErrResponseTooLarge is returned when an instrument response exceeds the
	// configured read byte limit.
	ErrResponseTooLarge = errors.New("bench: scpi response exceeds size limit")

	// ErrInvalidResponse is returned when an instrument response cannot be parsed.
	ErrInvalidResponse = errors.New("bench: invalid scpi response")

	// ErrClosed is returned when operating on a closed transport.
	ErrClosed = errors.New("bench: transport closed")
)

// SCPITransport abstracts a raw IEEE-488.2 / SCPI byte transport (TCP raw socket,
// LXI/VXI-11 adapter, USBTMC bridge, or deterministic in-memory mock).
type SCPITransport interface {
	Write(ctx context.Context, cmd string) error
	Query(ctx context.Context, cmd string) (string, error)
	Close() error
}

// InstrumentID holds the parsed IEEE-488.2 *IDN? identification fields.
type InstrumentID struct {
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Serial       string `json:"serial"`
	Firmware     string `json:"firmware"`
	Raw          string `json:"raw"`
}

// WaveformCapture holds a time-domain oscilloscope waveform acquisition and its
// summary statistics.
type WaveformCapture struct {
	Channel      int       `json:"channel"`
	SampleRateHz float64   `json:"sample_rate_hz"`
	TimebaseSec  float64   `json:"timebase_sec"`
	SamplesV     []float64 `json:"samples_v"`
	VMin         float64   `json:"v_min"`
	VMax         float64   `json:"v_max"`
	VPP          float64   `json:"v_pp"`
	VRMS         float64   `json:"v_rms"`
}

// SCPIClient wraps an SCPITransport with typed IEEE-488.2, DMM, oscilloscope,
// and programmable PSU helpers.
type SCPIClient struct {
	transport SCPITransport
	timeout   time.Duration
}

// NewSCPIClient constructs an SCPIClient over transport with an optional
// default per-command timeout (defaults to DefaultSCPITimeout when <= 0).
func NewSCPIClient(transport SCPITransport, timeout time.Duration) (*SCPIClient, error) {
	if transport == nil {
		return nil, errors.New("bench: nil scpi transport")
	}
	if timeout <= 0 {
		timeout = DefaultSCPITimeout
	}
	return &SCPIClient{
		transport: transport,
		timeout:   timeout,
	}, nil
}

// Close closes the underlying instrument transport.
func (c *SCPIClient) Close() error {
	if c == nil || c.transport == nil {
		return nil
	}
	return c.transport.Close()
}

// Write validates and sends a SCPI command that does not expect a response.
func (c *SCPIClient) Write(ctx context.Context, cmd string) error {
	clean, err := sanitizeSCPICommand(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	return c.transport.Write(ctx, clean)
}

// Query validates and sends a SCPI query command and returns the trimmed reply.
func (c *SCPIClient) Query(ctx context.Context, cmd string) (string, error) {
	clean, err := sanitizeSCPICommand(cmd)
	if err != nil {
		return "", err
	}
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	resp, err := c.transport.Query(ctx, clean)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp), nil
}

// IDN queries IEEE-488.2 *IDN? and parses the comma-separated identity tuple.
func (c *SCPIClient) IDN(ctx context.Context) (InstrumentID, error) {
	raw, err := c.Query(ctx, "*IDN?")
	if err != nil {
		return InstrumentID{}, fmt.Errorf("scpi *IDN?: %w", err)
	}
	if raw == "" {
		return InstrumentID{}, fmt.Errorf("scpi *IDN?: %w: empty response", ErrInvalidResponse)
	}
	parts := strings.Split(raw, ",")
	id := InstrumentID{Raw: raw}
	if len(parts) > 0 {
		id.Manufacturer = strings.TrimSpace(parts[0])
	}
	if len(parts) > 1 {
		id.Model = strings.TrimSpace(parts[1])
	}
	if len(parts) > 2 {
		id.Serial = strings.TrimSpace(parts[2])
	}
	if len(parts) > 3 {
		id.Firmware = strings.TrimSpace(strings.Join(parts[3:], ","))
	}
	return id, nil
}

// Reset sends IEEE-488.2 *RST to reset the instrument to known defaults.
func (c *SCPIClient) Reset(ctx context.Context) error {
	if err := c.Write(ctx, "*RST"); err != nil {
		return fmt.Errorf("scpi *RST: %w", err)
	}
	return nil
}

// MeasureVoltage queries DC voltage on the given channel (channel <= 0 queries
// the active DMM channel with MEAS:VOLT:DC?).
func (c *SCPIClient) MeasureVoltage(ctx context.Context, channel int) (float64, error) {
	cmd := "MEAS:VOLT:DC?"
	if channel > 0 {
		cmd = fmt.Sprintf("MEAS:VOLT:DC? CH%d", channel)
	}
	raw, err := c.Query(ctx, cmd)
	if err != nil {
		return 0, fmt.Errorf("measure voltage ch%d: %w", channel, err)
	}
	val, err := parseSCPIFloat(raw)
	if err != nil {
		return 0, fmt.Errorf("parse voltage ch%d (%q): %w", channel, raw, err)
	}
	return val, nil
}

// CaptureWaveform acquires a waveform from oscilloscope channel ch (>= 1).
func (c *SCPIClient) CaptureWaveform(ctx context.Context, channel int) (*WaveformCapture, error) {
	if channel <= 0 {
		return nil, fmt.Errorf("bench: invalid waveform channel %d", channel)
	}

	sampleRateHz := 1e6
	if sratRaw, err := c.Query(ctx, "ACQ:SRAT?"); err == nil {
		if parsed, pErr := parseSCPIFloat(sratRaw); pErr == nil && parsed > 0 {
			sampleRateHz = parsed
		}
	}

	raw, err := c.Query(ctx, fmt.Sprintf("WAV:DATA? CH%d", channel))
	if err != nil {
		return nil, fmt.Errorf("capture waveform ch%d: %w", channel, err)
	}
	samples, err := parseWaveformSamples(raw)
	if err != nil {
		return nil, fmt.Errorf("parse waveform ch%d: %w", channel, err)
	}
	if len(samples) == 0 {
		return nil, fmt.Errorf("capture waveform ch%d: %w: empty waveform", channel, ErrInvalidResponse)
	}

	vMin, vMax := samples[0], samples[0]
	sumSq := 0.0
	for _, s := range samples {
		if s < vMin {
			vMin = s
		}
		if s > vMax {
			vMax = s
		}
		sumSq += s * s
	}
	vRMS := math.Sqrt(sumSq / float64(len(samples)))
	timebase := float64(len(samples)) / sampleRateHz

	return &WaveformCapture{
		Channel:      channel,
		SampleRateHz: sampleRateHz,
		TimebaseSec:  timebase,
		SamplesV:     samples,
		VMin:         vMin,
		VMax:         vMax,
		VPP:          vMax - vMin,
		VRMS:         vRMS,
	}, nil
}

// SetPSU configures a programmable power supply channel's voltage setpoint,
// current limit, and output enable state.
func (c *SCPIClient) SetPSU(
	ctx context.Context,
	channel int,
	voltageV float64,
	currentLimitA float64,
	enabled bool,
) error {
	if channel <= 0 {
		return fmt.Errorf("bench: invalid psu channel %d", channel)
	}
	if !isFinite(voltageV) || voltageV < 0 || voltageV > maxPSUVoltageV {
		return fmt.Errorf("bench: invalid psu voltage %.4f V", voltageV)
	}
	if !isFinite(currentLimitA) || currentLimitA < 0 || currentLimitA > maxPSUCurrentA {
		return fmt.Errorf("bench: invalid psu current limit %.4f A", currentLimitA)
	}

	cmds := []string{
		fmt.Sprintf("INST:NSEL %d", channel),
		fmt.Sprintf("SOUR:VOLT %.4f", voltageV),
		fmt.Sprintf("SOUR:CURR %.4f", currentLimitA),
	}
	if enabled {
		cmds = append(cmds, "OUTP ON")
	} else {
		cmds = append(cmds, "OUTP OFF")
	}

	for _, cmd := range cmds {
		if err := c.Write(ctx, cmd); err != nil {
			return fmt.Errorf("set psu ch%d (%s): %w", channel, cmd, err)
		}
	}
	return nil
}

// ReadPSUCurrent queries the measured output current [A] of a PSU channel.
func (c *SCPIClient) ReadPSUCurrent(ctx context.Context, channel int) (float64, error) {
	cmd := "MEAS:CURR:DC?"
	if channel > 0 {
		cmd = fmt.Sprintf("MEAS:CURR:DC? CH%d", channel)
	}
	raw, err := c.Query(ctx, cmd)
	if err != nil {
		return 0, fmt.Errorf("read psu current ch%d: %w", channel, err)
	}
	val, err := parseSCPIFloat(raw)
	if err != nil {
		return 0, fmt.Errorf("parse psu current ch%d (%q): %w", channel, raw, err)
	}
	return val, nil
}

func (c *SCPIClient) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.timeout)
}

func sanitizeSCPICommand(cmd string) (string, error) {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || len(trimmed) > maxSCPICommandLen {
		return "", ErrInvalidCommand
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7F {
			return "", fmt.Errorf("%w: control character 0x%02x", ErrInvalidCommand, r)
		}
	}
	return trimmed, nil
}

func parseSCPIFloat(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "VvAaHhZz \t")
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || !isFinite(val) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidResponse, raw)
	}
	return val, nil
}

func parseWaveformSamples(raw string) ([]float64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty waveform data", ErrInvalidResponse)
	}

	if strings.HasPrefix(trimmed, "#") && len(trimmed) >= 2 {
		nDigits := int(trimmed[1] - '0')
		if nDigits >= 1 && nDigits <= 9 && len(trimmed) >= 2+nDigits {
			byteLen, err := strconv.Atoi(trimmed[2 : 2+nDigits])
			if err != nil || byteLen < 0 || byteLen%4 != 0 {
				return nil, fmt.Errorf("%w: invalid ieee-488.2 binary header", ErrInvalidResponse)
			}
			payload := []byte(trimmed[2+nDigits:])
			if len(payload) < byteLen {
				return nil, fmt.Errorf("%w: truncated ieee-488.2 binary block", ErrInvalidResponse)
			}
			count := byteLen / 4
			samples := make([]float64, count)
			for i := range count {
				bits := binary.LittleEndian.Uint32(payload[i*4 : i*4+4])
				v := float64(math.Float32frombits(bits))
				if !isFinite(v) {
					return nil, fmt.Errorf("%w: non-finite binary sample", ErrInvalidResponse)
				}
				samples[i] = v
			}
			return samples, nil
		}
	}

	parts := strings.Split(trimmed, ",")
	samples := make([]float64, 0, len(parts))
	for _, part := range parts {
		v, err := parseSCPIFloat(part)
		if err != nil {
			return nil, err
		}
		samples = append(samples, v)
	}
	return samples, nil
}

// TCPTransport implements SCPITransport over a raw TCP SCPI socket (typically
// port 5025) with per-call deadlines and strict bounded response reads.
type TCPTransport struct {
	mu           sync.Mutex
	conn         net.Conn
	timeout      time.Duration
	maxReadBytes int64
	closed       bool
}

// TCPTransportOptions configures DialSCPITCP.
type TCPTransportOptions struct {
	Timeout      time.Duration
	MaxReadBytes int64
}

// DialSCPITCP connects to a raw SCPI TCP endpoint (host:port) using ctx.
func DialSCPITCP(ctx context.Context, addr string, opts TCPTransportOptions) (*TCPTransport, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, errors.New("bench: empty tcp address")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultSCPITimeout
	}
	maxBytes := opts.MaxReadBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSCPIResponseBytes
	}
	if maxBytes > MaxSCPIResponseCapBytes {
		maxBytes = MaxSCPIResponseCapBytes
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial scpi tcp %q: %w", addr, err)
	}
	return &TCPTransport{
		conn:         conn,
		timeout:      timeout,
		maxReadBytes: maxBytes,
	}, nil
}

// Write sends a newline-terminated SCPI command over TCP.
func (t *TCPTransport) Write(ctx context.Context, cmd string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.conn == nil {
		return ErrClosed
	}
	if err := t.applyDeadline(ctx); err != nil {
		return err
	}
	_, err := io.WriteString(t.conn, cmd+"\n")
	if err != nil {
		return fmt.Errorf("scpi tcp write: %w", err)
	}
	return nil
}

// Query sends a SCPI command and reads a single bounded newline-terminated reply.
func (t *TCPTransport) Query(ctx context.Context, cmd string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.conn == nil {
		return "", ErrClosed
	}
	if err := t.applyDeadline(ctx); err != nil {
		return "", err
	}
	if _, err := io.WriteString(t.conn, cmd+"\n"); err != nil {
		return "", fmt.Errorf("scpi tcp query write: %w", err)
	}
	limited := io.LimitReader(t.conn, t.maxReadBytes+1)
	reader := bufio.NewReader(limited)
	line, err := reader.ReadString('\n')
	if int64(len(line)) > t.maxReadBytes {
		return "", ErrResponseTooLarge
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("scpi tcp query read: %w", err)
	}
	if err != nil && len(line) == 0 {
		return "", fmt.Errorf("scpi tcp query read: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// Close closes the underlying TCP connection.
func (t *TCPTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	if t.conn == nil {
		return nil
	}
	return t.conn.Close()
}

func (t *TCPTransport) applyDeadline(ctx context.Context) error {
	deadline := time.Now().Add(t.timeout)
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}
	if err := t.conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("set tcp deadline: %w", err)
	}
	return nil
}

// MockPSUChannel holds simulated state for one programmable PSU output channel.
type MockPSUChannel struct {
	VoltageV      float64
	CurrentLimitA float64
	MeasuredCurrA float64
	Enabled       bool
}

// MockTransport is a thread-safe in-memory SCPI instrument simulator for
// deterministic unit testing and offline lab replay.
type MockTransport struct {
	mu           sync.Mutex
	idn          string
	selectedCh   int
	psuChannels  map[int]*MockPSUChannel
	dmmVoltages  map[int]float64
	waveforms    map[int]string
	sampleRateHz float64
	customQuery  map[string]string
	history      []string
	closed       bool
}

// NewMockTransport creates a preconfigured mock SCPI instrument with realistic
// IEEE-488.2 identity, PSU channels, DMM readings, and oscilloscope waveform.
func NewMockTransport() *MockTransport {
	return &MockTransport{
		idn:        "Nullpunkt,BenchSim-4000,NP0001,1.0.0",
		selectedCh: 1,
		psuChannels: map[int]*MockPSUChannel{
			1: {VoltageV: 28.0, CurrentLimitA: 15.0, MeasuredCurrA: 2.45, Enabled: true},
			2: {VoltageV: 5.0, CurrentLimitA: 5.0, MeasuredCurrA: 0.85, Enabled: true},
			3: {VoltageV: 3.3, CurrentLimitA: 2.0, MeasuredCurrA: 0.42, Enabled: true},
		},
		dmmVoltages: map[int]float64{
			0: 3.302,
			1: 28.01,
			2: 5.004,
			3: 3.298,
		},
		waveforms: map[int]string{
			1: "0.0,1.65,3.30,1.65,0.0,-1.65,-3.30,-1.65",
		},
		sampleRateHz: 10e6,
		customQuery:  map[string]string{},
		history:      []string{},
	}
}

// SetResponse registers an exact query response override on the mock transport.
func (m *MockTransport) SetResponse(query, response string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.customQuery[strings.TrimSpace(query)] = response
}

// SetChannelVoltage overrides the simulated voltage for a DMM/PSU channel.
func (m *MockTransport) SetChannelVoltage(channel int, voltageV float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dmmVoltages[channel] = voltageV
}

// SetChannelCurrent overrides the simulated measured current for a PSU channel.
func (m *MockTransport) SetChannelCurrent(channel int, currentA float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := m.ensurePSUChannelLocked(channel)
	ch.MeasuredCurrA = currentA
}

// SetWaveform sets the raw SCPI response returned for WAV:DATA? CH<channel>.
func (m *MockTransport) SetWaveform(channel int, raw string, sampleRateHz float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.waveforms[channel] = raw
	if sampleRateHz > 0 {
		m.sampleRateHz = sampleRateHz
	}
}

// PSUState returns a snapshot of the simulated PSU channel state.
func (m *MockTransport) PSUState(channel int) (MockPSUChannel, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.psuChannels[channel]
	if !ok {
		return MockPSUChannel{}, false
	}
	return *ch, true
}

// History returns a copy of all SCPI commands and queries received.
func (m *MockTransport) History() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.history))
	copy(out, m.history)
	return out
}

// Write records and applies a SCPI command to the mock instrument state.
func (m *MockTransport) Write(ctx context.Context, cmd string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.history = append(m.history, cmd)

	upper := strings.ToUpper(strings.TrimSpace(cmd))
	switch {
	case upper == "*RST":
		m.selectedCh = 1
		for _, ch := range m.psuChannels {
			ch.Enabled = false
		}
	case strings.HasPrefix(upper, "INST:NSEL "):
		n, err := strconv.Atoi(strings.TrimSpace(cmd[len("INST:NSEL "):]))
		if err != nil || n <= 0 {
			return ErrInvalidCommand
		}
		m.selectedCh = n
		m.ensurePSUChannelLocked(n)
	case strings.HasPrefix(upper, "SOUR:VOLT "):
		v, err := parseSCPIFloat(cmd[len("SOUR:VOLT "):])
		if err != nil {
			return err
		}
		ch := m.ensurePSUChannelLocked(m.selectedCh)
		ch.VoltageV = v
		if ch.Enabled {
			m.dmmVoltages[m.selectedCh] = v
		}
	case strings.HasPrefix(upper, "SOUR:CURR "):
		curr, err := parseSCPIFloat(cmd[len("SOUR:CURR "):])
		if err != nil {
			return err
		}
		ch := m.ensurePSUChannelLocked(m.selectedCh)
		ch.CurrentLimitA = curr
		if ch.MeasuredCurrA > curr {
			ch.MeasuredCurrA = curr
		}
	case upper == "OUTP ON" || upper == "OUTP 1":
		ch := m.ensurePSUChannelLocked(m.selectedCh)
		ch.Enabled = true
		m.dmmVoltages[m.selectedCh] = ch.VoltageV
	case upper == "OUTP OFF" || upper == "OUTP 0":
		ch := m.ensurePSUChannelLocked(m.selectedCh)
		ch.Enabled = false
		m.dmmVoltages[m.selectedCh] = 0.0
	}
	return nil
}

// Query evaluates a SCPI query against custom overrides and simulated state.
func (m *MockTransport) Query(ctx context.Context, cmd string) (string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", ErrClosed
	}
	m.history = append(m.history, cmd)

	trimmed := strings.TrimSpace(cmd)
	if resp, ok := m.customQuery[trimmed]; ok {
		return resp, nil
	}

	upper := strings.ToUpper(trimmed)
	switch {
	case upper == "*IDN?":
		return m.idn, nil
	case upper == "ACQ:SRAT?":
		return strconv.FormatFloat(m.sampleRateHz, 'f', 3, 64), nil
	case strings.HasPrefix(upper, "MEAS:VOLT:DC?"):
		ch := parseChannelArg(upper, m.selectedCh)
		if !strings.Contains(upper, "CH") {
			ch = 0
		}
		if v, ok := m.dmmVoltages[ch]; ok {
			return strconv.FormatFloat(v, 'f', 6, 64), nil
		}
		if psu, ok := m.psuChannels[ch]; ok && psu.Enabled {
			return strconv.FormatFloat(psu.VoltageV, 'f', 6, 64), nil
		}
		return "0.000000", nil
	case strings.HasPrefix(upper, "MEAS:CURR:DC?"):
		ch := parseChannelArg(upper, m.selectedCh)
		if psu, ok := m.psuChannels[ch]; ok {
			if !psu.Enabled {
				return "0.000000", nil
			}
			return strconv.FormatFloat(psu.MeasuredCurrA, 'f', 6, 64), nil
		}
		return "0.000000", nil
	case strings.HasPrefix(upper, "WAV:DATA?"):
		ch := parseChannelArg(upper, 1)
		if wf, ok := m.waveforms[ch]; ok {
			return wf, nil
		}
		return "", fmt.Errorf("%w: no waveform on ch%d", ErrInvalidResponse, ch)
	default:
		return "", fmt.Errorf("%w: unsupported mock query %q", ErrInvalidResponse, cmd)
	}
}

// Close marks the mock transport closed.
func (m *MockTransport) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *MockTransport) ensurePSUChannelLocked(ch int) *MockPSUChannel {
	psu, ok := m.psuChannels[ch]
	if !ok {
		psu = &MockPSUChannel{}
		m.psuChannels[ch] = psu
	}
	return psu
}

func parseChannelArg(upperCmd string, fallback int) int {
	idx := strings.Index(upperCmd, "CH")
	if idx < 0 {
		return fallback
	}
	numStr := strings.TrimSpace(upperCmd[idx+2:])
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
