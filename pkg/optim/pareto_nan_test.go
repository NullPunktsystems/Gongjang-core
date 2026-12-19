package optim

import (
	"math"
	"testing"
)

func TestClampRangeNaNSafety(t *testing.T) {
	if got := clampRange(math.NaN(), -1.0, 1.0); got != -1.0 {
		t.Fatalf("clampRange(NaN, -1, 1) = %v, want -1.0", got)
	}
}
