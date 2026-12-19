package cadimport

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func buildBenchBinarySTL(nTris int) []byte {
	buf := make([]byte, 84+nTris*50)
	copy(buf[:80], "bench binary stl")
	binary.LittleEndian.PutUint32(buf[80:84], uint32(nTris))
	for i := 0; i < nTris; i++ {
		off := 84 + i*50
		x := float32(i % 50)
		y := float32(i / 50)
		put := func(o int, v float32) { binary.LittleEndian.PutUint32(buf[o:o+4], math.Float32bits(v)) }
		put(off+0, 0)
		put(off+4, 0)
		put(off+8, 1)
		put(off+12, x)
		put(off+16, y)
		put(off+20, 0)
		put(off+24, x+1)
		put(off+28, y)
		put(off+32, 0)
		put(off+36, x)
		put(off+40, y+1)
		put(off+44, 0)
	}
	return buf
}

func buildBenchASCIISTL(nTris int) []byte {
	var b bytes.Buffer
	b.WriteString("solid bench\n")
	for i := 0; i < nTris; i++ {
		x := float64(i % 50)
		y := float64(i / 50)
		fmt.Fprintf(&b, "facet normal 0 0 1\n  outer loop\n    vertex %.1f %.1f 0\n    vertex %.1f %.1f 0\n    vertex %.1f %.1f 0\n  endloop\nendfacet\n",
			x, y, x+1, y, x, y+1)
	}
	b.WriteString("endsolid bench\n")
	return b.Bytes()
}

func BenchmarkImportBinarySTL_1000Tris(b *testing.B) {
	raw := buildBenchBinarySTL(1000)
	opts := ImportOptions{ID: "bench_bin", Kind: EnvelopeKeepOut}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ImportSTLReferenceBytes(raw, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkImportASCIISTL_1000Tris(b *testing.B) {
	raw := buildBenchASCIISTL(1000)
	opts := ImportOptions{ID: "bench_ascii", Kind: EnvelopeKeepOut}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ImportSTLReferenceBytes(raw, opts); err != nil {
			b.Fatal(err)
		}
	}
}
