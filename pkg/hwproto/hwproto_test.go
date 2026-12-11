package hwproto

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWireProtocolsBitExactRoundTrip(t *testing.T) {
	t.Parallel()

	// 1. ARINC 429 BNR (Label 133 octal = TRA, Label 206 octal = CAS, negative AoA Label 241).
	for _, tc := range []struct {
		label uint8
		sdi   uint8
		val   float64
		rng   float64
	}{
		{0133, 1, 92.5, 180.0},
		{0206, 0, 420.0, 1024.0},
		{0241, 2, -12.75, 180.0},
	} {
		w := EncodeARINC429BNR(tc.label, tc.sdi, tc.val, tc.rng, ARINC429SSMNormal)
		gotLbl, gotSDI, gotVal, gotSSM, parityOK := DecodeARINC429BNR(w, tc.rng)
		if !parityOK {
			t.Fatalf("ARINC 429 octal %03o failed odd parity: 0x%08X", tc.label, w)
		}
		if gotLbl != tc.label || gotSDI != tc.sdi || gotSSM != ARINC429SSMNormal {
			t.Fatalf("ARINC 429 header mismatch: got lbl=%03o sdi=%d ssm=%d", gotLbl, gotSDI, gotSSM)
		}
		if math.Abs(gotVal-tc.val) > tc.rng/100000.0 {
			t.Fatalf("ARINC 429 value mismatch: got %.6f want %.6f", gotVal, tc.val)
		}
	}

	// 2. MIL-STD-1553B Command Word (RT=12, Tx=false, SA=4, WordCount=32 -> encodes as 0).
	cw := EncodeMIL1553Command(12, false, 4, 32)
	rt, tx, sa, wc := DecodeMIL1553Command(cw)
	if rt != 12 || tx != false || sa != 4 || wc != 32 {
		t.Fatalf("MIL-STD-1553B mismatch: rt=%d tx=%v sa=%d wc=%d", rt, tx, sa, wc)
	}

	// 3. DShot600 (standard & bidirectional CRC verification).
	for _, bidir := range []bool{false, true} {
		f := EncodeDShot(0.65, true, bidir)
		thr, raw, telem, ok := DecodeDShot(f, bidir)
		if !ok || !telem || raw < 1300 || math.Abs(thr-0.65) > 0.002 {
			t.Fatalf("DShot bidir=%v mismatch: thr=%.4f raw=%d telem=%v ok=%v", bidir, thr, raw, telem, ok)
		}
		// Flip 1 bit -> CRC MUST fail!
		if _, _, _, badOK := DecodeDShot(f^0x0010, bidir); badOK {
			t.Fatalf("DShot bidir=%v accepted corrupted frame!", bidir)
		}
	}

	// 4. SAE J1939 PGN 61444 EEC1 (Rotax 915 iS 5500 RPM, 88% torque).
	pl := EncodeJ1939EEC1(5500.0, 88.0)
	rpm, trq := DecodeJ1939EEC1(pl)
	if math.Abs(rpm-5500.0) > 0.2 || math.Abs(trq-88.0) > 0.1 {
		t.Fatalf("J1939 EEC1 mismatch: rpm=%.2f trq=%.1f", rpm, trq)
	}

	// 5. DroneCAN ID + ESC RawCommand + IEEE-754 half float.
	if cid := EncodeDroneCANID(4, 1030, 12); cid != ((4<<24)|(1030<<8)|12) {
		t.Fatalf("DroneCAN ID mismatch: 0x%08X", cid)
	}
	if raw := EncodeDroneCANESCRaw(1.0); raw != 8191 {
		t.Fatalf("DroneCAN ESC full throttle = %d, want 8191", raw)
	}
	if h := Float32ToIEEE754Half(1.0); h != 0x3C00 {
		t.Fatalf("IEEE754 half(1.0) = 0x%04X, want 0x3C00", h)
	}

	// 6. 4-20 mA NAMUR NE43 fault detection + 28V solenoid peak-and-hold.
	if ma := EncodeCurrentLoop420mA(0.5); math.Abs(ma-12.0) > 1e-9 {
		t.Fatalf("4-20mA(0.5) = %.3f, want 12.0", ma)
	}
	if _, fault := DecodeCurrentLoop420mA(2.1); fault == "" {
		t.Fatalf("expected open-circuit fault under 3.6 mA")
	}
	if d := SolenoidPeakHoldDuty(true, 10.0); d != 1.0 {
		t.Fatalf("expected 100%% pull-in at 10ms, got %.2f", d)
	}
	if d := SolenoidPeakHoldDuty(true, 80.0); d != 0.35 {
		t.Fatalf("expected 35%% hold at 80ms, got %.2f", d)
	}
}

