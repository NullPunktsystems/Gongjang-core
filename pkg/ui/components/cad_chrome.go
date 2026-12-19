package components

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// CADSurfaceOpts configures a sharp Industrial CAD chrome surface (2-3dp
// chamfered corners, 1px HairlinePx perimeter border, optional smoked
// translucent viewport backdrop, and optional 2px top/bottom active indicator).
type CADSurfaceOpts struct {
	Radius           unit.Dp                    // Defaults to th.RadiusCADPanel (3dp) when <= 0
	Elevated         bool                       // Uses elevated panel fill instead of base panel fill
	Translucent      bool                       // Uses smoked translucent fill + optional backdrop over 3D canvas
	UseStyle         bool                       // Use explicit Santokki Liquid Glass optical StylePreset
	Style            GlassStyle                 // Optical style preset (Clear, Frosted, DarkObsidian, ...)
	FillOverride     color.NRGBA                // Optional explicit fill color when A > 0
	BorderColor      color.NRGBA                // Optional hairline border override (defaults to BorderSubtle / BorderStrong on hover)
	NoBorder         bool                       // Suppress 1px HairlinePx perimeter border
	NoShadow         bool                       // Suppress crisp elevation shadow
	Hovered          bool                       // Subtle surface + border lift
	IndicatorTop     bool                       // Draw crisp 2px active indicator bar along the top edge
	IndicatorBottom  bool                       // Draw crisp 2px active indicator bar along the bottom edge
	IndicatorColor   color.NRGBA                // Optional indicator color override (defaults to th.Pal.AccentPrimary)
	Padding          layout.Inset               // Optional inner padding
	BackdropOp       paint.ImageOp              // Optional pre-blurred viewport backdrop ImageOp
	BackdropImg      *image.RGBA                // Optional frosted viewport RGBA
	SharpBackdropImg *image.RGBA                // Optional crisp viewport RGBA
	ExternalBackdrop *paint.ExternalImageHandle // Optional zero-copy GPU texture handle
	BackdropVersion  uint64                     // Monotonic backdrop version for zero-alloc cache reuse
	BackdropFullSize image.Point                // Full viewport pixel size
	BackdropOffset   image.Point                // Top-left offset inside the viewport
}

// CADSurface renders a sharp Industrial CAD container with 2-3dp chamfered
// corners, 1px HairlinePx perimeter border, optional smoked translucent
// viewport backdrop, and optional 2px top/bottom AccentPrimary indicator bar.
// Zero idle redraws.
func CADSurface(gtx layout.Context, th *theme.Theme, opts CADSurfaceOpts, body layout.Widget) layout.Dimensions {
	if th == nil {
		if body == nil {
			return opts.Padding.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Min}
			})
		}
		return opts.Padding.Layout(gtx, body)
	}

	radDp := opts.Radius
	if radDp <= 0 {
		radDp = th.RadiusCADPanel
		if radDp <= 0 {
			radDp = unit.Dp(16)
		}
	}

	glassOpts := GlassOpts{
		Radius:           radDp,
		Elevated:         opts.Elevated,
		Clear:            opts.Translucent,
		UseStyle:         opts.UseStyle,
		Style:            opts.Style,
		FillOverride:     opts.FillOverride,
		BackdropOp:       opts.BackdropOp,
		BackdropImg:      opts.BackdropImg,
		SharpBackdropImg: opts.SharpBackdropImg,
		ExternalBackdrop: opts.ExternalBackdrop,
		BackdropVersion:  opts.BackdropVersion,
		BackdropFullSize: opts.BackdropFullSize,
		BackdropOffset:   opts.BackdropOffset,
		Padding:          opts.Padding,
		NoShadow:         opts.NoShadow,
		Hovered:          opts.Hovered,
		NoBorder:         opts.NoBorder,
		BorderColor:      opts.BorderColor,
	}

	dims := GlassSurface(gtx, th, glassOpts, body)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return dims
	}
	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	indCol := opts.IndicatorColor
	if indCol.A == 0 {
		indCol = th.Pal.AccentPrimary
	}
	if opts.IndicatorTop {
		DrawCADIndicatorBar(gtx.Ops, gtx, th, rect, true, indCol)
	}
	if opts.IndicatorBottom {
		DrawCADIndicatorBar(gtx.Ops, gtx, th, rect, false, indCol)
	}
	return dims
}

// DrawCADBorder strokes a crisp 1-physical-pixel (HairlinePx) perimeter border
// around rect with the given chamfered corner radius.
func DrawCADBorder(ops *op.Ops, gtx layout.Context, th *theme.Theme, rect image.Rectangle, radius int, col color.NRGBA) {
	if ops == nil || th == nil || rect.Empty() || col.A == 0 {
		return
	}
	bw := float32(th.HairlinePx(gtx.Metric))
	rr := clip.UniformRRect(rect, clampRadiusPx(radius, rect.Dx(), rect.Dy()))
	paint.FillShape(ops, col, clip.Stroke{
		Path:  rr.Path(ops),
		Width: bw,
	}.Op())
}

// DrawCADIndicatorBar paints a crisp 2px (IndicatorBarPx) horizontal active
// indicator bar along either the top or bottom edge of rect.
func DrawCADIndicatorBar(ops *op.Ops, gtx layout.Context, th *theme.Theme, rect image.Rectangle, top bool, col color.NRGBA) {
	if ops == nil || th == nil || rect.Dx() < 2 || rect.Dy() < 2 {
		return
	}
	if col.A == 0 {
		col = th.Pal.AccentPrimary
	}
	if col.A == 0 {
		return
	}
	barH := min(th.IndicatorBarPx(gtx.Metric), rect.Dy())
	var bar image.Rectangle
	if top {
		bar = image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+barH)
	} else {
		bar = image.Rect(rect.Min.X, rect.Max.Y-barH, rect.Max.X, rect.Max.Y)
	}
	paint.FillShape(ops, col, clip.Rect(bar).Op())
}

func cadBorderColor(th *theme.Theme, override color.NRGBA, hovered bool) color.NRGBA {
	if override.A > 0 {
		return override
	}
	if hovered && th.Pal.BorderStrong.A > 0 {
		return th.Pal.BorderStrong
	}
	return th.Pal.BorderSubtle
}
