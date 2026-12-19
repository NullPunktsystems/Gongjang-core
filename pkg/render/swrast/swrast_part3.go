package swrast

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image/color"
	"math"
	"strings"
)

func fastInvSqrt32(x float32) float32 {
	xhalf := 0.5 * x
	y := math.Float32frombits(0x5f375a86 - (math.Float32bits(x) >> 1))
	return y * (1.5 - xhalf*y*y)
}

func shadeMatteFlatBase(tr *projTri) (r, g, b float32, packed uint32) {
	nx, ny, nz := tr.n0x, tr.n0y, tr.n0z
	nLenSq := nx*nx + ny*ny + nz*nz
	if nLenSq > 1e-12 {
		invN := fastInvSqrt32(nLenSq)
		nx, ny, nz = nx*invN, ny*invN, nz*invN
	} else {
		nx, ny, nz = 0, 0, 1
	}

	const (
		lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
		lx1, ly1, lz1 float32 = 0.7171, -0.5976, -0.3586
		lx2, ly2, lz2 float32 = 0.3536, 0.3536, 0.8660
	)

	ndotv := nx*tr.vx + ny*tr.vy + nz*tr.vz
	if ndotv < 0 {
		nx, ny, nz = -nx, -ny, -nz
		ndotv = -ndotv
	}
	if ndotv > 1 {
		ndotv = 1
	}

	diff0 := max32(0, nx*lx0+ny*ly0+nz*lz0)
	diff1 := max32(0, nx*lx1+ny*ly1+nz*lz1)
	diff2 := max32(0, nx*lx2+ny*ly2+nz*lz2)
	hemi := 0.5 + 0.5*nz

	ndoth := max32(0, nx*tr.hx+ny*tr.hy+nz*tr.hz)
	var spec float32
	if ndoth > 0.70 {
		s2 := ndoth * ndoth
		s4 := s2 * s2
		s8 := s4 * s4
		s16 := s8 * s8
		spec = s16 * s16 * s4
	}
	oneMinusV := 1.0 - ndotv
	rim := oneMinusV * oneMinusV * oneMinusV

	studioShade := 0.26 + 0.18*hemi + 0.52*diff0 + 0.16*diff1 + 0.10*diff2
	if studioShade > 1 {
		studioShade = 1
	}
	specMul := float32(1.0)
	if tr.specBoost > 0 {
		specMul = tr.specBoost
	}
	rimR, rimG, rimB := float32(42), float32(46), float32(54)
	if tr.rimStrength > 0 {
		rimR = tr.rimR * tr.rimStrength
		rimG = tr.rimG * tr.rimStrength
		rimB = tr.rimB * tr.rimStrength
	}
	r = min(max(tr.baseR*studioShade+94*specMul*spec+rimR*rim, 0), 255)
	g = min(max(tr.baseG*studioShade+96*specMul*spec+rimG*rim, 0), 255)
	b = min(max(tr.baseB*studioShade+100*specMul*spec+rimB*rim, 0), 255)
	ri := uint32(int32(r + 0.5))
	gi := uint32(int32(g + 0.5))
	bi := uint32(int32(b + 0.5))
	return r, g, b, ri | (gi << 8) | (bi << 16) | 0xFF000000
}

func shadeMatteFastPacked(tr *projTri, w0, w1, w2 float32) uint32 {
	nx := w0*tr.n0x + w1*tr.n1x + w2*tr.n2x
	ny := w0*tr.n0y + w1*tr.n1y + w2*tr.n2y
	nz := w0*tr.n0z + w1*tr.n1z + w2*tr.n2z
	nLenSq := nx*nx + ny*ny + nz*nz
	if nLenSq > 1e-12 {
		invN := fastInvSqrt32(nLenSq)
		nx, ny, nz = nx*invN, ny*invN, nz*invN
	} else {
		nx, ny, nz = 0, 0, 1
	}

	const (
		lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
		lx1, ly1, lz1 float32 = 0.7171, -0.5976, -0.3586
		lx2, ly2, lz2 float32 = 0.3536, 0.3536, 0.8660
	)

	ndotv := nx*tr.vx + ny*tr.vy + nz*tr.vz
	if ndotv < 0 {
		nx, ny, nz = -nx, -ny, -nz
		ndotv = -ndotv
	}
	if ndotv > 1 {
		ndotv = 1
	}

	diff0 := max32(0, nx*lx0+ny*ly0+nz*lz0)
	diff1 := max32(0, nx*lx1+ny*ly1+nz*lz1)
	diff2 := max32(0, nx*lx2+ny*ly2+nz*lz2)
	hemi := 0.5 + 0.5*nz

	ndoth := max32(0, nx*tr.hx+ny*tr.hy+nz*tr.hz)
	var spec float32
	if ndoth > 0.70 {
		s2 := ndoth * ndoth
		s4 := s2 * s2
		s8 := s4 * s4
		s16 := s8 * s8
		spec = s16 * s16 * s4
	}
	oneMinusV := 1.0 - ndotv
	rim := oneMinusV * oneMinusV * oneMinusV

	studioShade := 0.26 + 0.18*hemi + 0.52*diff0 + 0.16*diff1 + 0.10*diff2
	if studioShade > 1 {
		studioShade = 1
	}
	specMul := float32(1.0)
	if tr.specBoost > 0 {
		specMul = tr.specBoost
	}
	rimR, rimG, rimB := float32(42), float32(46), float32(54)
	if tr.rimStrength > 0 {
		rimR = tr.rimR * tr.rimStrength
		rimG = tr.rimG * tr.rimStrength
		rimB = tr.rimB * tr.rimStrength
	}
	r := tr.baseR*studioShade + 94*specMul*spec + rimR*rim
	g := tr.baseG*studioShade + 96*specMul*spec + rimG*rim
	b := tr.baseB*studioShade + 100*specMul*spec + rimB*rim

	if tr.wireframe {
		edgeMin := w0
		if w1 < edgeMin {
			edgeMin = w1
		}
		if w2 < edgeMin {
			edgeMin = w2
		}
		if edgeMin < 0.042 {
			wt := (0.042 - edgeMin) * (1.0 / 0.022)
			if wt > 1 {
				wt = 1
			}
			invW := 1.0 - wt
			r = float32(tr.wireColor.R)*wt + min(max(r, 0), 255)*invW
			g = float32(tr.wireColor.G)*wt + min(max(g, 0), 255)*invW
			b = float32(tr.wireColor.B)*wt + min(max(b, 0), 255)*invW
		}
	}
	ri := uint32(int32(min(max(r, 0), 255) + 0.5))
	gi := uint32(int32(min(max(g, 0), 255) + 0.5))
	bi := uint32(int32(min(max(b, 0), 255) + 0.5))
	return ri | (gi << 8) | (bi << 16) | 0xFF000000
}

