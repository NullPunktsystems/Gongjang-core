package cadmesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func appendFlangeBoltBosses(
	mb *scene.MeshBuffer,
	x, cy, cz, ry, rz, axialW float64,
	nBosses int,
	compID uint32,
	panelID *uint32,
) {
	if nBosses < 1 {
		return
	}
	rMean := 0.5 * (ry + rz)
	halfX := 0.52 * axialW
	halfT := math.Max(0.036*rMean, 0.005)
	radialH := math.Max(0.042*rMean, 0.006)
	embed := 0.015 * rMean
	ax := math3d.Vec3{X: 1, Y: 0, Z: 0}

	for i := 0; i < nBosses; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nBosses)
		ct, st := math.Cos(th), math.Sin(th)
		tan := math3d.Vec3{X: 0, Y: -st, Z: ct}

		baseC := math3d.Vec3{X: x, Y: cy + (ry-embed)*ct, Z: cz + (rz-embed)*st}
		topC := math3d.Vec3{X: x, Y: cy + (ry+radialH)*ct, Z: cz + (rz+radialH)*st}

		b0 := baseC.Add(tan.Scale(-halfT)).Add(ax.Scale(-halfX))
		b1 := baseC.Add(tan.Scale(+halfT)).Add(ax.Scale(-halfX))
		b2 := baseC.Add(tan.Scale(+halfT)).Add(ax.Scale(+halfX))
		b3 := baseC.Add(tan.Scale(-halfT)).Add(ax.Scale(+halfX))

		t0 := topC.Add(tan.Scale(-0.82 * halfT)).Add(ax.Scale(-0.85 * halfX))
		t1 := topC.Add(tan.Scale(+0.82 * halfT)).Add(ax.Scale(-0.85 * halfX))
		t2 := topC.Add(tan.Scale(+0.82 * halfT)).Add(ax.Scale(+0.85 * halfX))
		t3 := topC.Add(tan.Scale(-0.82 * halfT)).Add(ax.Scale(+0.85 * halfX))

		appendOrientedPrism(mb, b0, b1, b2, b3, t0, t1, t2, t3, compID, panelID)
	}
}

func appendTwistedFanBlades(
	mb *scene.MeshBuffer,
	x, cy, cz, rHub, rTip, chord float64,
	nBlades int,
	rootPitchRad, tipPitchRad float64,
	compID uint32,
	panelID *uint32,
) {
	if nBlades < 1 || rTip <= rHub+1e-4 {
		return
	}
	const nSpan = 2
	center := math3d.Vec3{X: x, Y: cy, Z: cz}
	ax := math3d.Vec3{X: 1, Y: 0, Z: 0}

	for i := 0; i < nBlades; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nBlades)
		rad := math3d.Vec3{X: 0, Y: math.Cos(th), Z: math.Sin(th)}
		tan := math3d.Vec3{X: 0, Y: -math.Sin(th), Z: math.Cos(th)}

		var loops [nSpan + 1][4]math3d.Vec3
		for s := 0; s <= nSpan; s++ {
			u := float64(s) / float64(nSpan)
			r := rHub + u*(rTip-rHub)
			pitch := rootPitchRad + u*(tipPitchRad-rootPitchRad)
			cp, sp := math.Cos(pitch), math.Sin(pitch)

			chordDir := ax.Scale(cp).Add(tan.Scale(sp))
			thickDir := ax.Scale(sp).Add(tan.Scale(-cp))

			hc := 0.5 * chord * (0.86 + 0.28*math.Sin(math.Pi*u))
			ht := 0.5 * math.Max(chord*(0.15-0.08*u), 0.0035)
			sweepX := -0.14 * chord * math.Sin(math.Pi*u)
			secC := center.Add(rad.Scale(r)).Add(ax.Scale(sweepX))

			loops[s][0] = secC.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(-ht))
			loops[s][1] = secC.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(-ht))
			loops[s][2] = secC.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(+ht))
			loops[s][3] = secC.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(+ht))
		}
		b := loops[0]
		appendQuad(mb, b[0], b[3], b[2], b[1], compID, panelID)
		t := loops[nSpan]
		appendQuad(mb, t[0], t[1], t[2], t[3], compID, panelID)
		for s := 0; s < nSpan; s++ {
			l0, l1 := loops[s], loops[s+1]
			for k := 0; k < 4; k++ {
				kn := (k + 1) % 4
				appendQuad(mb, l0[k], l0[kn], l1[kn], l1[k], compID, panelID)
			}
		}
	}
}

