package vehiclesim_test

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vehiclesim"
)

func BenchmarkVehiclePlant_Step(b *testing.B) {
	plant := vehiclesim.DefaultJetSystemsPlant()
	env := vehiclesim.StandardAmbientEnv()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := plant.Step(0.05, env, nil); err != nil {
			b.Fatal(err)
		}
	}
}
