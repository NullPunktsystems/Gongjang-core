// Package plot provides Aperture's pure-Go 2D scientific plotting core
// supporting polars, marching-squares contours (Ps doghouse / TSFC carpet),
// FAR/MIL V-n envelopes, MIL-STD-1797A s-plane pole-zero maps, Bode/Nichols
// stability charts, and high-frequency telemetry strip charts with deterministic
// PNG and SVG export.
package plot

import "image/color"

// Format selects the headless export encoding.
type Format string

const (
	FormatPNG Format = "png"
	FormatSVG Format = "svg"
)

// PlotKind identifies specialized aerospace scientific chart types.
type PlotKind string

const (
	KindLine    PlotKind = "line"
	KindContour PlotKind = "contour"
	KindVn      PlotKind = "vn"
	KindSPlane  PlotKind = "splane"
	KindBode    PlotKind = "bode"
	KindNichols PlotKind = "nichols"
	KindPareto  PlotKind = "pareto"
)

// AxisSpec configures one plot axis.
type AxisSpec struct {
	Label      string
	Unit       string
	Min        *float64
	Max        *float64
	LogScale   bool
	Inverted   bool     // e.g. -Cp upward in aerodynamic pressure plots
	TickLabels []string // Optional categorical/station tick labels indexed at 0, 1, ..., N-1
}

// SeriesData holds one 2D curve or scatter dataset.
type SeriesData struct {
	Name   string
	X      []float64
	Y      []float64
	Color  color.RGBA
	Dashed bool
	Points bool // Draw point markers (scatter / Pareto / eigenmode poles)
}

// ContourData defines a 2D regular scalar grid Z[iy*NX + ix] for marching squares.
type ContourData struct {
	X      []float64 // len NX
	Y      []float64 // len NY
	Z      []float64 // len NX*NY, row-major [iy*NX + ix]
	Levels []float64
}

// Annotation adds engineering regions, limit lines, or callouts.
type Annotation struct {
	Label string
	X0    float64
	Y0    float64
	X1    float64
	Y1    float64
	Color color.RGBA
	IsBox bool // Shaded region vs line/callout
}

// PlotSpec is the complete declarative specification for a scientific plot.
type PlotSpec struct {
	Kind           PlotKind
	Format         Format
	Width          int
	Height         int
	Theme          string // "dark" | "light"
	Title          string
	XAxis          AxisSpec
	YAxis          AxisSpec
	Series         []SeriesData
	Contours       *ContourData
	Annotations    []Annotation
	ProvenanceNote string
}

// Point2D is a single 2D coordinate.
type Point2D struct {
	X, Y float64
}

// ContourLine is one extracted iso-contour segment list at a constant Level.
type ContourLine struct {
	Level    float64
	Segments [][2]Point2D
}

// RectF defines the plot canvas area inside the image.
type RectF struct {
	X0, Y0, X1, Y1 float64
}

// ComputedLayout holds resolved domains, ticks, and pixel mapping for both
// headless SVG/PNG export and interactive Gio rendering.
type ComputedLayout struct {
	PlotRect       RectF
	XMin, XMax     float64
	YMin, YMax     float64
	XTicks, YTicks []float64
	Contours       []ContourLine
}
