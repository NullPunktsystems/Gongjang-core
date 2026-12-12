package clash

import (
	"fmt"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func BenchmarkAssemblyClash(b *testing.B) {
	items := make([]AssemblyItem, 32)
	for i := 0; i < 32; i++ {
		col := float32(i % 8)
		row := float32(i / 8)
		x0 := col * 0.030
		y0 := row * 0.030
		items[i] = AssemblyItem{
			ID:     fmt.Sprintf("COMP_%02d", i),
			Meshes: []*scene.MeshBuffer{makeBoxMesh(x0, y0, 0, x0+0.025, y0+0.025, 0.015)},
		}
	}
	// Introduce one deliberate tight-clearance neighbor pair so narrow-phase executes.
	items[31] = AssemblyItem{
		ID:     "COMP_31",
		Meshes: []*scene.MeshBuffer{makeBoxMesh(0.026, 0, 0, 0.045, 0.020, 0.015)},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep, err := CheckAssemblyClash(items, 2.0)
		if err != nil {
			b.Fatalf("CheckAssemblyClash: %v", err)
		}
		if rep.ItemCount != 32 {
			b.Fatalf("unexpected item count %d", rep.ItemCount)
		}
	}
}
