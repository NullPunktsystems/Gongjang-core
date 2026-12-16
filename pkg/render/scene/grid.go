package scene

import (
	"image/color"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// LineSegment is a 3D colored wireframe segment used for calibrated CAD grids,
// bounding-box wireframes, section-plane guides, and gizmo overlays.
type LineSegment struct {
	A     math3d.Vec3
	B     math3d.Vec3
	Color color.RGBA
	Major bool
}

// GridConfig configures a calibrated XY ground-plane reference grid.
type GridConfig struct {
	Origin     math3d.Vec3
	HalfExtent float64 // Half-size along X and Y in CAD meters (default 20 m)
	MinorStep  float64 // Grid spacing in CAD meters (default 1 m)
	MajorEvery int     // Emit a major line every N minor steps (default 5)
	MinorColor color.RGBA
	MajorColor color.RGBA
	AxisXColor color.RGBA
	AxisYColor color.RGBA
}

// DefaultGridConfig returns a calibrated 1 m / 5 m industrial dark CAD ground grid.
func DefaultGridConfig() GridConfig {
	return GridConfig{
		HalfExtent: 20.0,
		MinorStep:  1.0,
		MajorEvery: 5,
		MinorColor: color.RGBA{R: 40, G: 44, B: 50, A: 180},
		MajorColor: color.RGBA{R: 62, G: 68, B: 77, A: 220},
		AxisXColor: AxisColorX,
		AxisYColor: AxisColorY,
	}
}

// DaylightGridConfig returns a calibrated 1 m / 5 m Technical Daylight vellum ground grid.
func DaylightGridConfig() GridConfig {
	return GridConfig{
		HalfExtent: 20.0,
		MinorStep:  1.0,
		MajorEvery: 5,
		MinorColor: color.RGBA{R: 186, G: 182, B: 172, A: 195},
		MajorColor: color.RGBA{R: 138, G: 133, B: 123, A: 230},
		AxisXColor: color.RGBA{R: 201, G: 42, B: 42, A: 255},
		AxisYColor: color.RGBA{R: 22, G: 163, B: 74, A: 255},
	}
}

// AdaptiveGridConfig returns a camera-distance-scaled (1 cm to 10 m decade steps)
// and theme-aware ground grid configuration.
func AdaptiveGridConfig(camDistance float64, dark bool) GridConfig {
	cfg := DaylightGridConfig()
	if dark {
		cfg = DefaultGridConfig()
	}
	if !(camDistance > 0) || math.IsNaN(camDistance) || math.IsInf(camDistance, 0) {
		camDistance = 14.0
	}
	switch {
	case camDistance < 0.5:
		cfg.MinorStep = 0.01
		cfg.MajorEvery = 10
		cfg.HalfExtent = 0.5
	case camDistance < 5.0:
		cfg.MinorStep = 0.1
		cfg.MajorEvery = 10
		cfg.HalfExtent = 5.0
	case camDistance < 50.0:
		cfg.MinorStep = 1.0
		cfg.MajorEvery = 5
		cfg.HalfExtent = 25.0
	default:
		cfg.MinorStep = 10.0
		cfg.MajorEvery = 5
		cfg.HalfExtent = 250.0
	}
	return cfg
}

// BuildAdaptiveGrid generates a camera-distance-adaptive, theme-aware XY ground grid
// centered at origin.
func BuildAdaptiveGrid(origin math3d.Vec3, camDistance float64, dark bool) []LineSegment {
	cfg := AdaptiveGridConfig(camDistance, dark)
	cfg.Origin = origin
	return BuildCalibratedGrid(cfg)
}

// BuildCalibratedGrid generates deterministic XY ground-plane grid lines centered at cfg.Origin.
func BuildCalibratedGrid(cfg GridConfig) []LineSegment {
	if cfg.HalfExtent <= 0 || math.IsNaN(cfg.HalfExtent) {
		cfg.HalfExtent = 20.0
	}
	if cfg.MinorStep <= 0 || math.IsNaN(cfg.MinorStep) {
		cfg.MinorStep = 1.0
	}
	if cfg.MajorEvery <= 0 {
		cfg.MajorEvery = 5
	}

	steps := int(math.Floor(cfg.HalfExtent / cfg.MinorStep))
	if steps < 1 {
		steps = 1
	}
	if steps > 200 {
		steps = 200
	}
	extent := float64(steps) * cfg.MinorStep
	ox, oy, oz := cfg.Origin.X, cfg.Origin.Y, cfg.Origin.Z

	out := make([]LineSegment, 0, (2*steps+1)*2)
	for i := -steps; i <= steps; i++ {
		off := float64(i) * cfg.MinorStep
		major := i%cfg.MajorEvery == 0

		// Line parallel to X (at Y = oy + off).
		colX := cfg.MinorColor
		if i == 0 {
			colX = cfg.AxisXColor
		} else if major {
			colX = cfg.MajorColor
		}
		out = append(out, LineSegment{
			A:     math3d.Vec3{X: ox - extent, Y: oy + off, Z: oz},
			B:     math3d.Vec3{X: ox + extent, Y: oy + off, Z: oz},
			Color: colX,
			Major: major || i == 0,
		})

		// Line parallel to Y (at X = ox + off).
		colY := cfg.MinorColor
		if i == 0 {
			colY = cfg.AxisYColor
		} else if major {
			colY = cfg.MajorColor
		}
		out = append(out, LineSegment{
			A:     math3d.Vec3{X: ox + off, Y: oy - extent, Z: oz},
			B:     math3d.Vec3{X: ox + off, Y: oy + extent, Z: oz},
			Color: colY,
			Major: major || i == 0,
		})
	}
	return out
}

// BuildBBoxWireframe returns the 12 wireframe edges of bb.
func BuildBBoxWireframe(bb math3d.BBox3, col color.RGBA) []LineSegment {
	if bb.IsEmpty() {
		return nil
	}
	c := [8]math3d.Vec3{
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Max.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Max.Z},
	}
	edges := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	out := make([]LineSegment, 12)
	for i, e := range edges {
		out[i] = LineSegment{A: c[e[0]], B: c[e[1]], Color: col, Major: true}
	}
	return out
}

// BuildSectionPlaneWireframe constructs an oriented cutaway/section-plane boundary
// frame and interior cross-grid lines orthogonal to normal centered at origin.
func BuildSectionPlaneWireframe(origin, normal math3d.Vec3, halfSize float64, divisions int, col color.RGBA) []LineSegment {
	if normal.NormSq() < 1e-12 || halfSize <= 0 {
		return nil
	}
	if divisions < 2 {
		divisions = 4
	}
	u, v := orthoBasis(normal)
	out := make([]LineSegment, 0, (divisions+1)*2)
	for i := 0; i <= divisions; i++ {
		t := -halfSize + (2.0*halfSize)*float64(i)/float64(divisions)
		isBorder := i == 0 || i == divisions
		out = append(out,
			LineSegment{
				A:     origin.Add(u.Scale(-halfSize)).Add(v.Scale(t)),
				B:     origin.Add(u.Scale(halfSize)).Add(v.Scale(t)),
				Color: col,
				Major: isBorder,
			},
			LineSegment{
				A:     origin.Add(u.Scale(t)).Add(v.Scale(-halfSize)),
				B:     origin.Add(u.Scale(t)).Add(v.Scale(halfSize)),
				Color: col,
				Major: isBorder,
			},
		)
	}
	return out
}