func shadeSmoothPixel(tr *projTri, w0, w1, w2 float32, sctx shadeRenderCtx) (color.RGBA, bool) {
	// Perspective-correct barycentric weights for warp-free normal, scalar & decal interpolation.
	pw0 := w0 * tr.invW0
	pw1 := w1 * tr.invW1
	pw2 := w2 * tr.invW2
	pSum := pw0 + pw1 + pw2
	var bw0, bw1, bw2 float32
	if pSum > 1e-9 {
		invSum := 1.0 / pSum
		bw0, bw1, bw2 = pw0*invSum, pw1*invSum, pw2*invSum
	} else {
		bw0, bw1, bw2 = w0, w1, w2
	}

	// Interpolate 3D CAD world position
	px := bw0*tr.p0x + bw1*tr.p1x + bw2*tr.p2x
	py := bw0*tr.p0y + bw1*tr.p1y + bw2*tr.p2y
	pz := bw0*tr.p0z + bw1*tr.p1z + bw2*tr.p2z

	// Interpolate smooth vertex normal and re-normalize per pixel (true Phong shading)
	nx := bw0*tr.n0x + bw1*tr.n1x + bw2*tr.n2x
	ny := bw0*tr.n0y + bw1*tr.n1y + bw2*tr.n2y
	nz := bw0*tr.n0z + bw1*tr.n1z + bw2*tr.n2z
	nLen := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
	if nLen > 1e-6 {
		invN := 1.0 / nLen
		nx, ny, nz = nx*invN, ny*invN, nz*invN
	} else {
		nx, ny, nz = 0, 0, 1
	}

	// Per-pixel view direction toward camera eye
	vx, vy, vz := sctx.eyeX-px, sctx.eyeY-py, sctx.eyeZ-pz
	vLen := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))
	if vLen > 1e-6 {
		invV := 1.0 / vLen
		vx, vy, vz = vx*invV, vy*invV, vz*invV
	} else {
		vx, vy, vz = 0, 0, 1
	}
	ndotv := nx*vx + ny*vy + nz*vz
	if ndotv < 0 {
		nx, ny, nz = -nx, -ny, -nz
		ndotv = -ndotv
	}
	ndotv = clamp01(ndotv)

	// Studio 3-point lighting: bright overhead-front key, soft neutral fill, crisp top-back rim
	const (
		lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
		lx1, ly1, lz1 float32 = 0.7171, -0.5976, -0.3586
		lx2, ly2, lz2 float32 = 0.3536, 0.3536, 0.8660
	)
	diff0 := max32(0, nx*lx0+ny*ly0+nz*lz0)
	diff1 := max32(0, nx*lx1+ny*ly1+nz*lz1)
	diff2 := max32(0, nx*lx2+ny*ly2+nz*lz2)
	hemi := 0.5 + 0.5*nz

	// Halfway vector for Blinn-Phong key specular
	hx, hy, hz := lx0+vx, ly0+vy, lz0+vz
	hLen := float32(math.Sqrt(float64(hx*hx + hy*hy + hz*hz)))
	var ndoth float32
	if hLen > 1e-6 {
		ndoth = max32(0, (nx*hx+ny*hy+nz*hz)/hLen)
	}

	// Case 1: Full PBR Materials + Livery + 3D UV-projected Decals/Logos
	if tr.useLivery && sctx.liv != nil {
		albedo, metallic, roughness, hit := livery.SampleLiveryAt(
			sctx.liv,
			tr.compName,
			math3d.Vec3{X: float64(px), Y: float64(py), Z: float64(pz)},
			math3d.Vec3{X: float64(nx), Y: float64(ny), Z: float64(nz)},
			sctx.bbox,
		)
		rClamped := roughness
		if rClamped < 0.10 {
			rClamped = 0.10
		}
		if rClamped > 0.96 {
			rClamped = 0.96
		}
		smooth1 := 1.0 - rClamped
		metalFactor := smoothstep32(0.18, 0.75, metallic)
		kd := 1.0 - 0.65*metalFactor
		diffTerm := clamp01(0.22+0.14*hemi+0.46*diff0+0.14*diff1+0.08*diff2+0.06*ndotv) * kd

		shininess := float64(16.0 + (128.0-16.0)*smooth1*smooth1)
		var spec float32
		if ndoth > 1e-4 {
			spec = float32(math.Pow(float64(ndoth), shininess))
		}
		dielecSpec := 0.06 + 0.16*smooth1
		metalSpec := 0.35 + 0.65*smooth1
		specStrength := dielecSpec*(1.0-metalFactor) + metalSpec*metalFactor

		ar, ag, ab := float32(albedo.R), float32(albedo.G), float32(albedo.B)
		if tr.failing {
			ar = ar*0.28 + 220.0*0.72
			ag = ag*0.28 + 38.0*0.72
			ab = ab*0.28 + 38.0*0.72
		}
		specR := 255.0*(1.0-metalFactor) + ar*metalFactor
		specG := 255.0*(1.0-metalFactor) + ag*metalFactor
		specB := 255.0*(1.0-metalFactor) + ab*metalFactor

		oneMinusV := 1.0 - ndotv
		fresnelPow := oneMinusV * oneMinusV * oneMinusV * oneMinusV * oneMinusV
		dielecFresnel := (0.04*(1.0-fresnelPow) + 0.22*fresnelPow) * smooth1 * (1.0 - metalFactor)

		// View-reflected studio sky/ground for metallic surfaces only
		rz := 2.0*ndotv*nz - vz
		reflHemi := clamp01(0.5 + 0.5*rz)
		envR := 0.16*(1.0-reflHemi) + 0.52*reflHemi
		envG := 0.18*(1.0-reflHemi) + 0.56*reflHemi
		envB := 0.21*(1.0-reflHemi) + 0.62*reflHemi
		metalReflWeight := metalFactor * (0.24 + 0.52*smooth1)
		metalFresnel := (0.35 + 0.65*fresnelPow) * metalReflWeight

		nbR := 0.04 * hemi * (1.0 - metalFactor)
		nbG := 0.04 * hemi * (1.0 - metalFactor)
		nbB := 0.045 * hemi * (1.0 - metalFactor)
		outR := ar*(diffTerm+nbR) + specR*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envR*0.35+ar*envR*0.65)*metalFresnel
		outG := ag*(diffTerm+nbG) + specG*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envG*0.35+ag*envG*0.65)*metalFresnel
		outB := ab*(diffTerm+nbB) + specB*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envB*0.35+ab*envB*0.65)*metalFresnel
		if tr.failing {
			selRim := oneMinusV * oneMinusV * float32(math.Sqrt(float64(oneMinusV)))
			outR += tr.rimR * tr.rimStrength * selRim
			outG += tr.rimG * tr.rimStrength * selRim
			outB += tr.rimB * tr.rimStrength * selRim
		} else if tr.selected {
			tightRim := smoothstep32(0.68, 0.94, oneMinusV)
			om2 := oneMinusV * oneMinusV
			outerRim := om2 * om2 * oneMinusV
			selRim := clamp01(tightRim*0.85 + outerRim*0.65)
			outR = outR*(1.0-selRim*0.85) + tr.rimR*(selRim*0.85+tightRim*0.28)
			outG = outG*(1.0-selRim*0.85) + tr.rimG*(selRim*0.85+tightRim*0.28)
			outB = outB*(1.0-selRim*0.85) + tr.rimB*(selRim*0.85+tightRim*0.28)
		}
		return color.RGBA{
			R: clampU8f(outR),
			G: clampU8f(outG),
			B: clampU8f(outB),
			A: 255,
		}, hit
	}

	// Fast Blinn-Phong ndoth^36 specular + cubic Fresnel rim for Colormap & Matte CAD
	s2 := ndoth * ndoth
	s4 := s2 * s2
	s8 := s4 * s4
	s16 := s8 * s8
	spec := s16 * s16 * s4
	oneMinusV := 1.0 - ndotv
	rim := oneMinusV * oneMinusV * oneMinusV
	shade := clamp01(0.20 + 0.13*hemi + 0.54*diff0 + 0.16*diff1 + 0.12*diff2)

	// Case 2: Smooth continuous aerodynamic/RCS scalar colormap (Cp / RCS) x per-pixel Phong
	if tr.smoothScalar && sctx.lut != nil {
		sv := bw0*tr.s0 + bw1*tr.s1 + bw2*tr.s2
		raw := sctx.lut.Sample(sv)
		lit := 0.52 + 0.48*shade
		outR := float32(raw.R)*lit + 48*spec + 18*rim
		outG := float32(raw.G)*lit + 48*spec + 20*rim
		outB := float32(raw.B)*lit + 48*spec + 24*rim
		if tr.selected && tr.rimStrength > 0 {
			thinRim := smoothstep32(0.58, 0.92, oneMinusV) * 0.75
			outR = outR*(1.0-thinRim) + tr.rimR*thinRim
			outG = outG*(1.0-thinRim) + tr.rimG*thinRim
			outB = outB*(1.0-thinRim) + tr.rimB*thinRim
		}
		return color.RGBA{
			R: clampU8f(outR),
			G: clampU8f(outG),
			B: clampU8f(outB),
			A: 255,
		}, false
	}

	// Case 3: Photorealistic studio metallic specular CAD MatCap + role-aware moving-part Phong
	studioShade := clamp01(0.26 + 0.18*hemi + 0.52*diff0 + 0.16*diff1 + 0.10*diff2)
	specMul := float32(1.0)
	if tr.specBoost > 0 {
		specMul = tr.specBoost
	}
	rimR, rimG, rimB := float32(42), float32(46), float32(54)
	if tr.rimStrength > 0 {
		rimR = tr.rimR * tr.rimStrength
		rimG = tr.rimG * tr.rimStrength
		rimB = tr.rimB * tr.rimStrength
	}
	return color.RGBA{
		R: clampU8f(tr.baseR*studioShade + 94*specMul*spec + rimR*rim),
		G: clampU8f(tr.baseG*studioShade + 96*specMul*spec + rimG*rim),
		B: clampU8f(tr.baseB*studioShade + 100*specMul*spec + rimB*rim),
		A: 255,
	}, false
}

