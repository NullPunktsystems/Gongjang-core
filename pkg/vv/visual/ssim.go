// Package visual implements Aperture's pure-Go headless PNG perceptual diff
// engine (SHA-256 fast-path + SSIM + per-channel delta + 10x diff heatmap) for
// zero-GPU NixOS CI visual regression testing.
package visual

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
)

// DiffOptions configures the perceptual visual regression gate.
type DiffOptions struct {
	MinSSIM        float64 // Default 0.9985
	MaxChannelDiff uint8   // Default 2 (out of 255) on 99.9% of pixels
	MaxOutlierFrac float64 // Default 0.001 (0.1% of pixels allowed > MaxChannelDiff)
}

// DefaultDiffOptions returns the locked CI visual regression thresholds.
func DefaultDiffOptions() DiffOptions {
	return DiffOptions{
		MinSSIM:        0.9985,
		MaxChannelDiff: 2,
		MaxOutlierFrac: 0.001,
	}
}

// DiffResult summarizes a PNG visual comparison.
type DiffResult struct {
	ExactSHA256Match bool    `json:"exact_sha256_match"`
	ExpectedSHA256   string  `json:"expected_sha256"`
	ActualSHA256     string  `json:"actual_sha256"`
	Width            int     `json:"width"`
	Height           int     `json:"height"`
	SSIM             float64 `json:"ssim"`
	MaxChannelDelta  uint8   `json:"max_channel_delta"`
	OutlierFraction  float64 `json:"outlier_fraction"`
	Passed           bool    `json:"passed"`
	DiffHeatmapPNG   []byte  `json:"-"` // Populated on mismatch (10x amplified RGB deltas)
}

// ComparePNGBytes compares two PNG-encoded images using SHA-256 fast-path and
// luminance-weighted 8x8 windowed SSIM plus per-channel delta bounds.
func ComparePNGBytes(expectedPNG, actualPNG []byte, opts DiffOptions) (DiffResult, error) {
	if opts.MinSSIM <= 0 {
		opts = DefaultDiffOptions()
	}
	hExp := sha256.Sum256(expectedPNG)
	hAct := sha256.Sum256(actualPNG)

	res := DiffResult{
		ExpectedSHA256: hex.EncodeToString(hExp[:]),
		ActualSHA256:   hex.EncodeToString(hAct[:]),
	}

	imgExp, err := png.Decode(bytes.NewReader(expectedPNG))
	if err != nil {
		return res, fmt.Errorf("visual: decode expected PNG: %w", err)
	}
	imgAct, err := png.Decode(bytes.NewReader(actualPNG))
	if err != nil {
		return res, fmt.Errorf("visual: decode actual PNG: %w", err)
	}

	bExp := imgExp.Bounds()
	bAct := imgAct.Bounds()
	if bExp.Dx() != bAct.Dx() || bExp.Dy() != bAct.Dy() {
		return res, fmt.Errorf("visual: dimension mismatch expected=%dx%d actual=%dx%d",
			bExp.Dx(), bExp.Dy(), bAct.Dx(), bAct.Dy())
	}
	res.Width = bExp.Dx()
	res.Height = bExp.Dy()

	if hExp == hAct {
		res.ExactSHA256Match = true
		res.SSIM = 1.0
		res.Passed = true
		return res, nil
	}

	return compareImages(imgExp, imgAct, res, opts)
}

func compareImages(imgExp, imgAct image.Image, res DiffResult, opts DiffOptions) (DiffResult, error) {
	w, h := res.Width, res.Height
	if w == 0 || h == 0 {
		return res, errors.New("visual: empty image")
	}

	lumExp := make([]float64, w*h)
	lumAct := make([]float64, w*h)
	diffImg := image.NewRGBA(image.Rect(0, 0, w, h))

	bExp := imgExp.Bounds()
	bAct := imgAct.Bounds()

	var maxDelta uint8
	var outliers int
	totalPixels := w * h

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r1, g1, bl1, a1 := rgba8(imgExp.At(bExp.Min.X+x, bExp.Min.Y+y))
			r2, g2, bl2, a2 := rgba8(imgAct.At(bAct.Min.X+x, bAct.Min.Y+y))

			idx := y*w + x
			// Rec.709 luminance in [0, 255]
			lumExp[idx] = 0.2126*float64(r1) + 0.7152*float64(g1) + 0.0722*float64(bl1)
			lumAct[idx] = 0.2126*float64(r2) + 0.7152*float64(g2) + 0.0722*float64(bl2)

			dr := absDiffU8(r1, r2)
			dg := absDiffU8(g1, g2)
			db := absDiffU8(bl1, bl2)
			da := absDiffU8(a1, a2)
			dm := max(dr, max(dg, max(db, da)))
			if dm > maxDelta {
				maxDelta = dm
			}
			if dm > opts.MaxChannelDiff {
				outliers++
			}
			diffImg.SetRGBA(x, y, color.RGBA{
				R: clampU8(int(dr) * 10),
				G: clampU8(int(dg) * 10),
				B: clampU8(int(db) * 10),
				A: 255,
			})
		}
	}

	res.SSIM = computeWindowedSSIM(lumExp, lumAct, w, h)
	res.MaxChannelDelta = maxDelta
	res.OutlierFraction = float64(outliers) / float64(totalPixels)
	res.Passed = res.SSIM >= opts.MinSSIM && res.OutlierFraction <= opts.MaxOutlierFrac

	if !res.Passed {
		var buf bytes.Buffer
		if err := png.Encode(&buf, diffImg); err == nil {
			res.DiffHeatmapPNG = buf.Bytes()
		}
	}
	return res, nil
}

// computeWindowedSSIM computes mean SSIM over non-overlapping 8x8 blocks (Wang et al. 2004).
func computeWindowedSSIM(a, b []float64, w, h int) float64 {
	const (
		c1 = (0.01 * 255.0) * (0.01 * 255.0)
		c2 = (0.03 * 255.0) * (0.03 * 255.0)
	)
	block := 8
	if w < block || h < block {
		return blockSSIM(a, b, w, 0, 0, w, h, c1, c2)
	}
	var sum float64
	var count int
	for y := 0; y <= h-block; y += block {
		for x := 0; x <= w-block; x += block {
			sum += blockSSIM(a, b, w, x, y, block, block, c1, c2)
			count++
		}
	}
	if count == 0 {
		return 1.0
	}
	return sum / float64(count)
}

func blockSSIM(a, b []float64, stride, x0, y0, bw, bh int, c1, c2 float64) float64 {
	n := float64(bw * bh)
	var sumA, sumB float64
	for dy := 0; dy < bh; dy++ {
		row := (y0+dy)*stride + x0
		for dx := 0; dx < bw; dx++ {
			sumA += a[row+dx]
			sumB += b[row+dx]
		}
	}
	muA := sumA / n
	muB := sumB / n

	var varA, varB, covAB float64
	for dy := 0; dy < bh; dy++ {
		row := (y0+dy)*stride + x0
		for dx := 0; dx < bw; dx++ {
			da := a[row+dx] - muA
			db := b[row+dx] - muB
			varA += da * da
			varB += db * db
			covAB += da * db
		}
	}
	varA /= n
	varB /= n
	covAB /= n

	num := (2*muA*muB + c1) * (2*covAB + c2)
	den := (muA*muA + muB*muB + c1) * (varA + varB + c2)
	if den == 0 {
		return 1.0
	}
	return math.Max(-1.0, math.Min(1.0, num/den))
}

func rgba8(c color.Color) (uint8, uint8, uint8, uint8) {
	r, g, b, a := c.RGBA()
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func clampU8(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
