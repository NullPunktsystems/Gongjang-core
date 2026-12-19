package topology

import (
	"context"
	"testing"
)

func BenchmarkRunSIMP_24x10(b *testing.B) {
	cfg := SIMPConfig{
		Nx:         24,
		Ny:         10,
		VolumeFrac: 0.45,
		Penal:      3.0,
		RMin:       1.5,
		MaxIter:    20,
		LoadCase:   LoadCaseCantilever,
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := RunSIMP(context.Background(), cfg); err != nil {
			b.Fatal(err)
		}
	}
}