func appendExternalPlumbingAndVSV(
	mb *scene.MeshBuffer,
	x0, L, cy, cz, ry, rz float64,
	compID uint32,
	panelID *uint32,
) {
	rMean := 0.5 * (ry + rz)
	manifoldR := math.Max(0.020*rMean, 0.004)

	appendTorusRing(mb, x0+0.505*L, cy, cz, 0.90*ry, 0.90*rz, manifoldR, 20, 5, compID, panelID)
	appendTorusRing(mb, x0+0.748*L, cy, cz, 0.91*ry, 0.91*rz, manifoldR, 20, 5, compID, panelID)

	tubeR := math.Max(0.015*rMean, 0.0035)
	clampSize := 2.2 * tubeR
	tubeAngles := []float64{
		34.0 * math.Pi / 180.0,
		146.0 * math.Pi / 180.0,
		214.0 * math.Pi / 180.0,
		326.0 * math.Pi / 180.0,
	}
	for _, th := range tubeAngles {
		ct, st := math.Cos(th), math.Sin(th)
		p0 := math3d.Vec3{X: x0 + 0.175*L, Y: cy + 0.92*ry*ct, Z: cz + 0.92*rz*st}
		p1 := math3d.Vec3{X: x0 + 0.345*L, Y: cy + 0.85*ry*ct, Z: cz + 0.85*rz*st}
		p2 := math3d.Vec3{X: x0 + 0.505*L, Y: cy + 0.90*ry*ct, Z: cz + 0.90*rz*st}
		p3 := math3d.Vec3{X: x0 + 0.748*L, Y: cy + 0.91*ry*ct, Z: cz + 0.91*rz*st}
		appendTubeSegment(mb, p0, p1, tubeR, tubeR, 5, compID, panelID)
		appendTubeSegment(mb, p1, p2, tubeR, tubeR, 5, compID, panelID)
		appendTubeSegment(mb, p2, p3, tubeR, tubeR, 5, compID, panelID)

		for _, pt := range []math3d.Vec3{p1, {X: x0 + 0.625*L, Y: cy + 0.905*ry*ct, Z: cz + 0.905*rz*st}} {
			appendBox(mb, pt, clampSize*1.2, clampSize, clampSize, compID, panelID)
		}
	}

	vsvR := math.Max(0.012*rMean, 0.003)
	vsvStations := []struct {
		xFrac float64
		rFrac float64
	}{
		{xFrac: 0.305, rFrac: 0.84},
		{xFrac: 0.356, rFrac: 0.82},
		{xFrac: 0.408, rFrac: 0.82},
	}
	for _, st := range vsvStations {
		appendTorusRing(mb, x0+st.xFrac*L, cy, cz, st.rFrac*ry, st.rFrac*rz, vsvR, 20, 4, compID, panelID)
	}

	for _, side := range []float64{-1.0, 1.0} {
		barC := math3d.Vec3{
			X: x0 + 0.356*L,
			Y: cy + side*0.86*ry,
			Z: cz + 0.22*rz,
		}
		appendBox(mb, barC, 0.13*L, 0.030*ry, 0.034*rz, compID, panelID)

		actP0 := math3d.Vec3{X: x0 + 0.26*L, Y: cy + side*0.89*ry, Z: cz + 0.22*rz}
		actP1 := math3d.Vec3{X: x0 + 0.34*L, Y: cy + side*0.87*ry, Z: cz + 0.22*rz}
		appendTubeSegment(mb, actP0, actP1, 0.024*rMean, 0.020*rMean, 5, compID, panelID)
	}
}