func isExternalHardwareRole(role string) bool {
	r := strings.ToLower(role)
	return strings.Contains(r, "hw_pylon") || strings.Contains(r, "external") ||
		strings.Contains(r, "hw_engine_nozzle") || strings.Contains(r, "hw_exhaust_shroud") ||
		strings.Contains(r, "hw_engine_prop") || strings.Contains(r, "hw_engine_spinner")
}

func movingPartStyle(role string, col color.RGBA, deflected bool) (rBase, gBase, bBase, alpha, specBoost, rimR, rimG, rimB, rimStrength float32) {
	r := strings.ToLower(role)
	alpha = 1.0
	specBoost = 1.0
	rBase, gBase, bBase = 166, 181, 198 // Default brushed aerospace alloy

	switch {
	// --- 3D Hardware & X-Ray Cutaway Industrial Color Coding ---
	case r == "hw_clash":
		// Crimson clash/protrusion alert (#E53E3E) with high rim glow
		rBase, gBase, bBase = 229, 62, 62
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 110, 110, 1.10
	case r == "hw_fuel_pipe":
		// Crisp golden-amber metallic fuel plumbing
		rBase, gBase, bBase = 232, 178, 52
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 255, 224, 120, 0.45
	case r == "hw_inlet_duct":
		// Cool dark titanium air intake duct
		rBase, gBase, bBase = 76, 94, 114
		specBoost = 1.40
		rimR, rimG, rimB, rimStrength = 132, 168, 206, 0.38
	case r == "hw_exhaust_shroud":
		// Heat-treated titanium exhaust shroud
		rBase, gBase, bBase = 58, 66, 77
		specBoost = 1.50
		rimR, rimG, rimB, rimStrength = 120, 155, 210, 0.35
	case r == "hw_engine":
		// Burnt orange propulsion core (#E07A2F)
		rBase, gBase, bBase = 224, 122, 47
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 168, 96, 0.45
	case r == "hw_duct":
		// Steel blue inlet/nozzle ducting (#5B87B8)
		rBase, gBase, bBase = 91, 135, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 140, 185, 232, 0.38
	case r == "hw_fuel":
		// Amber internal/external fuel tanks (#D4A72C)
		rBase, gBase, bBase = 212, 167, 44
		specBoost = 1.10
		rimR, rimG, rimB, rimStrength = 248, 212, 104, 0.35
	case r == "hw_avionics":
		// Cyan radar/avionics/ECS racks (#2EA8B8)
		rBase, gBase, bBase = 46, 168, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 104, 224, 240, 0.42
	case r == "hw_cockpit":
		// Emerald pressurized cockpit & ejection seat (#3C9A6E)
		rBase, gBase, bBase = 60, 154, 110
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 112, 218, 168, 0.40
	case r == "hw_weapons":
		// Violet internal weapons bay (#8B6CE8)
		rBase, gBase, bBase = 139, 108, 232
		specBoost = 1.20
		rimR, rimG, rimB, rimStrength = 188, 164, 255, 0.42
	case r == "hw_gear":
		// Silver landing gear bay (#B8C2CC)
		rBase, gBase, bBase = 184, 194, 204
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 224, 234, 244, 0.35
	case r == "hw_pylon":
		// Slate external underwing pylons & stores (#7A8696)
		rBase, gBase, bBase = 122, 134, 150
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 172, 186, 204, 0.32

	// --- Articulated Control Surfaces & Exterior Sub-Assemblies ---
	case strings.Contains(r, "tire") || strings.Contains(r, "wheel"):
		// Dark vulcanized rubber tire (#1E242B)
		rBase, gBase, bBase = 30, 36, 43
		specBoost = 0.25
		rimR, rimG, rimB, rimStrength = 55, 65, 78, 0.22
	case strings.Contains(r, "canopy") || strings.Contains(r, "glass") || strings.Contains(r, "cockpit"):
		// Translucent golden-tinted radar-absorbent canopy (#D4A73A)
		rBase, gBase, bBase = 212, 167, 58
		alpha = 0.58
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 250, 215, 110, 0.55
	case strings.Contains(r, "nozzle") || strings.Contains(r, "tvc") || strings.Contains(r, "exhaust") || strings.Contains(r, "petal"):
		// Dark heat-treated titanium TVC nozzle petals
		rBase, gBase, bBase = 58, 66, 77
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 120, 155, 210, 0.35
	case strings.Contains(r, "strut") || strings.Contains(r, "oleo") || strings.Contains(r, "gear"):
		// Chrome/steel landing gear strut (#C8D4E0)
		rBase, gBase, bBase = 200, 212, 224
		specBoost = 1.65
		rimR, rimG, rimB, rimStrength = 220, 235, 250, 0.30
	case strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") || strings.Contains(r, "bay") || strings.Contains(r, "door"):
		rBase, gBase, bBase = 150, 168, 188
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 245, 158, 11, 0.65 // Amber deflection rim accent
		}
	case strings.Contains(r, "flap") || strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") || strings.Contains(r, "canard") || strings.Contains(r, "slat"):
		rBase, gBase, bBase = 158, 176, 196
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.65 // Cyan deflection rim accent
		}
	default:
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.55
		}
	}

	if col.A > 0 {
		rBase, gBase, bBase = float32(col.R), float32(col.G), float32(col.B)
		if col.A < 255 {
			alpha = float32(col.A) / 255.0
		}
	}
	return
}

