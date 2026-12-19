package cadimport

import (
	"math"
	"testing"
)

func assertEnvelopeValid(t *testing.T, env *ReferenceEnvelope) {
	t.Helper()
	if env == nil {
		return
	}
	if len(env.Triangles) > MaxTriangles {
		t.Fatalf("envelope triangle count %d exceeds MaxTriangles %d", len(env.Triangles), MaxTriangles)
	}
	if math.IsNaN(env.UnitScaleM) || math.IsInf(env.UnitScaleM, 0) || env.UnitScaleM <= 0 {
		t.Fatalf("invalid UnitScaleM: %v", env.UnitScaleM)
	}
	if !env.Bounds.IsFinite() {
		t.Fatalf("non-finite bounds: %+v", env.Bounds)
	}
}

func FuzzCADImporters(f *testing.F) {
	f.Add([]byte("solid cube\n  facet normal 0 0 1\n    outer loop\n      vertex 0 0 0\n      vertex 1 0 0\n      vertex 0 1 0\n    endloop\n  endfacet\nendsolid cube\n"))
	f.Add([]byte("ISO-10303-21;\nHEADER;\nFILE_NAME('box.step','2026-01-01',('a'),('b'),'','','');\nENDSEC;\nDATA;\n#1=CARTESIAN_POINT('',(0.,0.,0.));\n#2=CARTESIAN_POINT('',(100.,200.,300.));\nENDSEC;\nEND-ISO-10303-21;\n"))
	f.Add([]byte("solid bad\nfacet normal NaN Inf 0\nouter loop\nvertex 1e309 0 0\nvertex 0 0 0\nvertex 0 0 0\nendloop\nendfacet\nendsolid bad\n"))
	f.Add(make([]byte, 84))
	f.Add([]byte{})

	opts := ImportOptions{
		ID:         "fuzz_env",
		Name:       "Fuzz Envelope",
		Kind:       EnvelopeKeepOut,
		UnitScaleM: 0.001,
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256*1024 {
			return
		}
		if env, err := ImportSTLReferenceBytes(data, opts); err == nil {
			assertEnvelopeValid(t, env)
		}
		if env, err := ImportSTEPReferenceBytes(data, opts); err == nil {
			assertEnvelopeValid(t, env)
		}
	})
}