func appendAccessoryGearboxAndFADEC(
	mb *scene.MeshBuffer,
	x0, L, cy, cz, ry, rz float64,
	compID uint32,
	panelID *uint32,
) {
	rMean := 0.5 * (ry + rz)

	appendLoft(mb, cy, cz-0.84*rz, []axialStation{
		{x: x0 + 0.19*L, ry: 0.32 * ry, rz: 0.12 * rz, exp: 3.5},
		{x: x0 + 0.25*L, ry: 0.46 * ry, rz: 0.17 * rz, exp: 3.5},
		{x: x0 + 0.36*L, ry: 0.44 * ry, rz: 0.17 * rz, exp: 3.5},
		{x: x0 + 0.43*L, ry: 0.30 * ry, rz: 0.12 * rz, exp: 3.5},
	}, 14, compID, panelID)

	appendTubeSegment(
		mb,
		math3d.Vec3{X: x0 + 0.30*L, Y: cy, Z: cz - 0.62*rz},
		math3d.Vec3{X: x0 + 0.30*L, Y: cy, Z: cz - 0.85*rz},
		0.072*rMean, 0.082*rMean,
		8, compID, panelID,
	)

	appendTubeSegment(
		mb,
		math3d.Vec3{X: x0 + 0.34*L, Y: cy - 0.32*ry, Z: cz - 0.84*rz},
		math3d.Vec3{X: x0 + 0.47*L, Y: cy - 0.32*ry, Z: cz - 0.84*rz},
		0.12*rMean, 0.11*rMean,
		10, compID, panelID,
	)

	appendTubeSegment(
		mb,
		math3d.Vec3{X: x0 + 0.21*L, Y: cy + 0.30*ry, Z: cz - 0.85*rz},
		math3d.Vec3{X: x0 + 0.31*L, Y: cy + 0.30*ry, Z: cz - 0.85*rz},
		0.090*rMean, 0.085*rMean,
		8, compID, panelID,
	)
	appendTubeSegment(
		mb,
		math3d.Vec3{X: x0 + 0.35*L, Y: cy + 0.28*ry, Z: cz - 0.85*rz},
		math3d.Vec3{X: x0 + 0.45*L, Y: cy + 0.28*ry, Z: cz - 0.85*rz},
		0.100*rMean, 0.090*rMean,
		8, compID, panelID,
	)

	fadecC := math3d.Vec3{X: x0 + 0.24*L, Y: cy - 0.80*ry, Z: cz - 0.38*rz}
	fadecL, fadecW, fadecH := 0.13*L, 0.10*ry, 0.30*rz
	appendBox(mb, fadecC, fadecL, fadecW, fadecH, compID, panelID)
	for i := 0; i < 4; i++ {
		zOff := (-0.36 + 0.24*float64(i)) * fadecH
		finC := math3d.Vec3{
			X: fadecC.X,
			Y: fadecC.Y - 0.62*fadecW,
			Z: fadecC.Z + zOff,
		}
		appendBox(mb, finC, 0.90*fadecL, 0.32*fadecW, 0.09*fadecH, compID, panelID)
	}
}

func appendAfterburnerInterior(
	mb *scene.MeshBuffer,
	x0, L, cy, cz, ry, rz float64,
	compID uint32,
	panelID *uint32,
) {
	rMean := 0.5 * (ry + rz)

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: x0 + 0.720*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.81 * ry, inZ: 0.81 * rz},
		{x: x0 + 0.744*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.77 * ry, inZ: 0.77 * rz},
		{x: x0 + 0.768*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.81 * ry, inZ: 0.81 * rz},
		{x: x0 + 0.792*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.77 * ry, inZ: 0.77 * rz},
		{x: x0 + 0.816*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
	}, 20, compID, panelID)

	appendLoft(mb, cy, cz, []axialStation{
		{x: x0 + 0.720*L, ry: 0.30 * ry, rz: 0.30 * rz, exp: 2},
		{x: x0 + 0.758*L, ry: 0.31 * ry, rz: 0.31 * rz, exp: 2},
		{x: x0 + 0.800*L, ry: 0.22 * ry, rz: 0.22 * rz, exp: 2},
		{x: x0 + 0.838*L, ry: 0.11 * ry, rz: 0.11 * rz, exp: 2},
		{x: x0 + 0.862*L, ry: 0.015 * ry, rz: 0.015 * rz, exp: 2},
	}, 16, compID, panelID)

	innerRingR := math.Max(0.034*rMean, 0.006)
	outerRingR := math.Max(0.040*rMean, 0.007)
	appendTorusRing(mb, x0+0.776*L, cy, cz, 0.44*ry, 0.44*rz, innerRingR, 18, 4, compID, panelID)
	appendTorusRing(mb, x0+0.798*L, cy, cz, 0.64*ry, 0.64*rz, outerRingR, 20, 4, compID, panelID)

	strutR := math.Max(0.020*rMean, 0.004)
	xStrut := x0 + 0.785*L
	const nStruts = 8
	for i := 0; i < nStruts; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nStruts)
		ct, st := math.Cos(th), math.Sin(th)
		p0 := math3d.Vec3{X: xStrut, Y: cy + 0.22*ry*ct, Z: cz + 0.22*rz*st}
		p1 := math3d.Vec3{X: xStrut + 0.012*L, Y: cy + 0.75*ry*ct, Z: cz + 0.75*rz*st}
		appendTubeSegment(mb, p0, p1, strutR, strutR*0.85, 5, compID, panelID)
	}
}