func projectMovingPart(
	dst []projTri,
	mp scene.MovingPartMesh,
	sc *scene.Scene,
	vp camera.Mat4,
	w, h int,
	opts Options,
	forceOpaque bool,
) []projTri {
	m := mp.Mesh
	if m == nil || m.TriangleCount() == 0 {
		return dst
	}
	rStyle, gStyle, bStyle, alpha, specBoost, rimR, rimG, rimB, rimStrength := movingPartStyle(mp.Role, mp.Color, mp.Deflected)

	eye := opts.Camera.Eye()
	eyeX, eyeY, eyeZ := float32(eye.X), float32(eye.Y), float32(eye.Z)
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	wire := opts.Shading == ShadingWireframeHLR
	wireCol := color.RGBA{R: 35, G: 44, B: 56, A: 255}
	if opts.DarkTheme {
		wireCol = color.RGBA{R: 165, G: 185, B: 210, A: 255}
	}
	if forceOpaque {
		alpha = 1.0
		wire = false
	} else if opts.Shading == ShadingXRay {
		if alpha > 0.24 {
			alpha = 0.24
		}
		wire = false
	}

	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3
	for t := 0; t < nTris; t++ {
		vi0 := m.Indices[t*3]
		vi1 := m.Indices[t*3+1]
		vi2 := m.Indices[t*3+2]
		if int(vi0) >= nVerts || int(vi1) >= nVerts || int(vi2) >= nVerts {
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]

		var hasClip bool
		var clip0, clip1, clip2 float32
		if opts.SlicePlane != nil {
			pl := *opts.SlicePlane
			clip0 = pl[0]*p0x + pl[1]*p0y + pl[2]*p0z + pl[3]
			clip1 = pl[0]*p1x + pl[1]*p1y + pl[2]*p1z + pl[3]
			clip2 = pl[0]*p2x + pl[1]*p2y + pl[2]*p2z + pl[3]
			if clip0 < 0 && clip1 < 0 && clip2 < 0 {
				continue
			}
			hasClip = clip0 < 0 || clip1 < 0 || clip2 < 0
		}

		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if c0w <= 1e-4 || c1w <= 1e-4 || c2w <= 1e-4 {
			continue
		}

		sx0, sy0, sz0 := (c0x/c0w+1.0)*halfW, (1.0-c0y/c0w)*halfH, c0z/c0w
		sx1, sy1, sz1 := (c1x/c1w+1.0)*halfW, (1.0-c1y/c1w)*halfH, c1z/c1w
		sx2, sy2, sz2 := (c2x/c2w+1.0)*halfW, (1.0-c2y/c2w)*halfH, c2z/c2w

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			continue
		}

		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		fnx := e1y*e2z - e1z*e2y
		fny := e1z*e2x - e1x*e2z
		fnz := e1x*e2y - e1y*e2x
		fnLen := float32(math.Sqrt(float64(fnx*fnx + fny*fny + fnz*fnz)))
		if fnLen > 1e-6 {
			invFN := 1.0 / fnLen
			fnx, fny, fnz = fnx*invFN, fny*invFN, fnz*invFN
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

		vx := eyeX - (p0x+p1x+p2x)*(1.0/3.0)
		vy := eyeY - (p0y+p1y+p2y)*(1.0/3.0)
		vz := eyeZ - (p0z+p1z+p2z)*(1.0/3.0)
		if fnx*vx+fny*vy+fnz*vz < 0 {
			fnx, fny, fnz = -fnx, -fny, -fnz
		}

		resolveN := func(vi uint32) (float32, float32, float32) {
			if int(vi*3+2) >= len(m.Normals) {
				return fnx, fny, fnz
			}
			vnx, vny, vnz := m.Normals[vi*3], m.Normals[vi*3+1], m.Normals[vi*3+2]
			vl := float32(math.Sqrt(float64(vnx*vnx + vny*vny + vnz*vnz)))
			if vl <= 1e-6 {
				return fnx, fny, fnz
			}
			inv := 1.0 / vl
			vnx, vny, vnz = vnx*inv, vny*inv, vnz*inv
			dot := vnx*fnx + vny*fny + vnz*fnz
			if dot < 0 {
				vnx, vny, vnz = -vnx, -vny, -vnz
				dot = -dot
			}
			if dot < 0.74314 {
				return fnx, fny, fnz
			}
			return vnx, vny, vnz
		}
		n0x, n0y, n0z := resolveN(vi0)
		n1x, n1y, n1z := resolveN(vi1)
		n2x, n2y, n2z := resolveN(vi2)

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		rB, gB, bB := rStyle, gStyle, bStyle
		rr, rg, rb, rs := rimR, rimG, rimB, rimStrength
		if sc.IsComponentSelected(compID) {
			rr, rg, rb, rs = 250, 204, 21, 1.05
		}
		var pid uint32
		if compID != 0 || panelID != 0 {
			pid = pick.EncodePickID(compID, panelID)
		}

		dst = append(dst, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			pickID: pid,
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			wireframe: wire,
			alpha:     alpha,
			wireColor: wireCol,
			p0x:       p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			baseR: rB, baseG: gB, baseB: bB,
			specBoost:   specBoost,
			rimR:        rr,
			rimG:        rg,
			rimB:        rb,
			rimStrength: rs,
			smoothPhong: true,
			hasClip:     hasClip,
			clip0:       clip0,
			clip1:       clip1,
			clip2:       clip2,
		})
	}
	return dst
}

