package spice

import "testing"

var (
	benchSinkTr *TransientResult
	benchSinkAC *ACResult
)

func BenchmarkSPICERCStep(b *testing.B) {
	c := NewCircuit("RC Step 1000")
	c.AddVSource("V1", "in", "0", 5.0, 0)
	c.AddResistor("R1", "in", "out", 1_000.0)
	c.AddCapacitor("C1", "out", "0", 1e-6)

	cfg := TransientConfig{
		StepS:                1e-6,
		MaxStepS:             1e-6,
		StopS:                1000e-6,
		Method:               MethodTrapezoidal,
		UseInitialConditions: true,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := c.SimulateTransient(cfg)
		if err != nil {
			b.Fatalf("SimulateTransient: %v", err)
		}
		benchSinkTr = res
	}
}

func BenchmarkSPICESeriesRLCAC(b *testing.B) {
	c := NewCircuit("Series RLC AC 200")
	c.AddVSource("V1", "in", "0", 0, 1.0)
	c.AddInductor("L1", "in", "n1", 1e-3)
	c.AddCapacitor("C1", "n1", "vr", 1e-6)
	c.AddResistor("R1", "vr", "0", 10.0)

	cfg := ACSweepConfig{
		StartHz:      100,
		StopHz:       100_000,
		LinearPoints: 200,
		LogScale:     false,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := c.SweepAC(cfg)
		if err != nil {
			b.Fatalf("SweepAC: %v", err)
		}
		benchSinkAC = res
	}
}
