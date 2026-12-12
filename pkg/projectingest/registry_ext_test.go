package projectingest

import (
	"errors"
	"testing"
)

func TestRulesetRegistryAndIngestFiles(t *testing.T) {
	t.Parallel()

	customJSON := []byte(`{
		"languages": [{"name": "Ada", "extensions": [".adb", ".ads"]}],
		"mcu_families": [{"family": "AURIX-TC397", "keywords": ["tc397", "aurix_can"]}],
		"peripherals": [{"name": "ARINC429", "kind": "avionics", "markers": ["arinc429_tx"]}],
		"sensors": [{"part_number": "ADIS16470", "kind": "imu", "bus": "spi", "keywords": ["adis16470"]}],
		"power_rails": [{"name": "VBUS_28V", "voltage_v": 28.0, "max_current_a": 20.0, "markers": ["vbus_28v"]}]
	}`)

	rr := NewRulesetRegistry()
	if err := rr.RegisterJSON("avionics", customJSON); err != nil {
		t.Fatalf("RegisterJSON: %v", err)
	}
	if names := rr.Names(); len(names) != 1 || names[0] != "avionics" {
		t.Fatalf("unexpected ruleset names: %v", names)
	}

	reg, err := rr.Compiled()
	if err != nil {
		t.Fatalf("Compiled: %v", err)
	}

	rep, err := IngestFiles("flight-bus", map[string][]byte{
		"src/flight.adb": []byte("-- TC397 ARINC429_TX ADIS16470 VBUS_28V"),
	}, Options{Registry: reg})
	if err != nil {
		t.Fatalf("IngestFiles: %v", err)
	}
	if rep.MCUFamily != "AURIX-TC397" {
		t.Fatalf("expected MCUFamily AURIX-TC397, got %q", rep.MCUFamily)
	}
	if len(rep.Languages) != 1 || rep.Languages[0] != "Ada" {
		t.Fatalf("expected Ada language, got %v", rep.Languages)
	}
	if len(rep.Peripherals) != 1 || rep.Peripherals[0].Name != "ARINC429" {
		t.Fatalf("expected ARINC429 peripheral, got %+v", rep.Peripherals)
	}
	if len(rep.Sensors) != 1 || rep.Sensors[0].PartNumber != "ADIS16470" {
		t.Fatalf("expected ADIS16470 sensor, got %+v", rep.Sensors)
	}
	foundRail := false
	for _, r := range rep.PowerRails {
		if r.Name == "VBUS_28V" {
			foundRail = true
			break
		}
	}
	if !foundRail {
		t.Fatalf("expected VBUS_28V rail in %+v", rep.PowerRails)
	}

	// Reject path traversal in IngestFiles
	if _, err := IngestFiles("bad", map[string][]byte{"../escape.c": []byte("int x;")}, Options{Registry: reg}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for traversal, got %v", err)
	}

	// Reject invalid JSON ruleset
	if err := ValidateRulesetJSON([]byte(`{"pin_patterns":[{"name":"bad","regex":"[unclosed","pin_group":1}]}`)); err == nil {
		t.Fatalf("expected invalid regex ruleset to fail validation")
	}

	rr.Unregister("avionics")
	if len(rr.Names()) != 0 {
		t.Fatalf("expected empty names after Unregister")
	}
}
