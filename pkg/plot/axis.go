package plot

import (
	"fmt"
	"math"
)

// ComputeLayout computes axis bounds, nice tick values, and optional contours.
func ComputeLayout(spec PlotSpec) ComputedLayout {
	w := float64(spec.Width)
	h := float64(spec.Height)
	if w <= 0 {
		w = 800
	}
	if h <= 0 {
		h = 480
	}
	padL, padR, padT, padB := 64.0, 24.0, 34.0, 48.0
	rect := RectF{X0: padL, Y0: padT, X1: math.Max(padL+20, w-padR), Y1: math.Max(padT+20, h-padB)}

	xMin, xMax := math.Inf(1), math.Inf(-1)
	yMin, yMax := math.Inf(1), math.Inf(-1)
	for _, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		for i := 0; i < n; i++ {
			x, y := s.X[i], s.Y[i]
			if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
				continue
			}
			if x < xMin {
				xMin = x
			}
			if x > xMax {
				xMax = x
			}
			if y < yMin {
				yMin = y
			}
			if y > yMax {
				yMax = y
			}
		}
	}
	if spec.Contours != nil && len(spec.Contours.X) > 0 && len(spec.Contours.Y) > 0 {
		for _, x := range spec.Contours.X {
			if x < xMin {
				xMin = x
			}
			if x > xMax {
				xMax = x
			}
		}
		for _, y := range spec.Contours.Y {
			if y < yMin {
				yMin = y
			}
			if y > yMax {
				yMax = y
			}
		}
	}
	if math.IsInf(xMin, 1) || xMin >= xMax {
		xMin, xMax = 0, 1
	}
	if math.IsInf(yMin, 1) || yMin >= yMax {
		yMin, yMax = 0, 1
	}
	if spec.XAxis.Min != nil {
		xMin = *spec.XAxis.Min
	}
	if spec.XAxis.Max != nil {
		xMax = *spec.XAxis.Max
	}
	if spec.YAxis.Min != nil {
		yMin = *spec.YAxis.Min
	}
	if spec.YAxis.Max != nil {
		yMax = *spec.YAxis.Max
	}
	if xMax <= xMin {
		xMax = xMin + 1
	}
	if yMax <= yMin {
		yMax = yMin + 1
	}

	xTicks := NiceTicks(xMin, xMax, 6)
	if len(spec.XAxis.TickLabels) > 0 {
		xTicks = make([]float64, len(spec.XAxis.TickLabels))
		for i := range spec.XAxis.TickLabels {
			xTicks[i] = float64(i)
		}
	}
	yTicks := NiceTicks(yMin, yMax, 5)
	if len(spec.YAxis.TickLabels) > 0 {
		yTicks = make([]float64, len(spec.YAxis.TickLabels))
		for i := range spec.YAxis.TickLabels {
			yTicks[i] = float64(i)
		}
	}

	lay := ComputedLayout{
		PlotRect: rect,
		XMin:     xMin,
		XMax:     xMax,
		YMin:     yMin,
		YMax:     yMax,
		XTicks:   xTicks,
		YTicks:   yTicks,
	}
	if spec.Contours != nil {
		lay.Contours = ExtractContours(spec.Contours)
	}
	return lay
}

// MapX converts data X to canvas pixel X.
func (l ComputedLayout) MapX(x float64, ax AxisSpec) float64 {
	u := normalizeAxis(x, l.XMin, l.XMax, ax.LogScale)
	if ax.Inverted {
		u = 1.0 - u
	}
	return l.PlotRect.X0 + u*(l.PlotRect.X1-l.PlotRect.X0)
}

// MapY converts data Y to canvas pixel Y (top-down image coords).
func (l ComputedLayout) MapY(y float64, ax AxisSpec) float64 {
	u := normalizeAxis(y, l.YMin, l.YMax, ax.LogScale)
	if !ax.Inverted {
		u = 1.0 - u
	}
	return l.PlotRect.Y0 + u*(l.PlotRect.Y1-l.PlotRect.Y0)
}

