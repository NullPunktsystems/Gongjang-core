// Package colormap provides perceptually uniform 256-entry RGB lookup tables
// for aerospace scalar field visualization (Cp, Cf, Gamma, Mach, Vorticity, Stress).
package colormap

import (
	"image/color"
	"math"
	"strings"
)

// LUT is a 256-entry RGB colormap.
type LUT struct {
	Name   string
	Colors [256]color.RGBA
}

// Sample maps a normalized scalar t in [0, 1] to an RGBA color.
func (l *LUT) Sample(t float32) color.RGBA {
	if math.IsNaN(float64(t)) {
		return color.RGBA{R: 128, G: 0, B: 128, A: 255}
	}
	if t <= 0 {
		return l.Colors[0]
	}
	if t >= 1 {
		return l.Colors[255]
	}
	f := t * 255.0
	i0 := int(f)
	if i0 >= 255 {
		return l.Colors[255]
	}
	frac := f - float32(i0)
	c0 := l.Colors[i0]
	c1 := l.Colors[i0+1]
	return color.RGBA{
		R: uint8(float32(c0.R) + (float32(c1.R)-float32(c0.R))*frac + 0.5),
		G: uint8(float32(c0.G) + (float32(c1.G)-float32(c0.G))*frac + 0.5),
		B: uint8(float32(c0.B) + (float32(c1.B)-float32(c0.B))*frac + 0.5),
		A: 255,
	}
}

type stop struct {
	t       float64
	r, g, b float64
}

func buildLUT(name string, stops []stop) *LUT {
	l := &LUT{Name: name}
	for i := 0; i < 256; i++ {
		t := float64(i) / 255.0
		var s0, s1 stop
		s0 = stops[0]
		s1 = stops[len(stops)-1]
		for k := 0; k < len(stops)-1; k++ {
			if t >= stops[k].t && t <= stops[k+1].t {
				s0 = stops[k]
				s1 = stops[k+1]
				break
			}
		}
		var u float64
		if s1.t > s0.t {
			u = (t - s0.t) / (s1.t - s0.t)
		}
		r := clampU8((s0.r + (s1.r-s0.r)*u) * 255.0)
		g := clampU8((s0.g + (s1.g-s0.g)*u) * 255.0)
		b := clampU8((s0.b + (s1.b-s0.b)*u) * 255.0)
		l.Colors[i] = color.RGBA{R: r, G: g, B: b, A: 255}
	}
	return l
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

var (
	// Viridis is perceptually uniform, colorblind-safe default for positive scalars.
	Viridis = buildLUT("viridis", []stop{
		{0.00, 0.267, 0.005, 0.329},
		{0.25, 0.229, 0.322, 0.546},
		{0.50, 0.128, 0.567, 0.551},
		{0.75, 0.369, 0.789, 0.383},
		{1.00, 0.993, 0.906, 0.144},
	})

	// Turbo is high-contrast rainbow-like perceptual map for Mach & vorticity fields.
	Turbo = buildLUT("turbo", []stop{
		{0.00, 0.190, 0.072, 0.232},
		{0.20, 0.158, 0.459, 0.935},
		{0.40, 0.105, 0.808, 0.690},
		{0.60, 0.643, 0.969, 0.235},
		{0.80, 0.988, 0.525, 0.145},
		{1.00, 0.480, 0.016, 0.012},
	})

	// Coolwarm is a diverging blue-white-red map ideal for Cp centered at 0.
	Coolwarm = buildLUT("coolwarm", []stop{
		{0.00, 0.230, 0.299, 0.754},
		{0.25, 0.553, 0.690, 0.996},
		{0.50, 0.865, 0.865, 0.865},
		{0.75, 0.957, 0.604, 0.482},
		{1.00, 0.706, 0.016, 0.150},
	})

	// Inferno is ideal for skin friction Cf and supersonic aerodynamic heating.
	Inferno = buildLUT("inferno", []stop{
		{0.00, 0.001, 0.000, 0.014},
		{0.25, 0.341, 0.062, 0.429},
		{0.50, 0.735, 0.216, 0.330},
		{0.75, 0.978, 0.557, 0.035},
		{1.00, 0.988, 0.998, 0.645},
	})
)

// Lookup returns a named colormap LUT, defaulting to Viridis if unknown.
func Lookup(name string) *LUT {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "turbo":
		return Turbo
	case "coolwarm", "cp":
		return Coolwarm
	case "inferno", "cf", "heat":
		return Inferno
	default:
		return Viridis
	}
}
