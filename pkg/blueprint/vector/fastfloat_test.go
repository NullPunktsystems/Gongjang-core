package vector

import (
	"math"
	"strconv"
	"testing"
)

func TestAppendFixedExactParity(t *testing.T) {
	t.Parallel()

	negZero := math.Copysign(0, -1)
	edgeCases := []float64{
		0, negZero, -0.0000001, 0.0000001,
		1, -1, 0.5, -0.5, 0.005, -0.005, 0.0005, -0.0005,
		1.2345, -1.2345, 999.9999, -999.9999,
		123456.789123, -123456.789123,
		99999999.999, -99999999.999, 1e8, -1e8, 1e12,
		math.NaN(), math.Inf(1), math.Inf(-1),
	}

	check := func(v float64, prec int, fn func([]byte, float64) []byte) {
		want := string(strconv.AppendFloat(nil, v, 'f', prec, 64))
		got := string(fn(nil, v))
		if got != want {
			t.Fatalf("prec=%d v=%.17g: got=%q want=%q", prec, v, got, want)
		}
	}

	for _, v := range edgeCases {
		check(v, 2, appendFixed2)
		check(v, 3, appendFixed3)
		check(v, 4, appendFixed4)
		check(v, 6, appendFixed6)
	}

	// Deterministic sweep across 10,000 non-trivial CAD coordinate values.
	for i := -5000; i <= 5000; i++ {
		v := float64(i)*0.1379123 + math.Sin(float64(i)*0.31)*12.3456789
		check(v, 2, appendFixed2)
		check(v, 3, appendFixed3)
		check(v, 4, appendFixed4)
		check(v, 6, appendFixed6)
	}
}
