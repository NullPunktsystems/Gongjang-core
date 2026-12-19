package powernet

import (
	"math"
	"testing"
)

func TestClampNaNSafe(t *testing.T) {
	if got := clamp(math.NaN(), 0, 1); got != 0 {
		t.Fatalf("clamp(NaN, 0, 1) = %v, want 0", got)
	}
	if got := clamp(math.Inf(-1), -5, 5); got != -5 {
		t.Fatalf("clamp(-Inf, -5, 5) = %v, want -5", got)
	}
	if got := clamp(math.Inf(1), -5, 5); got != 5 {
		t.Fatalf("clamp(+Inf, -5, 5) = %v, want 5", got)
	}
}
