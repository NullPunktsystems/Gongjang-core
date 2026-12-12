package bench

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

func TestSCPIMockRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mock := NewMockTransport()
	client, err := NewSCPIClient(mock, 2*time.Second)
	if err != nil {
		t.Fatalf("NewSCPIClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	id, err := client.IDN(ctx)
	if err != nil {
		t.Fatalf("IDN: %v", err)
	}
	if id.Manufacturer != "Nullpunkt" || id.Model != "BenchSim-4000" {
		t.Fatalf("unexpected IDN: %+v", id)
	}

	if err := client.SetPSU(ctx, 2, 12.5, 3.0, true); err != nil {
		t.Fatalf("SetPSU: %v", err)
	}
	mock.SetChannelCurrent(2, 1.42)

	v, err := client.MeasureVoltage(ctx, 2)
	if err != nil {
		t.Fatalf("MeasureVoltage: %v", err)
	}
	if math.Abs(v-12.5) > 1e-4 {
		t.Fatalf("MeasureVoltage ch2 = %.4f, want 12.5", v)
	}

	curr, err := client.ReadPSUCurrent(ctx, 2)
	if err != nil {
		t.Fatalf("ReadPSUCurrent: %v", err)
	}
	if math.Abs(curr-1.42) > 1e-4 {
		t.Fatalf("ReadPSUCurrent ch2 = %.4f, want 1.42", curr)
	}

	wf, err := client.CaptureWaveform(ctx, 1)
	if err != nil {
		t.Fatalf("CaptureWaveform ASCII: %v", err)
	}
	if len(wf.SamplesV) != 8 || math.Abs(wf.VPP-6.6) > 1e-3 {
		t.Fatalf("unexpected ASCII waveform: len=%d vpp=%.3f", len(wf.SamplesV), wf.VPP)
	}

	var binBuf bytes.Buffer
	binBuf.WriteString("#216")
	for _, s := range []float32{0.0, 2.5, 5.0, 2.5} {
		_ = binary.Write(&binBuf, binary.LittleEndian, s)
	}
	mock.SetWaveform(2, binBuf.String(), 2e6)
	wfBin, err := client.CaptureWaveform(ctx, 2)
	if err != nil {
		t.Fatalf("CaptureWaveform binary: %v", err)
	}
	if len(wfBin.SamplesV) != 4 || math.Abs(wfBin.VMax-5.0) > 1e-4 {
		t.Fatalf("unexpected binary waveform: %+v", wfBin)
	}

	if err := client.Write(ctx, "OUTP ON\n*RST"); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("expected ErrInvalidCommand for embedded newline, got %v", err)
	}
}

func TestSCPITCPTransportBoundedRead(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 256)
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte(strings.Repeat("A", 128) + "\n"))
	}()

	tr, err := DialSCPITCP(context.Background(), ln.Addr().String(), TCPTransportOptions{
		Timeout:      2 * time.Second,
		MaxReadBytes: 64,
	})
	if err != nil {
		t.Fatalf("DialSCPITCP: %v", err)
	}
	defer func() { _ = tr.Close() }()

	_, err = tr.Query(context.Background(), "*IDN?")
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}

func buildSyntheticSigrokZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestParseSigrokArchiveAndZipSlip(t *testing.T) {
	t.Parallel()

	const totalSamples = 64
	raw := make([]byte, totalSamples)
	for i := range totalSamples {
		var b byte = 0x02
		if i%8 < 2 {
			b |= 0x01
		}
		raw[i] = b
	}

	meta := strings.Join([]string{
		"[global]",
		"sigrok version=0.5.2",
		"[device 1]",
		"capturefile=logic-1",
		"total probes=2",
		"samplerate=1 MHz",
		"unitsize=1",
		"probe1=PWM_OUT",
		"probe2=ENABLE",
	}, "\n")

	srBytes := buildSyntheticSigrokZip(t, map[string][]byte{
		"version":   []byte("2\n"),
		"metadata":  []byte(meta),
		"logic-1-1": raw[:32],
		"logic-1-2": raw[32:],
	})

	capRes, err := ParseSigrokBytes(srBytes)
	if err != nil {
		t.Fatalf("ParseSigrokBytes: %v", err)
	}
	if capRes.TotalSamples != totalSamples || len(capRes.Channels) != 2 {
		t.Fatalf("unexpected capture shape: samples=%d channels=%d", capRes.TotalSamples, len(capRes.Channels))
	}

	ch0 := capRes.Channels[0]
	if ch0.Name != "PWM_OUT" || !ch0.IsPWM || ch0.DominantState != "PWM" {
		t.Fatalf("unexpected ch0 PWM state: %+v", ch0)
	}
	if math.Abs(ch0.DutyCyclePct-25.0) > 0.1 {
		t.Fatalf("ch0 DutyCyclePct = %.2f, want 25.0", ch0.DutyCyclePct)
	}
	if math.Abs(ch0.FrequencyHz-125000.0) > 100.0 {
		t.Fatalf("ch0 FrequencyHz = %.1f, want 125000", ch0.FrequencyHz)
	}

	ch1 := capRes.Channels[1]
	if ch1.Name != "ENABLE" || ch1.DominantState != "HIGH" || ch1.Transitions != 0 {
		t.Fatalf("unexpected ch1 state: %+v", ch1)
	}

	zipSlipCases := []struct {
		name  string
		entry string
	}{
		{name: "parent traversal", entry: "../etc/passwd"},
		{name: "nested traversal", entry: "sub/../../evil"},
		{name: "absolute path", entry: "/tmp/evil"},
		{name: "windows backslash", entry: `..\..\evil`},
	}
	for _, tc := range zipSlipCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			badZip := buildSyntheticSigrokZip(t, map[string][]byte{
				"metadata": []byte(meta),
				"logic-1":  raw,
				tc.entry:   []byte("pwned"),
			})
			_, parseErr := ParseSigrokBytes(badZip)
			if !errors.Is(parseErr, ErrSigrokZipSlip) {
				t.Fatalf("entry %q: got err %v, want ErrSigrokZipSlip", tc.entry, parseErr)
			}
		})
	}
}

func TestComputeOverlayThermalAndVoltageAlerts(t *testing.T) {
	t.Parallel()

	gridSpec := &thermal.GridSpec{
		ID:            "CTRL-01",
		LengthMM:      90,
		WidthMM:       65,
		ThicknessMM:   1.6,
		AmbientC:      25.0,
		Layers:        4,
		OuterCopperOz: 1.0,
		InnerCopperOz: 0.5,
		HeatSources: []thermal.HeatSource{
			{ID: "U1", PartNumber: "STM32H7", XMM: 0, YMM: 2, WidthMM: 14, HeightMM: 14, PowerW: 1.8, MaxJunctionC: 125},
			{ID: "U2", PartNumber: "LM5164", XMM: -22, YMM: -10, WidthMM: 6, HeightMM: 6, PowerW: 2.0, MaxJunctionC: 125},
		},
	}
	tOpts := thermal.DefaultSolveOptions()
	tOpts.GridStepMM = 4.0
	predField, err := thermal.Solve(gridSpec, tOpts)
	if err != nil {
		t.Fatalf("thermal.Solve: %v", err)
	}

	const w, h = 22, 16
	grid := make([]float64, w*h)
	for i := range grid {
		grid[i] = 35.0
	}
	for y := 6; y <= 10; y++ {
		for x := 9; x <= 13; x++ {
			grid[y*w+x] = 98.0
		}
	}

	frame := &ThermalCameraFrame{
		Width:         w,
		Height:        h,
		OriginXMM:     -45.0,
		OriginYMM:     -32.5,
		BoardWidthMM:  90.0,
		BoardHeightMM: 65.0,
		GridC:         grid,
		Emissivity:    0.90,
		AmbientC:      25.0,
	}

	spec := &OverlaySpec{
		BoardID:  "CTRL-01",
		AmbientC: 25.0,
		PowerRails: []OverlayRail{
			{Name: "3V3_MCU", NominalVoltV: 3.3, BrownoutVoltV: 3.0},
			{Name: "5V_BEC", NominalVoltV: 5.0, BrownoutVoltV: 4.6},
		},
		Parts: []OverlayPart{
			{
				RefDes: "U1", MPN: "STM32H7", RailName: "3V3_MCU", XMM: 0, YMM: 2, MaxJunctionC: 125,
				Pads: []OverlayPad{{Number: "1", Net: "3V3_MCU", LocalXMM: -5, LocalYMM: 5}},
			},
			{
				RefDes: "U2", MPN: "LM5164", RailName: "5V_BEC", XMM: -22, YMM: -10, MaxJunctionC: 125,
				Pads: []OverlayPad{{Number: "10", Net: "5V_BEC", LocalXMM: 2, LocalYMM: 0}},
			},
		},
	}

	overlay, err := ComputeOverlay(
		spec,
		predField,
		BenchMeasurementSet{
			Voltages: []PinVoltageReading{
				{RefDes: "U1", PadNumber: "1", Net: "3V3_MCU", MeasuredV: 2.75},
				{RefDes: "U2", PadNumber: "10", Net: "5V_BEC", MeasuredV: 5.01},
			},
			GPIOs: []GPIOReading{
				{RefDes: "U1", PadNumber: "1", Net: "SPI_CLK", State: GPIOPWM, FrequencyHz: 8e6, DutyCyclePct: 50},
			},
			ThermalFrame: frame,
		},
		DefaultOverlayOptions(),
	)
	if err != nil {
		t.Fatalf("ComputeOverlay: %v", err)
	}

	hasThermalAlert := false
	hasVoltageAlert := false
	for _, a := range overlay.Alerts {
		if a.Category == "THERMAL" && a.RefDes == "U1" && a.Severity == AlertCritical {
			hasThermalAlert = true
		}
		if a.Category == "VOLTAGE" && a.Net == "3V3_MCU" && a.Severity == AlertCritical {
			hasVoltageAlert = true
		}
	}
	if !hasThermalAlert || !hasVoltageAlert {
		t.Fatalf("expected CRITICAL thermal & voltage alerts, got %+v", overlay.Alerts)
	}
	if overlay.MaxThermalDeltaC < 15.0 {
		t.Fatalf("expected MaxThermalDeltaC >= 15.0, got %.2f", overlay.MaxThermalDeltaC)
	}
}