func appendNozzleActuatorsAndUnisonRing(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz float64,
	nRams int,
	compID uint32,
	panelID *uint32,
) {
	nozLen := xEnd - xStart
	rMean := 0.5 * (ry + rz)
	xRing := xStart + 0.16*nozLen

	appendTorusRing(
		mb, xRing, cy, cz,
		1.03*ry, 1.03*rz,
		math.Max(0.022*rMean, 0.0045),
		24, 5,
		compID, panelID,
	)

	if nRams < 1 {
		return
	}
	cylR := math.Max(0.022*rMean, 0.004)
	rodR := math.Max(0.011*rMean, 0.0025)
	xCyl0 := xStart - 0.24*nozLen
	xRod1 := xStart + 0.40*nozLen

	for i := 0; i < nRams; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nRams)
		ct, st := math.Cos(th), math.Sin(th)
		p0 := math3d.Vec3{X: xCyl0, Y: cy + 1.01*ry*ct, Z: cz + 1.01*rz*st}
		pMid := math3d.Vec3{X: xRing, Y: cy + 1.01*ry*ct, Z: cz + 1.01*rz*st}
		pEnd := math3d.Vec3{X: xRod1, Y: cy + 0.85*ry*ct, Z: cz + 0.85*rz*st}
		appendTubeSegment(mb, p0, pMid, cylR, cylR*0.92, 5, compID, panelID)
		appendTubeSegment(mb, pMid, pEnd, rodR, rodR, 5, compID, panelID)
	}
}

func appendTurkeyFeatherNozzle(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz float64,
	nPetals int,
	compID uint32,
	panelID *uint32,
) {
	nozLen := xEnd - xStart
	xCollar := xStart + 0.22*nozLen
	xThroat := xStart + 0.62*nozLen

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: xStart, outY: ry * 1.01, outZ: rz * 1.01, inY: ry * 0.84, inZ: rz * 0.84},
		{x: xCollar, outY: ry * 0.96, outZ: rz * 0.96, inY: ry * 0.80, inZ: rz * 0.80},
	}, 24, compID, panelID)

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: xStart + 0.04*nozLen, outY: ry * 0.82, outZ: rz * 0.82, inY: ry * 0.76, inZ: rz * 0.76},
		{x: xThroat, outY: ry * 0.69, outZ: rz * 0.69, inY: ry * 0.63, inZ: rz * 0.63},
		{x: xEnd - 0.06*nozLen, outY: ry * 0.71, outZ: rz * 0.71, inY: ry * 0.66, inZ: rz * 0.66},
	}, 20, compID, panelID)

	appendNozzleActuatorsAndUnisonRing(mb, xStart, xEnd, cy, cz, ry, rz, nPetals, compID, panelID)
	appendMasterSlavePetals(mb, xCollar-0.02*nozLen, xEnd, cy, cz, ry*0.92, rz*0.92, 0.78, nPetals, 0.0, false, compID, panelID)
}

