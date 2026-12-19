//go:build amd64

package swrast

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func makeParityBackdrop(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*37 + y*13 + 7) & 0xFF),
				G: uint8((x*11 ^ y*53 + 19) & 0xFF),
				B: uint8(((x + y*7) * 29) & 0xFF),
				A: 255,
			})
		}
	}
	return img
}

// TestSIMDParityAVX2VsScalar verifies exact bit-for-bit output parity between
// the amd64 AVX2 assembly kernels and the pure-Go scalar fallback across odd
// and edge dimensions for StreamCopyBytes, LightFrosted, and RenderLiquidLens.
func TestSIMDParityAVX2VsScalar(t *testing.T) {
	if !cpuidHasAVX2() {
		t.Skip("host CPU lacks AVX2")
	}
	orig := hasAVX2
	defer func() { hasAVX2 = orig }()

	t.Run("StreamCopyBytes", func(t *testing.T) {
		sizes := []int{0, 1, 7, 31, 32, 127, 128, 256 << 10, (256 << 10) + 137, (512 << 10) + 19}
		for _, sz := range sizes {
			for _, off := range []int{0, 1, 15, 31} {
				src := make([]byte, sz+off)
				for i := range src {
					src[i] = byte((i*31 + 17) & 0xFF)
				}
				dstScalar := make([]byte, sz+off)
				dstAVX2 := make([]byte, sz+off)

				hasAVX2 = false
				StreamCopyBytes(dstScalar[off:], src[off:])

				hasAVX2 = true
				StreamCopyBytes(dstAVX2[off:], src[off:])

				if !bytes.Equal(dstAVX2, dstScalar) {
					t.Fatalf("StreamCopyBytes mismatch for size=%d off=%d", sz, off)
				}
			}
		}
	})

	t.Run("LightFrostedAndRegions", func(t *testing.T) {
		dims := [][2]int{
			{1, 1}, {7, 7}, {8, 8}, {9, 9}, {17, 13}, {129, 79}, {320, 180},
		}
		for _, d := range dims {
			src := makeParityBackdrop(d[0], d[1])

			hasAVX2 = false
			refFull := LightFrostedBackdropImage(src)
			hasAVX2 = true
			gotFull := LightFrostedBackdropImage(src)

			if !bytes.Equal(gotFull.Pix, refFull.Pix) {
				t.Fatalf("LightFrostedBackdropImage mismatch for %dx%d", d[0], d[1])
			}

			rects := []image.Rectangle{
				image.Rect(0, 0, max(1, d[0]/3), d[1]),
				image.Rect(max(0, d[0]-max(1, d[0]/4)), 0, d[0], d[1]),
			}
			hasAVX2 = false
			refRects := LightFrostedBackdropImageForRects(src, rects)
			hasAVX2 = true
			gotRects := LightFrostedBackdropImageForRects(src, rects)

			if !bytes.Equal(gotRects.Pix, refRects.Pix) {
				t.Fatalf("LightFrostedBackdropImageForRects mismatch for %dx%d", d[0], d[1])
			}
		}
	})

	t.Run("BlurredBackdropQuarterAndKawase", func(t *testing.T) {
		dims := [][2]int{
			{1, 1}, {4, 4}, {7, 7}, {8, 8}, {15, 13}, {33, 29}, {129, 79}, {320, 180}, {641, 363},
		}
		for _, d := range dims {
			src := makeParityBackdrop(d[0], d[1])

			hasAVX2 = false
			ref := BlurredBackdropImage(src)
			hasAVX2 = true
			got := BlurredBackdropImage(src)

			if !bytes.Equal(got.Pix, ref.Pix) {
				t.Fatalf("BlurredBackdropImage AVX2 vs scalar mismatch for %dx%d", d[0], d[1])
			}
		}
	})

	t.Run("RenderLiquidLensAllModes", func(t *testing.T) {
		sharp := makeParityBackdrop(320, 180)
		hasAVX2 = false
		frosted := LightFrostedBackdropImage(sharp)
		fullSz := image.Pt(320, 180)

		widths := []int{1, 7, 8, 9, 17, 129, 256}
		heights := []int{1, 7, 17, 34, 65, 130}

		for _, dark := range []bool{true, false} {
			for _, clearMode := range []bool{true, false} {
				for _, withChroma := range []bool{true, false} {
					tint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
					if !dark {
						tint = color.NRGBA{R: 248, G: 250, B: 255, A: 184}
					}
					if clearMode {
						tint.A = 118
					}
					bg := frosted
					if clearMode {
						bg = sharp
					}
					for _, w := range widths {
						for _, h := range heights {
							rad := float32(min(w, h)) * 0.35
							p := DefaultLiquidLensParams(dark, clearMode, tint, rad)
							if !withChroma {
								p.Chroma = 0
							}
							origin := image.Pt(11, 13)
							sz := image.Pt(w, h)

							hasAVX2 = false
							ref := RenderLiquidLens(nil, bg, fullSz, origin, sz, p)

							hasAVX2 = true
							got := RenderLiquidLens(nil, bg, fullSz, origin, sz, p)

							if len(got.Pix) != len(ref.Pix) {
								t.Fatalf("dark=%v clear=%v chroma=%v %dx%d: len mismatch %d vs %d",
									dark, clearMode, withChroma, w, h, len(got.Pix), len(ref.Pix))
							}
							// Allow at most 1 LSB (1/255) for float32 multiply associativity
							// between scalar (v*vib)*invTA and AVX2 v*(vib*invTA).
							for i := range ref.Pix {
								diff := int(got.Pix[i]) - int(ref.Pix[i])
								if diff < 0 {
									diff = -diff
								}
								if diff > 1 {
									t.Fatalf("dark=%v clear=%v chroma=%v %dx%d byte %d (px %d,%d ch %d): avx2=%d scalar=%d",
										dark, clearMode, withChroma, w, h, i, (i/4)%w, (i/4)/w, i%4, got.Pix[i], ref.Pix[i])
								}
							}
						}
					}
				}
			}
		}
	})
}
