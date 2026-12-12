package livery

import (
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const defaultDecalRes = 128

// SampleLiveryAt evaluates the exterior material, procedural skin pattern
// (carbon weave, aircraft panel seams, metallic grain), and planar-projected
// decals / custom PNG logos at a 3D CAD surface point.
func SampleLiveryAt(
	liv *LiverySpec,
	compName string,
	posCAD, normalCAD math3d.Vec3,
	bbox math3d.BBox3,
) (albedo color.RGBA, metallic, roughness float32, decalHit bool) {
	mat := ResolveMaterial(liv, compName, posCAD, normalCAD, bbox)
	r := float64(mat.Albedo.R)
	g := float64(mat.Albedo.G)
	b := float64(mat.Albedo.B)
	metallic = mat.Metallic
	roughness = mat.Roughness

	// 1. Apply procedural micro-surface pattern in CAD meter coordinates.
	mod := evaluatePattern(mat.Pattern, posCAD)
	r = clampF(r*mod, 0, 255)
	g = clampF(g*mod, 0, 255)
	b = clampF(b*mod, 0, 255)

	// 2. Evaluate planar-projected decals & custom PNG logos.
	if liv != nil && len(liv.Decals) > 0 {
		for _, d := range liv.Decals {
			u, v, ok := projectPointToDecal(d, compName, posCAD, normalCAD, bbox)
			if !ok {
				continue
			}
			bmp, err := rasterizeCached(d, defaultDecalRes)
			if err != nil || bmp == nil {
				continue
			}
			dr, dg, db, da := sampleRGBABilinear(bmp, u, v)
			op := float64(d.Opacity)
			if op <= 0 {
				op = 1.0
			}
			alpha := clampF(da*op, 0, 1)
			if alpha <= 0.04 {
				continue
			}
			inv := 1.0 - alpha
			r = dr*255.0*alpha + r*inv
			g = dg*255.0*alpha + g*inv
			b = db*255.0*alpha + b*inv
			// Painted/decal markings are slightly less metallic than bare skin.
			metallic = metallic*float32(inv) + 0.12*float32(alpha)
			roughness = roughness*float32(inv) + 0.42*float32(alpha)
			decalHit = true
		}
	}

	albedo = color.RGBA{
		R: clampU8(r),
		G: clampU8(g),
		B: clampU8(b),
		A: 255,
	}
	return albedo, metallic, roughness, decalHit
}

func evaluatePattern(pat materials.PatternKind, p math3d.Vec3) float64 {
	switch pat {
	case materials.PatternCarbonWeave:
		// 2x2 twill carbon fiber weave at ~6 cm visual scale so it reads cleanly in 3D viewports.
		fx := p.X * 28.0
		fy := (p.Y + p.Z) * 28.0
		ix := int(math.Floor(fx))
		iy := int(math.Floor(fy))
		twill := (ix + iy) & 3
		if twill < 2 {
			return 0.90 + 0.08*math.Sin(fx*math.Pi)
		}
		return 1.04 + 0.06*math.Cos(fy*math.Pi)

	case materials.PatternPanelLines:
		// Aerospace skin panel seams every 1.4m FS and 0.9m BL/WL + subtle per-panel tone shift.
		const sx, sy = 1.4, 0.9
		ux := modPos(p.X, sx)
		uy := modPos(p.Y+p.Z*0.5, sy)
		if ux < 0.022 || uy < 0.018 {
			return 0.78
		}
		px := math.Floor(p.X / sx)
		py := math.Floor((p.Y + p.Z*0.5) / sy)
		hash := math.Sin(px*12.9898+py*78.233) * 43758.5453
		frac := hash - math.Floor(hash)
		return 0.965 + 0.07*frac

	case materials.PatternMetallicSheen:
		// Fine anisotropic brushed-metal grain along longitudinal airflow axis (+X).
		grain := math.Sin(p.Y*95.0+p.Z*85.0)*0.035 + math.Cos(p.X*6.0)*0.025
		return 1.0 + grain

	default:
		return 1.0
	}
}

func modPos(a, b float64) float64 {
	m := math.Mod(a, b)
	if m < 0 {
		m += b
	}
	return m
}

func projectPointToDecal(
	d DecalSpec,
	compName string,
	posCAD, normalCAD math3d.Vec3,
	bbox math3d.BBox3,
) (u, v float64, ok bool) {
	w := d.SizeM[0]
	h := d.SizeM[1]
	if w <= 1e-4 || h <= 1e-4 {
		return 0, 0, false
	}

	role := NormalizeComponentRole(compName)
	surf := strings.ToLower(strings.TrimSpace(d.Surface))

	var du, dv float64
	switch surf {
	case SurfaceFuselageSide:
		if role != "fuselage" && role != "aft_deck" && role != "radome" && role != "canopy" && compName != "" {
			return 0, 0, false
		}
		if math.Abs(normalCAD.Y) < 0.22 {
			return 0, 0, false
		}
		if !d.MirrorLR {
			if d.AnchorCAD.Y >= 0 && normalCAD.Y < 0 {
				return 0, 0, false
			}
			if d.AnchorCAD.Y < 0 && normalCAD.Y > 0 {
				return 0, 0, false
			}
		}
		dx := posCAD.X - d.AnchorCAD.X
		if normalCAD.Y > 0 {
			// Looking at starboard side from +Y: -X is left-to-right
			du = -dx
		} else {
			// Looking at port side from -Y: +X is left-to-right
			du = dx
		}
		dv = -(posCAD.Z - d.AnchorCAD.Z)

	case SurfaceTailFin:
		isTailComp := role == "vstab"
		if !isTailComp && !bbox.IsEmpty() {
			acLen := bbox.Max.X - bbox.Min.X
			acH := bbox.Max.Z - bbox.Min.Z
			if acLen > 1e-3 && acH > 1e-3 {
				xFrac := (posCAD.X - bbox.Min.X) / acLen
				zFrac := (posCAD.Z - bbox.Min.Z) / acH
				if xFrac > 0.60 && zFrac > 0.45 {
					isTailComp = true
				}
			}
		}
		if !isTailComp {
			return 0, 0, false
		}
		if math.Abs(normalCAD.Y) < 0.20 {
			return 0, 0, false
		}
		if !d.MirrorLR {
			if d.AnchorCAD.Y >= 0 && normalCAD.Y < 0 {
				return 0, 0, false
			}
			if d.AnchorCAD.Y < 0 && normalCAD.Y > 0 {
				return 0, 0, false
			}
		}
		dx := posCAD.X - d.AnchorCAD.X
		if normalCAD.Y > 0 {
			du = -dx
		} else {
			du = dx
		}
		dv = -(posCAD.Z - d.AnchorCAD.Z)

	case SurfaceWingUpper:
		if normalCAD.Z < 0.30 {
			return 0, 0, false
		}
		if role != "main_wing" && role != "lerx" && role != "hstab" && compName != "" {
			return 0, 0, false
		}
		targetY := d.AnchorCAD.Y
		if d.MirrorLR && posCAD.Y < 0 {
			targetY = -math.Abs(d.AnchorCAD.Y)
		} else if d.MirrorLR && posCAD.Y >= 0 {
			targetY = math.Abs(d.AnchorCAD.Y)
		}
		du = posCAD.Y - targetY
		if d.MirrorLR && posCAD.Y < 0 {
			du = -du
		}
		dv = posCAD.X - d.AnchorCAD.X

	case SurfaceWingLower:
		if normalCAD.Z > -0.30 {
			return 0, 0, false
		}
		if role != "main_wing" && role != "lerx" && role != "hstab" && compName != "" {
			return 0, 0, false
		}
		targetY := d.AnchorCAD.Y
		if d.MirrorLR && posCAD.Y < 0 {
			targetY = -math.Abs(d.AnchorCAD.Y)
		} else if d.MirrorLR && posCAD.Y >= 0 {
			targetY = math.Abs(d.AnchorCAD.Y)
		}
		du = posCAD.Y - targetY
		if d.MirrorLR && posCAD.Y < 0 {
			du = -du
		}
		dv = posCAD.X - d.AnchorCAD.X

	default:
		return 0, 0, false
	}

	if d.RotationDeg != 0 {
		rad := d.RotationDeg * math.Pi / 180.0
		c, s := math.Cos(rad), math.Sin(rad)
		ru := du*c - dv*s
		rv := du*s + dv*c
		du, dv = ru, rv
	}

	u = du/w + 0.5
	v = dv/h + 0.5
	if u < 0 || u > 1 || v < 0 || v > 1 {
		return 0, 0, false
	}
	return u, v, true
}

func sampleRGBABilinear(img *image.RGBA, u, v float64) (r, g, b, a float64) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	fx := clampF(u*float64(w)-0.5, 0, float64(w-1))
	fy := clampF(v*float64(h)-0.5, 0, float64(h-1))
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := min(x0+1, w-1)
	y1 := min(y0+1, h-1)
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	c00 := img.RGBAAt(x0, y0)
	c10 := img.RGBAAt(x1, y0)
	c01 := img.RGBAAt(x0, y1)
	c11 := img.RGBAAt(x1, y1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	// Image.RGBA stores premultiplied RGB; unpremultiply after filtering.
	pr := (float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11) / 255.0
	pg := (float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11) / 255.0
	pb := (float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11) / 255.0
	a = (float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11) / 255.0
	if a > 1e-4 {
		r = clampF(pr/a, 0, 1)
		g = clampF(pg/a, 0, 1)
		b = clampF(pb/a, 0, 1)
	}
	return r, g, b, a
}