func appendSawtoothNozzle(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz float64,
	nPetals int,
	compID uint32,
	panelID *uint32,
) {
	nozLen := xEnd - xStart
	xCollar := xStart + 0.22*nozLen
	xThroat := xStart + 0.60*nozLen

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: xStart, outY: ry * 1.01, outZ: rz * 1.01, inY: ry * 0.84, inZ: rz * 0.84},
		{x: xCollar, outY: ry * 0.96, outZ: rz * 0.96, inY: ry * 0.80, inZ: rz * 0.80},
	}, 24, compID, panelID)

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: xStart + 0.04*nozLen, outY: ry * 0.82, outZ: rz * 0.82, inY: ry * 0.76, inZ: rz * 0.76},
		{x: xThroat, outY: ry * 0.69, outZ: rz * 0.69, inY: ry * 0.63, inZ: rz * 0.63},
		{x: xEnd - 0.14*nozLen, outY: ry * 0.70, outZ: rz * 0.70, inY: ry * 0.65, inZ: rz * 0.65},
	}, 20, compID, panelID)

	appendNozzleActuatorsAndUnisonRing(mb, xStart, xEnd, cy, cz, ry, rz, nPetals, compID, panelID)
	appendMasterSlavePetals(mb, xCollar-0.02*nozLen, xEnd, cy, cz, ry*0.92, rz*0.92, 0.77, nPetals, 0.0, true, compID, panelID)
}

func appendTVC3DNozzle(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz float64,
	nPetals int,
	compID uint32,
	panelID *uint32,
) {
	appendSawtoothNozzle(mb, xStart, xEnd, cy, cz, ry, rz, nPetals, compID, panelID)
}