func normalizeAxis(v, lo, hi float64, logScale bool) float64 {
	if logScale && lo > 0 && hi > lo && v > 0 {
		return (math.Log10(v) - math.Log10(lo)) / (math.Log10(hi) - math.Log10(lo))
	}
	return (v - lo) / (hi - lo)
}

// NiceTicks generates clean engineering tick marks in [lo, hi].
func NiceTicks(lo, hi float64, targetCount int) []float64 {
	if targetCount < 2 {
		targetCount = 2
	}
	span := hi - lo
	if span <= 0 || math.IsNaN(span) || math.IsInf(span, 0) {
		return []float64{lo}
	}
	gen := func(step float64) []float64 {
		start := math.Ceil(lo/step-1e-9) * step
		var ticks []float64
		for v := start; v <= hi+step*1e-6; v += step {
			if math.Abs(v) < step*1e-9 {
				v = 0
			}
			ticks = append(ticks, v)
			if len(ticks) > 32 {
				break
			}
		}
		return ticks
	}
	rawStep := span / float64(targetCount)
	mag := math.Pow(10, math.Floor(math.Log10(rawStep)))
	candidates := []float64{
		10.0 * mag,
		5.0 * mag,
		2.5 * mag,
		2.0 * mag,
		1.0 * mag,
		0.5 * mag,
	}
	minDesired := max(3, targetCount-1)
	var best []float64
	bestErr := math.Inf(1)
	for _, step := range candidates {
		if step <= 0 {
			continue
		}
		ticks := gen(step)
		n := len(ticks)
		if n == 0 {
			continue
		}
		errVal := math.Abs(float64(n) - float64(targetCount))
		if n < minDesired {
			errVal += 10.0 * float64(minDesired-n)
		} else if n > targetCount+2 {
			errVal += 2.0 * float64(n-(targetCount+2))
		}
		if errVal < bestErr {
			bestErr = errVal
			best = ticks
		}
	}
	if len(best) == 0 {
		return []float64{lo, hi}
	}
	return best
}

// FormatTick formats a tick value compactly in engineering notation.
func FormatTick(v float64) string {
	if math.Abs(v) < 1e-12 {
		return "0"
	}
	if math.Abs(v) >= 1e4 || (math.Abs(v) > 0 && math.Abs(v) < 1e-2) {
		return fmt.Sprintf("%.2g", v)
	}
	return fmt.Sprintf("%.4g", v)
}

// MinMaxDecimate performs O(N) zero-allocation per-pixel-column min/max decimation
// into dst, preserving every transient spike in high-frequency 6-DOF telemetry strips.
func MinMaxDecimate(x, y []float64, maxBuckets int, dst []Point2D) []Point2D {
	n := min(len(x), len(y))
	dst = dst[:0]
	if n == 0 || maxBuckets <= 0 {
		return dst
	}
	if n <= maxBuckets*2 {
		for i := 0; i < n; i++ {
			dst = append(dst, Point2D{X: x[i], Y: y[i]})
		}
		return dst
	}
	x0, x1 := x[0], x[n-1]
	span := x1 - x0
	if span <= 0 {
		span = float64(n)
	}
	bucketSize := float64(n) / float64(maxBuckets)
	for b := 0; b < maxBuckets; b++ {
		iStart := int(float64(b) * bucketSize)
		iEnd := int(float64(b+1) * bucketSize)
		if iEnd > n {
			iEnd = n
		}
		if iStart >= iEnd {
			continue
		}
		minIdx, maxIdx := iStart, iStart
		minY, maxY := y[iStart], y[iStart]
		for i := iStart + 1; i < iEnd; i++ {
			if y[i] < minY {
				minY = y[i]
				minIdx = i
			}
			if y[i] > maxY {
				maxY = y[i]
				maxIdx = i
			}
		}
		if minIdx <= maxIdx {
			dst = append(dst, Point2D{X: x[minIdx], Y: y[minIdx]})
			if maxIdx != minIdx {
				dst = append(dst, Point2D{X: x[maxIdx], Y: y[maxIdx]})
			}
		} else {
			dst = append(dst, Point2D{X: x[maxIdx], Y: y[maxIdx]})
			dst = append(dst, Point2D{X: x[minIdx], Y: y[minIdx]})
		}
	}
	return dst
}
