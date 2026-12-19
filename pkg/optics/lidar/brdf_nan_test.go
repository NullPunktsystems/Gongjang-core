package lidar

import (
	"math"
	"testing"
)

func TestClampNaNSafety(t *testing.T) {
	if got := clamp(math.NaN(), 0.1, 0.9); got != 0.1 {
		t.Fatalf("clamp(NaN, 0.1, 0.9) = %v, want 0.1", got)
	}
}