func appendStealth2DNozzle(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz float64,
	compID uint32,
	panelID *uint32,
) {
	nozLen := xEnd - xStart
	xTrans := xStart + 0.36*nozLen

	appendAnnularLoft(mb, cy, cz, []annularStation{
		{x: xStart + 0.00*nozLen, outY: 0.96 * ry, outZ: 0.96 * rz, inY: 0.83 * ry, inZ: 0.83 * rz, exp: 2.0},
		{x: xStart + 0.09*nozLen, outY: 0.97 * ry, outZ: 0.89 * rz, inY: 0.84 * ry, inZ: 0.76 * rz, exp: 2.6},
		{x: xStart + 0.18*nozLen, outY: 0.97 * ry, outZ: 0.80 * rz, inY: 0.84 * ry, inZ: 0.67 * rz, exp: 3.6},
		{x: xStart + 0.27*nozLen, outY: 0.97 * ry, outZ: 0.71 * rz, inY: 0.84 * ry, inZ: 0.58 * rz, exp: 5.0},
		{x: xTrans, outY: 0.96 * ry, outZ: 0.64 * rz, inY: 0.83 * ry, inZ: 0.51 * rz, exp: 7.0},
	}, 24, compID, panelID)

	type cheekStation struct {
		x      float64
		yIn    float64
		yMid   float64
		yOut   float64
		zInner float64
		zOuter float64
		zChamf float64
	}
	cheekProfile := []cheekStation{
		{x: xStart + 0.20*nozLen, yIn: 0.84 * ry, yMid: 0.91 * ry, yOut: 0.95 * ry, zInner: 0.50 * rz, zOuter: 0.55 * rz, zChamf: 0.44 * rz},
		{x: xTrans, yIn: 0.82 * ry, yMid: 0.93 * ry, yOut: 1.00 * ry, zInner: 0.58 * rz, zOuter: 0.63 * rz, zChamf: 0.50 * rz},
		{x: xTrans + 0.44*(xEnd-xTrans), yIn: 0.82 * ry, yMid: 0.92 * ry, yOut: 0.99 * ry, zInner: 0.54 * rz, zOuter: 0.59 * rz, zChamf: 0.45 * rz},
		{x: xTrans + 0.76*(xEnd-xTrans), yIn: 0.83 * ry, yMid: 0.89 * ry, yOut: 0.94 * ry, zInner: 0.36 * rz, zOuter: 0.40 * rz, zChamf: 0.28 * rz},
		{x: xEnd, yIn: 0.84 * ry, yMid: 0.86 * ry, yOut: 0.88 * ry, zInner: 0.06 * rz, zOuter: 0.07 * rz, zChamf: 0.04 * rz},
	}
	for _, side := range []float64{-1.0, 1.0} {
		rings := make([][]math3d.Vec3, len(cheekProfile))
		for i, st := range cheekProfile {
			pts := []math3d.Vec3{
				{X: st.x, Y: cy + side*st.yIn, Z: cz - st.zInner},
				{X: st.x, Y: cy + side*st.yMid, Z: cz - st.zOuter},
				{X: st.x, Y: cy + side*st.yOut, Z: cz - st.zChamf},
				{X: st.x, Y: cy + side*st.yOut, Z: cz + st.zChamf},
				{X: st.x, Y: cy + side*st.yMid, Z: cz + st.zOuter},
				{X: st.x, Y: cy + side*st.yIn, Z: cz + st.zInner},
			}
			if side < 0 {
				for l, r := 0, len(pts)-1; l < r; l, r = l+1, r-1 {
					pts[l], pts[r] = pts[r], pts[l]
				}
			}
			rings[i] = pts
		}
		appendLoftedRings(mb, rings, compID, panelID, true, true)
	}

	type flapStation struct {
		x    float64
		yW   float64
		zIn  float64
		zOut float64
	}
	xFlap0 := xTrans - 0.04*nozLen
	xFlapEnd := xEnd - 0.04*nozLen
	flapLen := xFlapEnd - xFlap0
	flapProfile := []flapStation{
		{x: xFlap0, yW: 0.83 * ry, zIn: 0.50 * rz, zOut: 0.63 * rz},
		{x: xFlap0 + 0.34*flapLen, yW: 0.82 * ry, zIn: 0.35 * rz, zOut: 0.56 * rz},
		{x: xFlap0 + 0.74*flapLen, yW: 0.82 * ry, zIn: 0.39 * rz, zOut: 0.49 * rz},
		{x: xFlapEnd, yW: 0.81 * ry, zIn: 0.42 * rz, zOut: 0.45 * rz},
	}
	for _, signZ := range []float64{-1.0, 1.0} {
		rings := make([][]math3d.Vec3, len(flapProfile))
		for i, st := range flapProfile {
			yBevel := st.yW * 0.94
			zMid := 0.5 * (st.zIn + st.zOut)
			pts := []math3d.Vec3{
				{X: st.x, Y: cy - st.yW, Z: cz + signZ*st.zIn},
				{X: st.x, Y: cy + st.yW, Z: cz + signZ*st.zIn},
				{X: st.x, Y: cy + st.yW, Z: cz + signZ*zMid},
				{X: st.x, Y: cy + yBevel, Z: cz + signZ*st.zOut},
				{X: st.x, Y: cy - yBevel, Z: cz + signZ*st.zOut},
				{X: st.x, Y: cy - st.yW, Z: cz + signZ*zMid},
			}
			if signZ < 0 {
				for l, r := 0, len(pts)-1; l < r; l, r = l+1, r-1 {
					pts[l], pts[r] = pts[r], pts[l]
				}
			}
			rings[i] = pts
		}
		appendLoftedRings(mb, rings, compID, panelID, true, true)

		ribW := 0.078 * ry
		for _, yFrac := range []float64{-0.50, 0.0, 0.50} {
			yc := cy + yFrac*ry
			ribRings := [][]math3d.Vec3{
				hwSuperEllipseRing(xStart+0.24*nozLen, yc, cz+signZ*0.64*rz, ribW*0.65, 0.036*rz, 3.0, 8),
				hwSuperEllipseRing(xTrans+0.06*nozLen, yc, cz+signZ*0.60*rz, ribW, 0.052*rz, 3.0, 8),
				hwSuperEllipseRing(xTrans+0.28*nozLen, yc, cz+signZ*0.54*rz, ribW*0.78, 0.038*rz, 3.0, 8),
				hwSuperEllipseRing(xTrans+0.44*nozLen, yc, cz+signZ*0.50*rz, ribW*0.40, 0.022*rz, 3.0, 8),
			}
			appendLoftedRings(mb, ribRings, compID, panelID, true, true)
		}
	}
}

func appendMasterSlavePetals(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz, exitScale float64,
	nPetals int,
	cantPitchRad float64,
	sawtooth bool,
	compID uint32,
	panelID *uint32,
) {
	rMean := 0.5 * (ry + rz)
	thick := math.Max(0.042*rMean, 0.007)
	appendPetalRing(
		mb, xStart, xEnd, cy, cz,
		ry, rz, exitScale,
		nPetals, 0.0, 0.39, cantPitchRad, sawtooth,
		compID, panelID,
	)
	dTheta := 2.0 * math.Pi / float64(nPetals)
	radInset := 1.28 * thick
	innerShorten := 0.04 * (xEnd - xStart)
	if sawtooth {
		innerShorten = 0.16 * (xEnd - xStart)
	}
	appendPetalRing(
		mb, xStart, xEnd-innerShorten, cy, cz,
		ry-radInset, rz-radInset, exitScale*0.99,
		nPetals, 0.5*dTheta, 0.44, cantPitchRad, false,
		compID, panelID,
	)
}

