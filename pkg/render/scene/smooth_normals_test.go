package scene

import (
	"math"
	"sync"
	"testing"
)

func buildTestSphereMeshBuffer(nLat, nLon int) *MeshBuffer {
	m := &MeshBuffer{}
	var comp uint32 = 1
	var panel uint32
	for i := 0; i < nLat; i++ {
		th0 := math.Pi * float64(i) / float64(nLat)
		th1 := math.Pi * float64(i+1) / float64(nLat)
		for j := 0; j < nLon; j++ {
			ph0 := 2 * math.Pi * float64(j) / float64(nLon)
			ph1 := 2 * math.Pi * float64(j+1) / float64(nLon)
			p00 := [3]float32{float32(math.Sin(th0) * math.Cos(ph0)), float32(math.Sin(th0) * math.Sin(ph0)), float32(math.Cos(th0))}
			p10 := [3]float32{float32(math.Sin(th1) * math.Cos(ph0)), float32(math.Sin(th1) * math.Sin(ph0)), float32(math.Cos(th1))}
			p11 := [3]float32{float32(math.Sin(th1) * math.Cos(ph1)), float32(math.Sin(th1) * math.Sin(ph1)), float32(math.Cos(th1))}
			p01 := [3]float32{float32(math.Sin(th0) * math.Cos(ph1)), float32(math.Sin(th0) * math.Sin(ph1)), float32(math.Cos(th0))}
			addTri := func(a, b, c [3]float32) {
				base := uint32(len(m.Positions) / 3)
				m.Positions = append(m.Positions, a[0], a[1], a[2], b[0], b[1], b[2], c[0], c[1], c[2])
				m.Normals = append(m.Normals, 0, 0, 1, 0, 0, 1, 0, 0, 1)
				m.Indices = append(m.Indices, base, base+1, base+2)
				m.ComponentID = append(m.ComponentID, comp)
				m.PanelID = append(m.PanelID, panel)
				panel++
			}
			if i > 0 {
				addTri(p00, p10, p11)
			}
			if i < nLat-1 {
				addTri(p00, p11, p01)
			}
		}
	}
	return m
}

func TestComputeSmoothNormalsFastSerialVsParallelAndRace(t *testing.T) {
	t.Parallel()

	m1 := buildTestSphereMeshBuffer(32, 64)
	m2 := buildTestSphereMeshBuffer(32, 64)

	ComputeSmoothNormalsFastWithWorkers(m1, 35.0, 1)
	ComputeSmoothNormalsFastWithWorkers(m2, 35.0, 4)

	if len(m1.SmoothNormals) != len(m1.Indices) || len(m2.SmoothNormals) != len(m2.Indices) {
		t.Fatalf("unexpected SmoothNormals len: %d vs %d", len(m1.SmoothNormals), len(m2.SmoothNormals))
	}
	for i := range m1.SmoothNormals {
		a, b := m1.SmoothNormals[i], m2.SmoothNormals[i]
		for k := 0; k < 3; k++ {
			if math.IsNaN(float64(a[k])) || math.Abs(float64(a[k]-b[k])) > 1e-5 {
				t.Fatalf("normal[%d][%d] serial=%g parallel=%g", i, k, a[k], b[k])
			}
		}
	}

	// Concurrent calls on independent MeshBuffers under -race.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mb := buildTestSphereMeshBuffer(16, 32)
			RecalcSmoothNormalsFast(mb, 28.0)
			if len(mb.SmoothNormals) != len(mb.Indices) {
				t.Errorf("SmoothNormals len=%d want %d", len(mb.SmoothNormals), len(mb.Indices))
			}
		}()
	}
	wg.Wait()
}

func BenchmarkComputeSmoothNormalsFast_8kTris(b *testing.B) {
	m := buildTestSphereMeshBuffer(64, 64) // ~8,064 triangles
	b.ReportAllocs()
	for b.Loop() {
		ComputeSmoothNormalsFast(m, 28.0)
	}
}
