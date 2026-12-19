package fluidnet_test

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
)

func BenchmarkDarcyWeisbachDropBar_Turbulent(b *testing.B) {
	props, err := fluidnet.Properties(fluidnet.JetA1)
	if err != nil {
		b.Fatal(err)
	}
	var sink float64
	b.ReportAllocs()
	for b.Loop() {
		dp, _, _, _, err := fluidnet.DarcyWeisbachDropBar(props, 16.0, 10.0, 0.0015, 60.0)
		if err != nil {
			b.Fatal(err)
		}
		sink += dp
	}
	_ = sink
}