func appendPetalRing(
	mb *scene.MeshBuffer,
	xStart, xEnd, cy, cz, ry, rz, exitScale float64,
	nPetals int,
	thetaOffset, halfSpanFrac, cantPitchRad float64,
	sawtooth bool,
	compID uint32,
	panelID *uint32,
) {
	dTheta := 2.0 * math.Pi / float64(nPetals)
	thick := math.Max(0.042*math.Min(ry, rz), 0.007)
	midFrac := 0.58
	if sawtooth {
		midFrac = 0.72
	}
	xMid := xStart + midFrac*(xEnd-xStart)
	throatScale := exitScale * 0.96
	dzMid := (xMid - xStart) * math.Sin(cantPitchRad)
	dzEnd := (xEnd - xStart) * math.Sin(cantPitchRad)

	for i := 0; i < nPetals; i++ {
		thMid := float64(i)*dTheta + thetaOffset
		th0 := thMid - halfSpanFrac*dTheta
		th1 := thMid + halfSpanFrac*dTheta

		c0, s0 := math.Cos(th0), math.Sin(th0)
		c1, s1 := math.Cos(th1), math.Sin(th1)

		bIn0 := math3d.Vec3{X: xStart, Y: cy + ry*c0, Z: cz + rz*s0}
		bOut0 := math3d.Vec3{X: xStart, Y: cy + (ry+thick)*c0, Z: cz + (rz+thick)*s0}
		bOut1 := math3d.Vec3{X: xStart, Y: cy + (ry+thick)*c1, Z: cz + (rz+thick)*s1}
		bIn1 := math3d.Vec3{X: xStart, Y: cy + ry*c1, Z: cz + rz*s1}

		mIn0 := math3d.Vec3{X: xMid, Y: cy + ry*throatScale*c0, Z: cz + rz*throatScale*s0 + dzMid}
		mOut0 := math3d.Vec3{X: xMid, Y: cy + (ry*throatScale+thick*0.88)*c0, Z: cz + (rz*throatScale+thick*0.88)*s0 + dzMid}
		mOut1 := math3d.Vec3{X: xMid, Y: cy + (ry*throatScale+thick*0.88)*c1, Z: cz + (rz*throatScale+thick*0.88)*s1 + dzMid}
		mIn1 := math3d.Vec3{X: xMid, Y: cy + ry*throatScale*c1, Z: cz + rz*throatScale*s1 + dzMid}

		appendOrientedPrism(mb, bIn0, bOut0, bOut1, bIn1, mIn0, mOut0, mOut1, mIn1, compID, panelID)

		if sawtooth {
			tipSpan := 0.04 * dTheta
			tc0, ts0 := math.Cos(thMid-tipSpan), math.Sin(thMid-tipSpan)
			tc1, ts1 := math.Cos(thMid+tipSpan), math.Sin(thMid+tipSpan)
			tIn0 := math3d.Vec3{X: xEnd, Y: cy + ry*exitScale*tc0, Z: cz + rz*exitScale*ts0 + dzEnd}
			tOut0 := math3d.Vec3{X: xEnd, Y: cy + (ry*exitScale+thick*0.48)*tc0, Z: cz + (rz*exitScale+thick*0.48)*ts0 + dzEnd}
			tOut1 := math3d.Vec3{X: xEnd, Y: cy + (ry*exitScale+thick*0.48)*tc1, Z: cz + (rz*exitScale+thick*0.48)*ts1 + dzEnd}
			tIn1 := math3d.Vec3{X: xEnd, Y: cy + ry*exitScale*tc1, Z: cz + rz*exitScale*ts1 + dzEnd}
			appendOrientedPrism(mb, mIn0, mOut0, mOut1, mIn1, tIn0, tOut0, tOut1, tIn1, compID, panelID)
			continue
		}

		tIn0 := math3d.Vec3{X: xEnd, Y: cy + ry*exitScale*c0, Z: cz + rz*exitScale*s0 + dzEnd}
		tOut0 := math3d.Vec3{X: xEnd, Y: cy + (ry*exitScale+thick*0.60)*c0, Z: cz + (rz*exitScale+thick*0.60)*s0 + dzEnd}
		tOut1 := math3d.Vec3{X: xEnd, Y: cy + (ry*exitScale+thick*0.60)*c1, Z: cz + (rz*exitScale+thick*0.60)*s1 + dzEnd}
		tIn1 := math3d.Vec3{X: xEnd, Y: cy + ry*exitScale*c1, Z: cz + rz*exitScale*s1 + dzEnd}
		appendOrientedPrism(mb, mIn0, mOut0, mOut1, mIn1, tIn0, tOut0, tOut1, tIn1, compID, panelID)
	}
}

