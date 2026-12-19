package livery

import (
	"math"
	"testing"
)

func TestClampNaNSafety(t *testing.T) {
	if got := clampF(math.NaN(), 0.5, 2.5); got != 0.5 {
		t.Fatalf("clampF(NaN, 0.5, 2.5) = %v, want 0.5", got)
	}
	if got := clampU8(math.NaN()); got != 0 {
		t.Fatalf("clampU8(NaN) = %d, want 0", got)
	}
}