// drawGizmo renders an always-on-top 3D Red (+X), Green (+Y), Blue (+Z)
// translation gizmo with cylindrical shafts, conical arrowheads, and a white
// center sphere, stamping CompGizmoX/Y/Z into fb.PickIDs with a generous 10px
// hit tolerance for effortless interactive dragging.
func drawGizmo(fb *Framebuffer, g *scene.GizmoState, vp camera.Mat4, cam camera.State, sctx shadeRenderCtx, hitScale float32) {
	if g == nil || !g.Visible || fb.Width < 4 || fb.Height < 4 {
		return
	}
	scale := float32(g.Scale)
	if scale <= 0 {
		d := cam.Distance * 0.10
		if d < 0.55 {
			d = 0.55
		}
		if d > 2.0 {
			d = 2.0
		}
		scale = float32(d)
	}
	ox, oy, oz := float32(g.Origin.X), float32(g.Origin.Y), float32(g.Origin.Z)
	w, h := fb.Width, fb.Height
	halfW, halfH := float32(w)*0.5, float32(h)*0.5

	tris := fb.gizmoBuf[:0]
	appendGizmoTri := func(
		p0x, p0y, p0z, n0x, n0y, n0z float32,
		p1x, p1y, p1z, n1x, n1y, n1z float32,
		p2x, p2y, p2z, n2x, n2y, n2z float32,
		rB, gB, bB float32,
		pickID uint32,
	) {
		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if c0w <= 1e-4 || c1w <= 1e-4 || c2w <= 1e-4 {
			return
		}
		sx0, sy0, sz0 := (c0x/c0w+1.0)*halfW, (1.0-c0y/c0w)*halfH, c0z/c0w
		sx1, sy1, sz1 := (c1x/c1w+1.0)*halfW, (1.0-c1y/c1w)*halfH, c1z/c1w
		sx2, sy2, sz2 := (c2x/c2w+1.0)*halfW, (1.0-c2y/c2w)*halfH, c2z/c2w

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			return
		}
		tris = append(tris, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			pickID: pidOrZero(pickID),
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			alpha: 1.0,
			p0x:   p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			baseR: rB, baseG: gB, baseB: bB,
			specBoost:   1.35,
			rimR:        rB,
			rimG:        gB,
			rimB:        bB,
			rimStrength: 0.25,
			smoothPhong: true,
		})
	}

	type axisSpec struct {
		ax, ay, az float32
		ux, uy, uz float32
		vx, vy, vz float32
		rB, gB, bB float32
		compID     uint32
	}
	// Desaturated industrial CAD RGB axis palette (X: #D94A4A, Y: #3CA85C, Z: #3B82F6)
	axes := [3]axisSpec{
		{ax: 1, ay: 0, az: 0, ux: 0, uy: 1, uz: 0, vx: 0, vy: 0, vz: 1, rB: 217, gB: 74, bB: 74, compID: pick.CompGizmoX},
		{ax: 0, ay: 1, az: 0, ux: 0, uy: 0, uz: 1, vx: 1, vy: 0, vz: 0, rB: 60, gB: 168, bB: 92, compID: pick.CompGizmoY},
		{ax: 0, ay: 0, az: 1, ux: 1, uy: 0, uz: 0, vx: 0, vy: 1, vz: 0, rB: 59, gB: 130, bB: 246, compID: pick.CompGizmoZ},
	}

	const segs = 12
	shaftR := 0.018 * scale
	headLen := 0.22 * scale
	shaftStart := 0.04 * scale
	coneBase := scale - headLen
	shaftEnd := coneBase + 0.02*scale
	coneR := 0.055 * scale
	coneTip := 1.0 * scale

	for ai, a := range axes {
		rB, gB, bB := a.rB, a.gB, a.bB
		if g.ActiveAxis == ai {
			rB = min32(255, rB*0.65+255*0.35)
			gB = min32(255, gB*0.65+255*0.35)
			bB = min32(255, bB*0.65+255*0.35)
		}
		pid := pick.EncodePickID(a.compID, 0)
		tipX, tipY, tipZ := ox+a.ax*coneTip, oy+a.ay*coneTip, oz+a.az*coneTip
		baseCX, baseCY, baseCZ := ox+a.ax*coneBase, oy+a.ay*coneBase, oz+a.az*coneBase

		for k := 0; k < segs; k++ {
			th0 := 2.0 * math.Pi * float64(k) / float64(segs)
			th1 := 2.0 * math.Pi * float64(k+1) / float64(segs)
			c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))

			n0x, n0y, n0z := c0*a.ux+s0*a.vx, c0*a.uy+s0*a.vy, c0*a.uz+s0*a.vz
			n1x, n1y, n1z := c1*a.ux+s1*a.vx, c1*a.uy+s1*a.vy, c1*a.uz+s1*a.vz

			// Cylindrical shaft quad (2 triangles)
			b0x, b0y, b0z := ox+a.ax*shaftStart+n0x*shaftR, oy+a.ay*shaftStart+n0y*shaftR, oz+a.az*shaftStart+n0z*shaftR
			b1x, b1y, b1z := ox+a.ax*shaftStart+n1x*shaftR, oy+a.ay*shaftStart+n1y*shaftR, oz+a.az*shaftStart+n1z*shaftR
			t0x, t0y, t0z := ox+a.ax*shaftEnd+n0x*shaftR, oy+a.ay*shaftEnd+n0y*shaftR, oz+a.az*shaftEnd+n0z*shaftR
			t1x, t1y, t1z := ox+a.ax*shaftEnd+n1x*shaftR, oy+a.ay*shaftEnd+n1y*shaftR, oz+a.az*shaftEnd+n1z*shaftR

			appendGizmoTri(b0x, b0y, b0z, n0x, n0y, n0z, t0x, t0y, t0z, n0x, n0y, n0z, t1x, t1y, t1z, n1x, n1y, n1z, rB, gB, bB, pid)
			appendGizmoTri(b0x, b0y, b0z, n0x, n0y, n0z, t1x, t1y, t1z, n1x, n1y, n1z, b1x, b1y, b1z, n1x, n1y, n1z, rB, gB, bB, pid)

			if g.Mode != scene.GizmoScale {
				// Conical arrowhead side + base cap
				cb0x, cb0y, cb0z := baseCX+n0x*coneR, baseCY+n0y*coneR, baseCZ+n0z*coneR
				cb1x, cb1y, cb1z := baseCX+n1x*coneR, baseCY+n1y*coneR, baseCZ+n1z*coneR
				cn0x, cn0y, cn0z := n0x*0.92+a.ax*0.39, n0y*0.92+a.ay*0.39, n0z*0.92+a.az*0.39
				cn1x, cn1y, cn1z := n1x*0.92+a.ax*0.39, n1y*0.92+a.ay*0.39, n1z*0.92+a.az*0.39
				appendGizmoTri(cb0x, cb0y, cb0z, cn0x, cn0y, cn0z, tipX, tipY, tipZ, a.ax, a.ay, a.az, cb1x, cb1y, cb1z, cn1x, cn1y, cn1z, rB, gB, bB, pid)
				appendGizmoTri(baseCX, baseCY, baseCZ, -a.ax, -a.ay, -a.az, cb1x, cb1y, cb1z, -a.ax, -a.ay, -a.az, cb0x, cb0y, cb0z, -a.ax, -a.ay, -a.az, rB, gB, bB, pid)
			}
		}

		if g.Mode == scene.GizmoScale {
			halfC := float32(0.055) * scale
			ccx := baseCX + a.ax*halfC
			ccy := baseCY + a.ay*halfC
			ccz := baseCZ + a.az*halfC
			pt := func(da, du, dv float32) (float32, float32, float32) {
				return ccx + a.ax*da + a.ux*du + a.vx*dv,
					ccy + a.ay*da + a.uy*du + a.vy*dv,
					ccz + a.az*da + a.uz*du + a.vz*dv
			}
			addCubeQuad := func(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z, p3x, p3y, p3z, nx, ny, nz float32) {
				appendGizmoTri(p0x, p0y, p0z, nx, ny, nz, p1x, p1y, p1z, nx, ny, nz, p2x, p2y, p2z, nx, ny, nz, rB, gB, bB, pid)
				appendGizmoTri(p0x, p0y, p0z, nx, ny, nz, p2x, p2y, p2z, nx, ny, nz, p3x, p3y, p3z, nx, ny, nz, rB, gB, bB, pid)
			}
			c000x, c000y, c000z := pt(-halfC, -halfC, -halfC)
			c100x, c100y, c100z := pt(halfC, -halfC, -halfC)
			c110x, c110y, c110z := pt(halfC, halfC, -halfC)
			c010x, c010y, c010z := pt(-halfC, halfC, -halfC)
			c001x, c001y, c001z := pt(-halfC, -halfC, halfC)
			c101x, c101y, c101z := pt(halfC, -halfC, halfC)
			c111x, c111y, c111z := pt(halfC, halfC, halfC)
			c011x, c011y, c011z := pt(-halfC, halfC, halfC)

			addCubeQuad(c100x, c100y, c100z, c110x, c110y, c110z, c111x, c111y, c111z, c101x, c101y, c101z, a.ax, a.ay, a.az)
			addCubeQuad(c010x, c010y, c010z, c000x, c000y, c000z, c001x, c001y, c001z, c011x, c011y, c011z, -a.ax, -a.ay, -a.az)
			addCubeQuad(c010x, c010y, c010z, c011x, c011y, c011z, c111x, c111y, c111z, c110x, c110y, c110z, a.ux, a.uy, a.uz)
			addCubeQuad(c000x, c000y, c000z, c100x, c100y, c100z, c101x, c101y, c101z, c001x, c001y, c001z, -a.ux, -a.uy, -a.uz)
			addCubeQuad(c001x, c001y, c001z, c101x, c101y, c101z, c111x, c111y, c111z, c011x, c011y, c011z, a.vx, a.vy, a.vz)
			addCubeQuad(c000x, c000y, c000z, c010x, c010y, c010z, c110x, c110y, c110z, c100x, c100y, c100z, -a.vx, -a.vy, -a.vz)
		}
	}

	// Crisp white metallic center sphere at gizmo origin
	const stacks, slices = 6, 12
	sphR := 0.038 * scale
	for st := 0; st < stacks; st++ {
		phi0 := -math.Pi*0.5 + math.Pi*float64(st)/float64(stacks)
		phi1 := -math.Pi*0.5 + math.Pi*float64(st+1)/float64(stacks)
		cp0, sp0 := float32(math.Cos(phi0)), float32(math.Sin(phi0))
		cp1, sp1 := float32(math.Cos(phi1)), float32(math.Sin(phi1))
		for sl := 0; sl < slices; sl++ {
			th0 := 2.0 * math.Pi * float64(sl) / float64(slices)
			th1 := 2.0 * math.Pi * float64(sl+1) / float64(slices)
			ct0, st0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			ct1, st1 := float32(math.Cos(th1)), float32(math.Sin(th1))

			n00x, n00y, n00z := cp0*ct0, cp0*st0, sp0
			n01x, n01y, n01z := cp0*ct1, cp0*st1, sp0
			n10x, n10y, n10z := cp1*ct0, cp1*st0, sp1
			n11x, n11y, n11z := cp1*ct1, cp1*st1, sp1

			p00x, p00y, p00z := ox+n00x*sphR, oy+n00y*sphR, oz+n00z*sphR
			p01x, p01y, p01z := ox+n01x*sphR, oy+n01y*sphR, oz+n01z*sphR
			p10x, p10y, p10z := ox+n10x*sphR, oy+n10y*sphR, oz+n10z*sphR
			p11x, p11y, p11z := ox+n11x*sphR, oy+n11y*sphR, oz+n11z*sphR

			appendGizmoTri(p00x, p00y, p00z, n00x, n00y, n00z, p10x, p10y, p10z, n10x, n10y, n10z, p11x, p11y, p11z, n11x, n11y, n11z, 241, 245, 249, 0)
			appendGizmoTri(p00x, p00y, p00z, n00x, n00y, n00z, p11x, p11y, p11z, n11x, n11y, n11z, p01x, p01y, p01z, n01x, n01y, n01z, 241, 245, 249, 0)
		}
	}

	fb.gizmoBuf = tris
	if len(tris) == 0 {
		return
	}

	// Compute tight screen-space bounding box of gizmo and clear depth in that
	// region so the gizmo renders crisply always-on-top while still self-occluding in 3D.
	gMinX, gMinY := w-1, h-1
	gMaxX, gMaxY := 0, 0
	for i := range tris {
		tr := &tris[i]
		if tr.minX < gMinX {
			gMinX = tr.minX
		}
		if tr.minY < gMinY {
			gMinY = tr.minY
		}
		if tr.maxX > gMaxX {
			gMaxX = tr.maxX
		}
		if tr.maxY > gMaxY {
			gMaxY = tr.maxY
		}
	}
	if gMinX <= gMaxX && gMinY <= gMaxY {
		for y := gMinY; y <= gMaxY; y++ {
			row := fb.Depth[y*w+gMinX : y*w+gMaxX+1]
			for i := range row {
				row[i] = 1.0
			}
		}
		for i := range tris {
			rasterTriInTile(fb, &tris[i], gMinX, gMinY, gMaxX, gMaxY, sctx)
		}
	}

	// Stamp generous 10px (scaled by hitScale for SSAA) hit tolerance around each projected axis shaft & arrowhead
	// into fb.PickIDs (without overriding exact 3D-rasterized gizmo axis pixels).
	stampGizmoHitTolerance(fb, ox, oy, oz, scale, vp, hitScale)
}

func pidOrZero(pid uint32) uint32 {
	return pid
}
