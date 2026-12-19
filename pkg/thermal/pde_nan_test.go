package thermal

import (
	"math"
	"testing"
)

func TestClampNaNSafety(t *testing.T) {
	if got := clamp(math.NaN(), 200.0, 1200.0); got != 200.0 {
		t.Fatalf("clamp(NaN, 200, 1200) = %v, want 200.0", got)
	}
}
