package powernet_test

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
)

func BenchmarkPowerNetwork_Step(b *testing.B) {
	net := powernet.NewPowerNetwork()
	_ = net.AddBus(&powernet.Bus{ID: "MAIN", Kind: powernet.Main28V})
	_ = net.AddGenerator(&powernet.Generator{
		ID: "GEN1", BusID: "MAIN", Kind: powernet.GenShorePower,
		RatedV: 28.0, MaxCurrentA: 200.0, Online: true, DroopOhm: 1e-4,
	})
	_ = net.AddCable(&powernet.Cable{
		ID: "CAB1", CrossSectionMM2: 4.0,
		Waypoints: [][3]float64{{0, 0, 0}, {5, 0, 0}, {5, 3, 0}},
		Conductor: powernet.Copper, Insulation: powernet.ETFE,
		TempC: 20.0, AmbientTempC: 20.0,
	})
	_ = net.AddLoad(&powernet.Load{
		ID: "LOAD1", BusID: "MAIN", CableID: "CAB1",
		DemandAmps: 40.0, MinOperatingV: 20.0,
	})
	b.ReportAllocs()
	for b.Loop() {
		if _, err := net.Step(0.05); err != nil {
			b.Fatal(err)
		}
	}
}