// TestGenerateHardwareFirmwareC99_CompileAndBitExactParity compiles the generated
// C99 hardware driver bundle with strict gcc -std=c99 -Wall -Wextra -Werror and
// asserts bit-exact agreement with Go's wire-protocol encoders + watchdog failsafe.
func TestGenerateHardwareFirmwareC99_CompileAndBitExactParity(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not in PATH; skipping live C99 firmware compilation test")
	}

	devices := []HardwareControlAPI{
		{PartID: "f119_pw_100", DisplayName: "PW F119 FADEC", PrimaryProtocol: ProtocolMIL1553B, FailSafeMode: "idle_cutoff"},
		{PartID: "cfm56_7b", DisplayName: "CFM56 FADEC", PrimaryProtocol: ProtocolARINC429, FailSafeMode: "idle_cutoff"},
		{PartID: "rotax_915_is", DisplayName: "Rotax 915 iS ECU", PrimaryProtocol: ProtocolJ1939, FailSafeMode: "idle_cutoff"},
		{PartID: "np_motor_outrunner_80kv", DisplayName: "80KV Brushless Motor", PrimaryProtocol: ProtocolDroneCAN, FailSafeMode: "disarm_zero"},
		{PartID: "np_esc_4in1_80a_can", DisplayName: "80A DShot ESC", PrimaryProtocol: ProtocolDShot600, FailSafeMode: "disarm_zero"},
		{PartID: "np_servo_hv_ti_45kg", DisplayName: "Ti HV Servo", PrimaryProtocol: ProtocolPWMServo, FailSafeMode: "neutral_zero"},
		{PartID: "valve_solenoid_shutoff_28v", DisplayName: "28V Firewall Solenoid", PrimaryProtocol: ProtocolPWMPower, FailSafeMode: "fail_closed"},
		{PartID: "pump_hyd_axial_piston_5000psi", DisplayName: "5000 PSI Hyd Pump", PrimaryProtocol: ProtocolCurrentLoop420, FailSafeMode: "min_displacement"},
		{PartID: "retractable_nose_gear_bay", DisplayName: "Nose Gear", PrimaryProtocol: ProtocolDiscrete28V, FailSafeMode: "hold_down"},
	}

	bundle := GenerateHardwareFirmwareC99("Nara-X1", "", devices, 400)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "np_hw_hal.h"), []byte(bundle.DriverHeader), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vehicle_fw.h"), []byte(bundle.FirmwareC), 0o600); err != nil {
		t.Fatal(err)
	}

	harness := `
#include <stdio.h>
#include <stdlib.h>
#include "vehicle_fw.h"

typedef struct {
    uint32_t last_arinc;
    uint16_t last_1553_cw;
    uint16_t last_dshot;
    uint16_t last_pwm_us;
    double   last_duty;
    double   last_ma;
    int      can_frames;
    bool     last_gpio;
} cap_t;

static void on_can(uint32_t id, const uint8_t *d, uint8_t len, void *ctx) {
    (void)id; (void)d; (void)len;
    ((cap_t *)ctx)->can_frames++;
}
static void on_arinc(uint8_t ch, uint32_t w, void *ctx) { (void)ch; ((cap_t *)ctx)->last_arinc = w; }
static void on_1553(uint16_t cw, const uint16_t *w, uint8_t n, void *ctx) { (void)w; (void)n; ((cap_t *)ctx)->last_1553_cw = cw; }
static void on_dshot(uint8_t ch, uint16_t f, void *ctx) { (void)ch; ((cap_t *)ctx)->last_dshot = f; }
static void on_pwm(uint8_t ch, uint16_t us, void *ctx) { (void)ch; ((cap_t *)ctx)->last_pwm_us = us; }
static void on_duty(uint8_t ch, double d, void *ctx) { (void)ch; ((cap_t *)ctx)->last_duty = d; }
static void on_ma(uint8_t ch, double ma, void *ctx) { (void)ch; ((cap_t *)ctx)->last_ma = ma; }
static void on_gpio(uint8_t ch, bool hi, void *ctx) { (void)ch; ((cap_t *)ctx)->last_gpio = hi; }

int main(void) {
    cap_t cap = {0};
    np_hal_vtable_t hal = { on_can, on_arinc, on_1553, on_dshot, on_pwm, on_duty, on_ma, on_gpio, &cap };
    np_vehicle_cmd_t cmd = {0};
    cmd.throttle_cmd = 0.75;
    cmd.elevator_cmd = 0.25;
    cmd.aileron_cmd = -0.5;
    cmd.fuel_pump_cmd = 0.8;
    cmd.hyd_pump_cmd = 0.5;
    cmd.fuel_shutoff_open = true;
    cmd.gear_down_cmd = true;
    cmd.solenoid_on_ms = 80.0;
    cmd.watchdog_fault = false;

    np_rl_dispatch_hardware(&cmd, &hal);
    printf("NORM arinc=0x%08X 1553=0x%04X dshot=0x%04X pwm=%u duty=%.2f ma=%.2f can=%d gpio=%d\n",
        cap.last_arinc, cap.last_1553_cw, cap.last_dshot, cap.last_pwm_us, cap.last_duty, cap.last_ma, cap.can_frames, cap.last_gpio ? 1 : 0);

    /* Now trip hardware watchdog -> every device must snap to safe failsafe! */
    cmd.watchdog_fault = true;
    np_rl_dispatch_hardware(&cmd, &hal);
    printf("SAFE dshot=0x%04X pwm=%u duty=%.2f ma=%.2f gpio=%d\n",
        cap.last_dshot, cap.last_pwm_us, cap.last_duty, cap.last_ma, cap.last_gpio ? 1 : 0);
    return 0;
}
`
	mainC := filepath.Join(dir, "main.c")
	binPath := filepath.Join(dir, "hil_check")
	if err := os.WriteFile(mainC, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}

	compile := exec.Command(gcc, "-std=c99", "-O2", "-Wall", "-Wextra", "-Werror", "-I", dir, mainC, "-lm", "-o", binPath)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("gcc compile failed: %v\n%s", err, string(out))
	}
	runOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("hil_check run failed: %v\n%s", err, string(runOut))
	}
	got := string(runOut)

	// Assert bit-exact match between Go wire codecs and compiled C99 firmware!
	wantARINC := EncodeARINC429BNR(0133, 0, 0.75*130.0, 180.0, ARINC429SSMNormal)
	want1553 := EncodeMIL1553Command(1, false, 2, 2)
	wantDShot := EncodeDShot(0.75, true, false)
	wantDShotSafe := EncodeDShot(0.0, true, false)

	wantNorm := "NORM " +
		"arinc=0x" + strings.ToUpper(hexU32(wantARINC)) +
		" 1553=0x" + strings.ToUpper(hexU16(want1553)) +
		" dshot=0x" + strings.ToUpper(hexU16(wantDShot)) +
		" pwm=1250 duty=0.35 ma=12.00 can=2 gpio=1"
	wantSafe := "SAFE dshot=0x" + strings.ToUpper(hexU16(wantDShotSafe)) + " pwm=1500 duty=0.00 ma=4.00 gpio=0"

	if !strings.Contains(got, wantNorm) {
		t.Fatalf("C99 NORMAL frame mismatch!\ngot:  %s\nwant: %s", got, wantNorm)
	}
	if !strings.Contains(got, wantSafe) {
		t.Fatalf("C99 WATCHDOG FAILSAFE mismatch!\ngot:  %s\nwant: %s", got, wantSafe)
	}
}

func hexU32(v uint32) string {
	const d = "0123456789ABCDEF"
	var b [8]byte
	for i := 7; i >= 0; i-- {
		b[i] = d[v&0xF]
		v >>= 4
	}
	return string(b[:])
}

func hexU16(v uint16) string {
	const d = "0123456789ABCDEF"
	var b [4]byte
	for i := 3; i >= 0; i-- {
		b[i] = d[v&0xF]
		v >>= 4
	}
	return string(b[:])
}