func TestExportInteractiveBOMHTML_OfflineAndXSSSafe(t *testing.T) {
	t.Parallel()

	xssPayload := `<script>alert("xss")</script>`
	board := &IBOMBoard{
		ID:       "CTRL-01",
		Name:     "FC-H7 " + xssPayload,
		Revision: "Rev B",
		LengthMM: 90,
		WidthMM:  65,
		MountingHoles: []IBOMMountingHole{
			{LocalXMM: -40, LocalYMM: -28, DrillDiaMM: 3.2},
		},
		Parts: []IBOMPart{
			{RefDes: "R1", MPN: "RC0603-10K", Value: "10k", Footprint: "0603", Side: "F.Cu", XMM: 10, YMM: 5, WidthMM: 1.6, HeightMM: 0.8, HeightZMM: 0.5},
			{RefDes: "U1", MPN: `STM32H7<img src=x onerror=alert(1)>`, Value: `<b>MCU</b>`, Footprint: "LQFP-100", Side: "F.Cu", XMM: 0, YMM: 0, WidthMM: 14, HeightMM: 14, HeightZMM: 1.6},
			{RefDes: "J1", MPN: "D38999", Value: "CONN", Footprint: "D38999_THT", Side: "F.Cu", XMM: -35, YMM: 0, WidthMM: 16, HeightMM: 16, HeightZMM: 18, Pads: []IBOMPad{{Number: "1", DrillMM: 1.0}}},
		},
	}

	checklist, err := BuildAssemblyChecklist(board)
	if err != nil {
		t.Fatalf("BuildAssemblyChecklist: %v", err)
	}
	if checklist.TotalComponents != len(board.Parts) || checklist.TotalGroups == 0 {
		t.Fatalf("unexpected checklist totals: %+v", checklist)
	}
	for i := 1; i < len(checklist.Groups); i++ {
		if checklist.Groups[i].Stage < checklist.Groups[i-1].Stage {
			t.Fatalf("checklist stage ordering violated at %d", i)
		}
	}

	htmlDoc, err := ExportInteractiveBOMHTML(board)
	if err != nil {
		t.Fatalf("ExportInteractiveBOMHTML: %v", err)
	}
	if !strings.Contains(htmlDoc, "#141619") || !strings.Contains(htmlDoc, "#E86F3A") {
		t.Fatal("expected #141619 and #E86F3A theme tokens in HTML")
	}

	withoutXMLNS := strings.ReplaceAll(htmlDoc, `xmlns="http://www.w3.org/2000/svg"`, "")
	for _, forbidden := range []string{"http://", "https://", "//cdn", "<link "} {
		if strings.Contains(strings.ToLower(withoutXMLNS), forbidden) {
			t.Fatalf("offline iBOM HTML must not contain external reference %q", forbidden)
		}
	}
	for _, rawBad := range []string{xssPayload, `<img src=x onerror=alert(1)>`, `<b>MCU</b>`} {
		if strings.Contains(htmlDoc, rawBad) {
			t.Fatalf("XSS payload leaked unescaped into HTML: %s", rawBad)
		}
	}
	if !strings.Contains(htmlDoc, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;") {
		t.Fatalf("expected html-escaped board name in HTML output")
	}
	_ = fmt.Sprintf("verified %d bytes of offline iBOM HTML", len(htmlDoc))
}
