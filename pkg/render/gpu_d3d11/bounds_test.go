package gpu_d3d11

import (
	"math"
	"testing"
)

func TestValidateRenderTargetBoundsOverflowAndCap(t *testing.T) {
	cases := []struct {
		name   string
		w, h   int
		dstLen int
		wantOK bool
	}{
		{"valid_small", 64, 64, 64 * 64 * 4, true},
		{"zero_width", 0, 64, 1024, false},
		{"neg_height", 64, -1, 1024, false},
		{"exceeds_max_dim", maxRenderTargetDim + 1, 16, (maxRenderTargetDim + 1) * 16 * 4, false},
		{"overflow_large_dims", 1 << 30, 1 << 30, 16, false},
		{"max_int_overflow", math.MaxInt, 2, 16, false},
		{"undersized_dst", 64, 64, 64*64*4 - 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rowBytes, need, err := validateRenderTargetBounds(tc.w, tc.h, tc.dstLen)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if rowBytes != tc.w*4 || need != tc.w*tc.h*4 {
					t.Fatalf("got rowBytes=%d need=%d, want %d %d", rowBytes, need, tc.w*4, tc.w*tc.h*4)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error for %+v, got rowBytes=%d need=%d", tc, rowBytes, need)
			}
		})
	}
}
