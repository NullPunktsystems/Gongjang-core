package hardware_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hardware"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

func TestControlAPIsCoverAllCatalogParts(t *testing.T) {
	t.Parallel()

	all := hardware.Catalog()
	if len(all) < 100 {
		t.Fatalf("expected >= 100 commercial catalog parts, got %d", len(all))
	}

	protoCounts := map[hwproto.Protocol]int{}
	for _, entry := range all {
		api, ok := hardware.ControlAPIForCatalogID(entry.ID)
		if !ok {
			t.Fatalf("ControlAPIForCatalogID(%q) returned false", entry.ID)
		}
		if api.PrimaryProtocol == "" {
			t.Errorf("part %q missing PrimaryProtocol", entry.ID)
		}
		if api.ControllerRef == "" {
			t.Errorf("part %q missing ControllerRef", entry.ID)
		}
		if api.FailSafeMode == "" {
			t.Errorf("part %q missing FailSafeMode", entry.ID)
		}
		if api.PrimaryProtocol != hwproto.ProtocolPassive && len(api.Channels) == 0 {
			t.Errorf("active part %q (%s) must declare at least 1 real control/telemetry channel", entry.ID, api.PrimaryProtocol)
		}
		for _, ch := range api.Channels {
			if ch.Name == "" || ch.Address == "" || ch.RateHz <= 0 {
				t.Errorf("part %q has incomplete channel %+v", entry.ID, ch)
			}
		}
		protoCounts[api.PrimaryProtocol]++
	}

	wantEngineProto := map[string]hwproto.Protocol{
		"f119_pw_100":                   hwproto.ProtocolMIL1553B,
		"cfm56_7b":                      hwproto.ProtocolARINC429,
		"pt6a_67":                       hwproto.ProtocolARINC429,
		"rotax_915_is":                  hwproto.ProtocolJ1939,
		"emrax_348_hv":                  hwproto.ProtocolCANopen402,
		"np_motor_outrunner_80kv":       hwproto.ProtocolDroneCAN,
		"np_esc_4in1_80a_can":           hwproto.ProtocolDShot600,
		"pump_hyd_axial_piston_5000psi": hwproto.ProtocolCurrentLoop420,
		"valve_solenoid_shutoff_28v":    hwproto.ProtocolPWMPower,
		"sensor_imu_civil_6dof":         hwproto.ProtocolSPI,
		"sensor_lidar_3d_solidstate":    hwproto.ProtocolEthernetUDP,
		"payload_pod_standard":          hwproto.ProtocolARINC429,
	}
	for id, want := range wantEngineProto {
		api, ok := hardware.ControlAPIForCatalogID(id)
		if !ok {
			t.Fatalf("missing part %q", id)
		}
		if api.PrimaryProtocol != want {
			t.Errorf("part %q protocol = %q, want %q", id, api.PrimaryProtocol, want)
		}
	}
	t.Logf("Verified real-world control APIs across all %d parts (%d distinct protocols)", len(all), len(protoCounts))
}

func TestExportLayoutFirmwareC99_CompilesStrictly(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not in PATH")
	}

	env := testFighterEnvelope()
	layout := hardware.DefaultLayoutForEnvelope(env)
	bundle, err := hardware.ExportLayoutFirmwareC99("F-16C", layout, nil, 400)
	if err != nil {
		t.Fatalf("ExportLayoutFirmwareC99: %v", err)
	}
	if bundle.DeviceCount == 0 || bundle.ChannelCount == 0 {
		t.Fatalf("expected non-empty device/channel counts, got %+v", bundle)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "np_hw_hal.h"), []byte(bundle.DriverHeader), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fw.c"), []byte(bundle.FirmwareC+"\nint main(void){ np_ctrl_state_t s={0}; np_ctrl_sensors_t in={0}; in.dt_s=0.0025; in.throttle_cmd=0.8; np_hal_vtable_t h={0}; np_vehicle_tick(&s,&in,&h,100.0,false); return 0; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(gcc, "-std=c99", "-O2", "-Wall", "-Wextra", "-Werror", "-I", dir, filepath.Join(dir, "fw.c"), "-lm", "-o", filepath.Join(dir, "fw"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated C99 firmware failed strict compile: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(filepath.Join(dir, "fw")).CombinedOutput(); err != nil {
		t.Fatalf("fw execution failed: %v\n%s", err, string(out))
	}
}