func appendTubeSegment(
	mb *scene.MeshBuffer,
	p0, p1 math3d.Vec3,
	r0, r1 float64,
	nSeg int,
	compID uint32,
	panelID *uint32,
) {
	axis := p1.Sub(p0)
	if axis.Dot(axis) < 1e-12 || nSeg < 3 {
		return
	}
	u := axis.Normalized()
	ref := math3d.Vec3{X: 0, Y: 0, Z: 1}
	if math.Abs(u.Dot(ref)) > 0.9 {
		ref = math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	v := ref.Cross(u).Normalized()
	w := u.Cross(v).Normalized()

	ring0 := make([]math3d.Vec3, nSeg)
	ring1 := make([]math3d.Vec3, nSeg)
	for k := 0; k < nSeg; k++ {
		th := 2.0 * math.Pi * float64(k) / float64(nSeg)
		dir := v.Scale(math.Cos(th)).Add(w.Scale(math.Sin(th)))
		ring0[k] = p0.Add(dir.Scale(r0))
		ring1[k] = p1.Add(dir.Scale(r1))
	}
	for k := 0; k < nSeg; k++ {
		kn := (k + 1) % nSeg
		appendQuad(mb, ring0[k], ring0[kn], ring1[kn], ring1[k], compID, panelID)
		appendTri(mb, p0, ring0[kn], ring0[k], compID, *panelID)
		*panelID++
		appendTri(mb, p1, ring1[k], ring1[kn], compID, *panelID)
		*panelID++
	}
}

func appendTwistedPropeller(
	mb *scene.MeshBuffer,
	x, cy, cz, rHub, rTip float64,
	nBlades int,
	compID uint32,
	panelID *uint32,
) {
	if rTip <= rHub+1e-4 {
		return
	}
	const nSpan = 4
	center := math3d.Vec3{X: x, Y: cy, Z: cz}
	maxChord := 0.14 * rTip

	for i := 0; i < nBlades; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nBlades)
		rad := math3d.Vec3{X: 0, Y: math.Cos(th), Z: math.Sin(th)}
		tan := math3d.Vec3{X: 0, Y: -math.Sin(th), Z: math.Cos(th)}
		ax := math3d.Vec3{X: 1, Y: 0, Z: 0}

		var loops [nSpan + 1][4]math3d.Vec3
		for s := 0; s <= nSpan; s++ {
			u := float64(s) / float64(nSpan)
			r := rHub + u*(rTip-rHub)
			chordFrac := 0.52 + 0.55*math.Sin(math.Pi*math.Pow(u, 0.72))
			if s == nSpan {
				chordFrac = 0.34
			}
			hc := 0.5 * maxChord * chordFrac
			ht := 0.5 * math.Max(maxChord*(0.16-0.11*u), 0.004)
			pitch := (42.0 - 24.0*u) * math.Pi / 180.0
			cp, sp := math.Cos(pitch), math.Sin(pitch)

			chordDir := ax.Scale(cp).Add(tan.Scale(sp))
			thickDir := ax.Scale(sp).Add(tan.Scale(-cp))
			secCenter := center.Add(rad.Scale(r))

			loops[s][0] = secCenter.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(-ht))
			loops[s][1] = secCenter.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(-ht))
			loops[s][2] = secCenter.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(+ht))
			loops[s][3] = secCenter.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(+ht))
		}
		for s := 0; s < nSpan; s++ {
			b, t := loops[s], loops[s+1]
			appendOrientedPrism(mb, b[0], b[1], b[2], b[3], t[0], t[1], t[2], t[3], compID, panelID)
		}
	}
}
