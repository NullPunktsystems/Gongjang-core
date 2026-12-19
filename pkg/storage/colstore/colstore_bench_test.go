package colstore

import (
	"bytes"
	"math"
	"testing"
)

func makeBenchColStore(nCols, nRows int) *ColumnStore {
	cols := make([]Column, nCols)
	for c := range nCols {
		vals := make([]float64, nRows)
		for r := range nRows {
			vals[r] = math.Sin(float64(r+c)*0.01) * float64(c+1)
		}
		cols[c] = Column{
			Name:   "col_" + string(rune('a'+c%26)),
			Unit:   "m",
			Values: vals,
		}
	}
	return &ColumnStore{
		Magic:      MagicColStore,
		Schema:     "gongjang.bench.v1",
		Provenance: "bench",
		Columns:    cols,
	}
}

func BenchmarkColStoreWrite_8x16k(b *testing.B) {
	cs := makeBenchColStore(8, 16384)
	var buf bytes.Buffer
	buf.Grow(8 * 16384 * 8 + 4096)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := Write(&buf, cs); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkColStoreRead_8x16k(b *testing.B) {
	cs := makeBenchColStore(8, 16384)
	var buf bytes.Buffer
	if err := Write(&buf, cs); err != nil {
		b.Fatal(err)
	}
	raw := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Read(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}
