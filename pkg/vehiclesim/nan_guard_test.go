package vehiclesim

import (
	"math"
	"testing"
)

func TestVehiclePlantSanitizesNonFiniteEnvAndHIL(t *testing.T) {
	plant := DefaultJetSystemsPlant()
	badEnv := AmbientEnv{
		TempC:            math.NaN(),
		PressureBar:      math.Inf(1),
		AirDensityKgM3:   math.NaN(),
		WaterDensityKgM3: math.Inf(-1),
		AltitudeM:        math.NaN(),
		TrueSpeedMS:      math.Inf(1),
	}
	badHIL := &ExternalHILOverride{
		Active:              true,
		Source:              "fuzz-hil",
		ThrottleOverride:    math.NaN(),
		PitchOverride:       math.Inf(1),
		RollOverride:        math.NaN(),
		YawOverride:         math.Inf(-1),
		FlapOverride:        math.NaN(),
		BusVoltageOverrideV: math.NaN(),
	}

	snap, err := plant.Step(0.05, badEnv, badHIL)
	if err != nil {
		t.Fatalf("Step with non-finite env/HIL failed: %v", err)
	}
	if math.IsNaN(snap.TotalThrustN) || math.IsInf(snap.TotalThrustN, 0) {
		t.Fatalf("non-finite TotalThrustN: %v", snap.TotalThrustN)
	}
	if math.IsNaN(snap.FluidMassKg) || math.IsInf(snap.FluidMassKg, 0) {
		t.Fatalf("non-finite FluidMassKg: %v", snap.FluidMassKg)
	}
	for _, eng := range plant.Engines {
		if math.IsNaN(eng.CurrentRPM) || math.IsInf(eng.CurrentRPM, 0) || math.IsNaN(eng.EGT_C) || math.IsInf(eng.EGT_C, 0) {
			t.Fatalf("non-finite engine state on %s: rpm=%v egt=%v", eng.ID, eng.CurrentRPM, eng.EGT_C)
		}
	}
	if clamp(math.NaN(), 0, 1) != 0 {
		t.Fatalf("clamp(NaN, 0, 1) = %v, want 0", clamp(math.NaN(), 0, 1))
	}
}
