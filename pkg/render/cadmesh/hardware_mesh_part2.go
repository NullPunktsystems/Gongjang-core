package cadmesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func appendDropTank(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	stations := []struct{ frac, s float64 }{
		{0.00, 0.04}, {0.08, 0.44}, {0.18, 0.82}, {0.30, 1.00},
		{0.68, 1.00}, {0.82, 0.80}, {0.93, 0.42}, {1.00, 0.06},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwEllipseRing(x0+st.frac*L, c.Y, c.Z, ry*st.s, rz*st.s, 18)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
	appendHWBox(mb, math3d.Vec3{X: x0 + 0.48*L, Y: c.Y, Z: c.Z + rz*1.08}, math3d.Vec3{X: L * 0.34, Y: ry * 0.32, Z: rz * 0.42}, compID, panelID)
	for _, side := range [2]float64{-1, 1} {
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.80*L, Y: c.Y + side*ry*0.72, Z: c.Z},
			math3d.Vec3{X: x0 + 0.95*L, Y: c.Y + side*ry*0.32, Z: c.Z},
			math3d.Vec3{X: x0 + 0.88*L, Y: c.Y + side*ry*1.45, Z: c.Z - rz*0.20},
			math3d.Vec3{X: x0 + 0.96*L, Y: c.Y + side*ry*1.45, Z: c.Z - rz*0.20},
			math.Max(0.006, rz*0.04),
			compID,
			panelID,
		)
	}
}

func appendLaunchRail(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L

	appendHWBox(
		mb,
		math3d.Vec3{X: x0 + 0.52*L, Y: c.Y, Z: c.Z + 0.08*H},
		math3d.Vec3{X: L * 0.80, Y: W * 0.68, Z: H * 0.44},
		compID,
		panelID,
	)

	noseRings := [][]math3d.Vec3{
		hwSuperEllipseRing(x0, c.Y, c.Z+0.04*H, W*0.07, H*0.08, 2.2, 12),
		hwSuperEllipseRing(x0+0.05*L, c.Y, c.Z+0.06*H, W*0.24, H*0.18, 2.6, 12),
		hwSuperEllipseRing(x0+0.12*L, c.Y, c.Z+0.08*H, W*0.34, H*0.22, 3.0, 12),
	}
	appendLoftedRings(mb, noseRings, compID, panelID, true, true)

	appendHWBox(
		mb,
		math3d.Vec3{X: x0 + 0.51*L, Y: c.Y, Z: c.Z - 0.22*H},
		math3d.Vec3{X: L * 0.86, Y: W * 0.34, Z: H * 0.18},
		compID,
		panelID,
	)
	for _, side := range [2]float64{-1, 1} {
		appendHWBox(
			mb,
			math3d.Vec3{X: x0 + 0.51*L, Y: c.Y + side*W*0.34, Z: c.Z - 0.34*H},
			math3d.Vec3{X: L * 0.88, Y: W * 0.26, Z: H * 0.14},
			compID,
			panelID,
		)
		appendHWBox(
			mb,
			math3d.Vec3{X: x0 + 0.51*L, Y: c.Y + side*W*0.28, Z: c.Z - 0.44*H},
			math3d.Vec3{X: L * 0.88, Y: W * 0.16, Z: H * 0.10},
			compID,
			panelID,
		)
	}

	for _, xf := range [3]float64{0.22, 0.50, 0.78} {
		appendHWBox(
			mb,
			math3d.Vec3{X: x0 + xf*L, Y: c.Y, Z: c.Z + 0.39*H},
			math3d.Vec3{X: L * 0.065, Y: W * 0.44, Z: H * 0.20},
			compID,
			panelID,
		)
	}

	for _, xf := range [2]float64{0.28, 0.72} {
		for _, side := range [2]float64{-1, 1} {
			pTop := math3d.Vec3{X: x0 + xf*L, Y: c.Y + side*W*0.32, Z: c.Z - 0.06*H}
			pBot := math3d.Vec3{X: x0 + xf*L, Y: c.Y + side*W*0.50, Z: c.Z - 0.28*H}
			appendOrientedStrut(mb, pTop, pBot, W*0.07, L*0.028, compID, panelID)
		}
	}

	appendHWBox(
		mb,
		math3d.Vec3{X: x0 + 0.94*L, Y: c.Y, Z: c.Z + 0.04*H},
		math3d.Vec3{X: L * 0.10, Y: W * 0.54, Z: H * 0.34},
		compID,
		panelID,
	)
}

func appendUnderwingPylonRail(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L

	zShoeTop := c.Z + 0.50*H
	zShoeBot := c.Z + 0.38*H
	appendHWBox(
		mb,
		math3d.Vec3{X: x0 + 0.45*L, Y: c.Y, Z: 0.5 * (zShoeTop + zShoeBot)},
		math3d.Vec3{X: L * 0.74, Y: W * 0.96, Z: zShoeTop - zShoeBot},
		compID,
		panelID,
	)
	for _, xf := range [2]float64{0.20, 0.68} {
		appendHWBox(
			mb,
			math3d.Vec3{X: x0 + xf*L, Y: c.Y, Z: zShoeTop - 0.02*H},
			math3d.Vec3{X: L * 0.09, Y: W * 1.00, Z: H * 0.08},
			compID,
			panelID,
		)
	}

	zStrutTop := c.Z + 0.40*H
	zStrutBot := c.Z - 0.14*H
	strutH := zStrutTop - zStrutBot
	tanSweep := math.Tan(38.0 * math.Pi / 180.0)

	type pylonStation struct {
		zFrac     float64
		halfThick float64
	}
	strutStations := []pylonStation{
		{0.00, 0.28},
		{0.25, 0.24},
		{0.70, 0.27},
		{1.00, 0.42},
	}
	pylonAirfoilRing := func(xLE, xTE, z, halfW float64) []math3d.Vec3 {
		chord := math.Max(xTE-xLE, 0.05)
		type pt2 struct{ u, v float64 }
		profile := []pt2{
			{0.00, 0.00},
			{0.08, -0.42},
			{0.22, -0.86},
			{0.42, -1.00},
			{0.68, -0.84},
			{0.88, -0.44},
			{1.00, -0.06},
			{1.00, 0.06},
			{0.88, 0.44},
			{0.68, 0.84},
			{0.42, 1.00},
			{0.22, 0.86},
			{0.08, 0.42},
		}
		ring := make([]math3d.Vec3, len(profile))
		for i, p := range profile {
			ring[i] = math3d.Vec3{
				X: xLE + p.u*chord,
				Y: c.Y + p.v*halfW,
				Z: z,
			}
		}
		return ring
	}

	strutRings := make([][]math3d.Vec3, len(strutStations))
	for i, st := range strutStations {
		z := zStrutBot + st.zFrac*strutH
		dropFromTop := zStrutTop - z
		xLE := x0 + 0.06*L + dropFromTop*tanSweep
		xTE := x0 + 0.88*L - (1.0-st.zFrac)*0.04*L
		strutRings[i] = pylonAirfoilRing(xLE, xTE, z, W*st.halfThick)
	}
	appendLoftedRings(mb, strutRings, compID, panelID, true, true)

	railH := 0.36 * H
	railCenter := math3d.Vec3{X: c.X + 0.02*L, Y: c.Y, Z: c.Z - 0.32*H}
	appendLaunchRail(mb, railCenter, L*0.94, W*0.78, railH, compID, panelID)

	for _, xf := range [2]float64{0.34, 0.68} {
		for _, side := range [2]float64{-1, 1} {
			pRoot := math3d.Vec3{X: x0 + xf*L, Y: c.Y + side*W*0.24, Z: c.Z - 0.10*H}
			pTip := math3d.Vec3{X: x0 + xf*L, Y: c.Y + side*W*0.50, Z: c.Z - 0.34*H}
			appendOrientedStrut(mb, pRoot, pTip, W*0.075, L*0.026, compID, panelID)
			appendHWBox(
				mb,
				pTip,
				math3d.Vec3{X: L * 0.055, Y: W * 0.14, Z: H * 0.06},
				compID,
				panelID,
			)
		}
	}
}

func appendTargetingPod(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	turretRings := [][]math3d.Vec3{
		hwEllipseRing(x0, c.Y, c.Z, ry*0.18, rz*0.18, 6),
		hwEllipseRing(x0+0.12*L, c.Y, c.Z, ry*0.84, rz*0.84, 6),
		hwEllipseRing(x0+0.24*L, c.Y, c.Z, ry*0.96, rz*0.96, 6),
	}
	appendLoftedRings(mb, turretRings, compID, panelID, true, false)

	bodyStations := []struct{ frac, s float64 }{
		{0.22, 0.96}, {0.32, 1.00}, {0.80, 1.00}, {0.92, 0.78}, {1.00, 0.25},
	}
	bodyRings := make([][]math3d.Vec3, len(bodyStations))
	for i, st := range bodyStations {
		bodyRings[i] = hwSuperEllipseRing(x0+st.frac*L, c.Y, c.Z, ry*st.s, rz*st.s, 2.8, 16)
	}
	appendLoftedRings(mb, bodyRings, compID, panelID, false, true)

	appendHWBox(mb, math3d.Vec3{X: x0 + 0.55*L, Y: c.Y, Z: c.Z + rz*1.05}, math3d.Vec3{X: L * 0.42, Y: ry * 0.45, Z: rz * 0.35}, compID, panelID)
	appendHWBox(mb, math3d.Vec3{X: x0 + 0.65*L, Y: c.Y + ry*0.95, Z: c.Z}, math3d.Vec3{X: L * 0.24, Y: ry * 0.22, Z: rz * 0.48}, compID, panelID)
}

func appendEjectionSeat(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	pBot := math3d.Vec3{X: c.X + 0.08*L, Y: c.Y, Z: c.Z - 0.42*H}
	pTop := math3d.Vec3{X: c.X + 0.28*L, Y: c.Y, Z: c.Z + 0.34*H}
	appendOrientedStrut(mb, pBot, pTop, W*0.36, L*0.08, compID, panelID)

	headC := math3d.Vec3{X: c.X + 0.30*L, Y: c.Y, Z: c.Z + 0.40*H}
	appendHWBox(mb, headC, math3d.Vec3{X: L * 0.22, Y: W * 0.46, Z: H * 0.18}, compID, panelID)
	for _, side := range [2]float64{-1, 1} {
		appendHWBox(mb, math3d.Vec3{X: headC.X + 0.04*L, Y: c.Y + side*W*0.20, Z: headC.Z + 0.11*H}, math3d.Vec3{X: L * 0.06, Y: W * 0.06, Z: H * 0.08}, compID, panelID)
	}

	panC := math3d.Vec3{X: c.X - 0.08*L, Y: c.Y, Z: c.Z - 0.36*H}
	appendHWBox(mb, panC, math3d.Vec3{X: L * 0.48, Y: W * 0.72, Z: H * 0.14}, compID, panelID)
	for _, side := range [2]float64{-1, 1} {
		appendHWBox(mb, math3d.Vec3{X: c.X - 0.02*L, Y: c.Y + side*W*0.38, Z: c.Z - 0.20*H}, math3d.Vec3{X: L * 0.44, Y: W * 0.10, Z: H * 0.28}, compID, panelID)
	}
	appendHWBox(mb, math3d.Vec3{X: c.X - 0.34*L, Y: c.Y, Z: c.Z - 0.34*H}, math3d.Vec3{X: L * 0.06, Y: W * 0.18, Z: H * 0.06}, compID, panelID)

	appendHWBox(mb, math3d.Vec3{X: c.X + 0.02*L, Y: c.Y, Z: c.Z - 0.06*H}, math3d.Vec3{X: L * 0.22, Y: W * 0.48, Z: H * 0.42}, compID, panelID)
	appendOrientedCylinder(
		mb,
		math3d.Vec3{X: c.X + 0.08*L, Y: c.Y, Z: c.Z + 0.18*H},
		math3d.Vec3{X: c.X + 0.12*L, Y: c.Y, Z: c.Z + 0.38*H},
		math.Min(W, H)*0.16,
		math.Min(W, H)*0.14,
		12,
		compID,
		panelID,
	)
}

func appendAESARadar(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	const nSeg = 20
	tiltSin := math.Sin(15.0 * math.Pi / 180.0)

	tiltedRing := func(xBase, sy, sz float64) []math3d.Vec3 {
		ring := make([]math3d.Vec3, nSeg)
		for k := 0; k < nSeg; k++ {
			th := 2.0 * math.Pi * float64(k) / float64(nSeg)
			y := ry * sy * math.Cos(th)
			z := rz * sz * math.Sin(th)
			ring[k] = math3d.Vec3{
				X: xBase + z*tiltSin,
				Y: c.Y + y,
				Z: c.Z + z,
			}
		}
		return ring
	}

	rings := [][]math3d.Vec3{
		tiltedRing(x0+0.12*L, 0.90, 0.90),
		tiltedRing(x0+0.20*L, 1.00, 1.00),
		tiltedRing(x0+0.36*L, 0.96, 0.96),
		hwEllipseRing(x0+0.62*L, c.Y, c.Z, ry*0.76, rz*0.76, nSeg),
		hwEllipseRing(x0+1.00*L, c.Y, c.Z, ry*0.52, rz*0.52, nSeg),
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
}

func appendLandingGear(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, twinWheel bool, compID uint32, panelID *uint32) {
	topZ := c.Z + 0.46*H
	botZ := c.Z - 0.46*H
	tireR := math.Min(0.24*H, 0.42*L)
	axleZ := botZ + tireR
	strutR := math.Max(0.025, math.Min(W, L)*0.11)

	midZ := 0.5*(topZ+axleZ) - 0.05*H
	appendOrientedCylinder(mb, math3d.Vec3{X: c.X, Y: c.Y, Z: topZ}, math3d.Vec3{X: c.X, Y: c.Y, Z: midZ}, strutR*1.25, strutR*1.15, 12, compID, panelID)
	appendOrientedCylinder(mb, math3d.Vec3{X: c.X, Y: c.Y, Z: midZ}, math3d.Vec3{X: c.X, Y: c.Y, Z: axleZ}, strutR*0.85, strutR*0.85, 12, compID, panelID)

	appendOrientedCylinder(
		mb,
		math3d.Vec3{X: c.X - 0.32*L, Y: c.Y, Z: topZ},
		math3d.Vec3{X: c.X, Y: c.Y, Z: midZ + 0.08*H},
		strutR*0.55,
		strutR*0.55,
		8,
		compID,
		panelID,
	)

	knee := math3d.Vec3{X: c.X + strutR*3.2, Y: c.Y, Z: 0.5 * (midZ + axleZ)}
	appendOrientedStrut(mb, math3d.Vec3{X: c.X + strutR, Y: c.Y, Z: midZ + 0.04*H}, knee, strutR*0.32, strutR*0.25, compID, panelID)
	appendOrientedStrut(mb, knee, math3d.Vec3{X: c.X + strutR, Y: c.Y, Z: axleZ + 0.03*H}, strutR*0.32, strutR*0.25, compID, panelID)

	if twinWheel {
		tireW := math.Min(0.32*W, tireR*0.62)
		offsetY := tireW*0.75 + strutR
		appendOrientedCylinder(mb, math3d.Vec3{X: c.X, Y: c.Y - offsetY, Z: axleZ}, math3d.Vec3{X: c.X, Y: c.Y + offsetY, Z: axleZ}, strutR*0.65, strutR*0.65, 10, compID, panelID)
		appendGroovedTire(mb, math3d.Vec3{X: c.X, Y: c.Y - offsetY, Z: axleZ}, tireR, tireR*0.48, tireW, 18, compID, panelID)
		appendGroovedTire(mb, math3d.Vec3{X: c.X, Y: c.Y + offsetY, Z: axleZ}, tireR, tireR*0.48, tireW, 18, compID, panelID)
	} else {
		tireW := math.Min(0.55*W, tireR*0.78)
		appendGroovedTire(mb, math3d.Vec3{X: c.X, Y: c.Y, Z: axleZ}, tireR, tireR*0.48, tireW, 18, compID, panelID)
	}
}

func appendTurbofanFallback(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	stations := []struct{ frac, s float64 }{
		{0.00, 0.88}, {0.08, 1.00}, {0.30, 0.96}, {0.40, 0.84},
		{0.58, 0.90}, {0.78, 0.88}, {0.88, 0.84}, {1.00, 0.66},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwEllipseRing(x0+st.frac*L, c.Y, c.Z, ry*st.s, rz*st.s, 20)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
	appendOrientedCylinder(mb, math3d.Vec3{X: x0 - 0.08*L, Y: c.Y, Z: c.Z}, math3d.Vec3{X: x0 + 0.02*L, Y: c.Y, Z: c.Z}, ry*0.04, ry*0.26, 12, compID, panelID)
}

func appendInletOrNozzle(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, isNozzle, is2D bool, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	exp := 2.0
	if is2D {
		exp = 6.0
	}
	if isNozzle {
		rings := [][]math3d.Vec3{
			hwSuperEllipseRing(x0, c.Y, c.Z, ry, rz, exp, 16),
			hwSuperEllipseRing(x0+0.45*L, c.Y, c.Z, ry*0.92, rz*0.82, exp, 16),
			hwSuperEllipseRing(x0+L, c.Y, c.Z, ry*0.86, rz*0.58, exp, 16),
		}
		appendLoftedRings(mb, rings, compID, panelID, true, true)
		return
	}
	const nStations = 8
	rings := make([][]math3d.Vec3, nStations)
	for i := 0; i < nStations; i++ {
		u := float64(i) / float64(nStations-1)
		cy := c.Y + 0.14*W*math.Cos(u*math.Pi)
		cz := c.Z - 0.08*H*math.Sin(u*math.Pi)
		rings[i] = hwSuperEllipseRing(x0+u*L, cy, cz, 0.42*W, 0.44*H, 4.0-2.0*u, 16)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
}

func appendWeaponsBay(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	appendChamferedModule(mb, c, L, W, H, compID, panelID)
	for _, side := range [2]float64{-1, 1} {
		appendHWBox(mb, math3d.Vec3{X: c.X, Y: c.Y + side*W*0.24, Z: c.Z - H*0.42}, math3d.Vec3{X: L * 0.82, Y: W * 0.10, Z: H * 0.14}, compID, panelID)
	}
}

func appendChamferedModule(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	const b = 0.08
	rings := [][]math3d.Vec3{
		hwSuperEllipseRing(x0, c.Y, c.Z, ry*(1-b), rz*(1-b), 6.0, 16),
		hwSuperEllipseRing(x0+b*L, c.Y, c.Z, ry, rz, 6.0, 16),
		hwSuperEllipseRing(x0+(1-b)*L, c.Y, c.Z, ry, rz, 6.0, 16),
		hwSuperEllipseRing(x0+L, c.Y, c.Z, ry*(1-b), rz*(1-b), 6.0, 16),
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
}

func appendCheekIntakeDuct(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	const nStations = 8
	rings := make([][]math3d.Vec3, nStations)
	sideSign := 1.0
	if c.Y < 0 {
		sideSign = -1.0
	}
	for i := 0; i < nStations; i++ {
		u := float64(i) / float64(nStations-1)
		sCurve := u * u * (3 - 2*u)
		cy := c.Y - sideSign*0.18*W*sCurve
		cz := c.Z - 0.04*H*math.Sin(u*math.Pi)
		ry := (0.48 - 0.06*u) * W
		rz := (0.46 - 0.04*u) * H
		exp := 5.0 - 3.0*u
		rings[i] = hwSuperEllipseRing(x0+u*L, cy, cz, ry, rz, exp, 16)
	}
	appendLoftedRings(mb, rings, compID, panelID, false, false)
	appendLoftedRings(mb, [][]math3d.Vec3{
		hwSuperEllipseRing(x0-0.02*L, c.Y, c.Z, 0.52*W, 0.50*H, 5.0, 16),
		hwSuperEllipseRing(x0+0.04*L, c.Y, c.Z, 0.50*W, 0.48*H, 5.0, 16),
	}, compID, panelID, true, true)
	endY := c.Y - sideSign*0.18*W
	appendLoftedRings(mb, [][]math3d.Vec3{
		hwEllipseRing(x0+0.95*L, endY, c.Z, 0.48*W, 0.48*H, 16),
		hwEllipseRing(x0+L, endY, c.Z, 0.48*W, 0.48*H, 16),
	}, compID, panelID, true, true)
}

func appendPitotIntakeDuct(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	const nStations = 7
	rings := make([][]math3d.Vec3, nStations)
	for i := 0; i < nStations; i++ {
		u := float64(i) / float64(nStations-1)
		ry := (0.46 + 0.04*math.Sin(u*math.Pi)) * W
		rz := (0.46 + 0.04*math.Sin(u*math.Pi)) * H
		rings[i] = hwEllipseRing(x0+u*L, c.Y, c.Z, ry, rz, 18)
	}
	appendLoftedRings(mb, rings, compID, panelID, false, false)
	appendLoftedRings(mb, [][]math3d.Vec3{
		hwEllipseRing(x0-0.02*L, c.Y, c.Z, 0.50*W, 0.50*H, 18),
		hwEllipseRing(x0+0.05*L, c.Y, c.Z, 0.48*W, 0.48*H, 18),
	}, compID, panelID, true, true)
	appendLoftedRings(mb, [][]math3d.Vec3{
		hwEllipseRing(x0+0.94*L, c.Y, c.Z, 0.50*W, 0.50*H, 18),
		hwEllipseRing(x0+L, c.Y, c.Z, 0.50*W, 0.50*H, 18),
	}, compID, panelID, true, true)
}

func appendSDuctDSIInlet(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	const nStations = 10
	rings := make([][]math3d.Vec3, nStations)
	for i := 0; i < nStations; i++ {
		u := float64(i) / float64(nStations-1)
		cy := c.Y + 0.16*W*math.Cos(u*math.Pi)
		cz := c.Z - 0.10*H*math.Sin(u*math.Pi)
		ry := (0.44 - 0.02*u) * W
		rz := (0.44 - 0.02*u) * H
		exp := 4.5 - 2.5*u
		rings[i] = hwSuperEllipseRing(x0+u*L, cy, cz, ry, rz, exp, 16)
	}
	appendLoftedRings(mb, rings, compID, panelID, false, false)
	appendHWBox(mb, math3d.Vec3{X: x0 + 0.08*L, Y: c.Y + 0.14*W, Z: c.Z + 0.24*H}, math3d.Vec3{X: 0.22 * L, Y: 0.26 * W, Z: 0.18 * H}, compID, panelID)
	appendLoftedRings(mb, [][]math3d.Vec3{
		hwEllipseRing(x0+0.95*L, c.Y-0.16*W, c.Z, 0.48*W, 0.48*H, 16),
		hwEllipseRing(x0+L, c.Y-0.16*W, c.Z, 0.48*W, 0.48*H, 16),
	}, compID, panelID, true, true)
}

func appendExhaustTailpipeShroud(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	xCollar := x0 + 0.32*L
	xThroat := x0 + 0.66*L
	xExit := x0 + L

	ryCollar, rzCollar := 0.54*W, 0.54*H
	rMean := 0.5 * (ryCollar + rzCollar)

	appendAnnularLoft(mb, c.Y, c.Z, []annularStation{
		{x: x0, outY: 1.00 * ryCollar, outZ: 1.00 * rzCollar, inY: 0.82 * ryCollar, inZ: 0.82 * rzCollar},
		{x: x0 + 0.16*L, outY: 1.01 * ryCollar, outZ: 1.01 * rzCollar, inY: 0.80 * ryCollar, inZ: 0.80 * rzCollar},
		{x: xCollar, outY: 0.94 * ryCollar, outZ: 0.94 * rzCollar, inY: 0.78 * ryCollar, inZ: 0.78 * rzCollar},
	}, 24, compID, panelID)

	const nPetals = 16
	xRing := x0 + 0.24*L
	ringMinor := math.Max(0.024*rMean, 0.005)
	appendTorusRing(mb, xRing, c.Y, c.Z, 1.03*ryCollar, 1.03*rzCollar, ringMinor, 24, 6, compID, panelID)

	cylR := math.Max(0.024*rMean, 0.0045)
	rodR := math.Max(0.013*rMean, 0.003)
	for i := 0; i < nPetals; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nPetals)
		ct, st := math.Cos(th), math.Sin(th)
		p0 := math3d.Vec3{X: x0 + 0.06*L, Y: c.Y + 1.02*ryCollar*ct, Z: c.Z + 1.02*rzCollar*st}
		pMid := math3d.Vec3{X: xRing, Y: c.Y + 1.02*ryCollar*ct, Z: c.Z + 1.02*rzCollar*st}
		pEnd := math3d.Vec3{X: x0 + 0.48*L, Y: c.Y + 0.88*ryCollar*ct, Z: c.Z + 0.88*rzCollar*st}
		appendTubeSegment(mb, p0, pMid, cylR, cylR*0.94, 5, compID, panelID)
		appendTubeSegment(mb, pMid, pEnd, rodR, rodR, 5, compID, panelID)
	}

	thick := math.Max(0.048*rMean, 0.007)
	dTheta := 2.0 * math.Pi / float64(nPetals)
	appendCDPetalLayer := func(thetaOffset, halfSpanFrac, radInset, exitShorten float64) {
		xEnd := xExit - exitShorten
		xMid := xThroat
		if xMid > xEnd-0.05*L {
			xMid = 0.5 * (xCollar + xEnd)
		}
		for i := 0; i < nPetals; i++ {
			thMid := float64(i)*dTheta + thetaOffset
			th0 := thMid - halfSpanFrac*dTheta
			th1 := thMid + halfSpanFrac*dTheta
			c0, s0 := math.Cos(th0), math.Sin(th0)
			c1, s1 := math.Cos(th1), math.Sin(th1)

			ry0, rz0 := 0.86*ryCollar-radInset, 0.86*rzCollar-radInset
			ry1, rz1 := 0.74*ryCollar-radInset, 0.74*rzCollar-radInset
			ry2, rz2 := 0.76*ryCollar-radInset, 0.76*rzCollar-radInset

			t0, t1, t2 := thick, thick*0.92, thick*0.64

			p0In0 := math3d.Vec3{X: xCollar, Y: c.Y + ry0*c0, Z: c.Z + rz0*s0}
			p0Out0 := math3d.Vec3{X: xCollar, Y: c.Y + (ry0+t0)*c0, Z: c.Z + (rz0+t0)*s0}
			p0Out1 := math3d.Vec3{X: xCollar, Y: c.Y + (ry0+t0)*c1, Z: c.Z + (rz0+t0)*s1}
			p0In1 := math3d.Vec3{X: xCollar, Y: c.Y + ry0*c1, Z: c.Z + rz0*s1}

			p1In0 := math3d.Vec3{X: xMid, Y: c.Y + ry1*c0, Z: c.Z + rz1*s0}
			p1Out0 := math3d.Vec3{X: xMid, Y: c.Y + (ry1+t1)*c0, Z: c.Z + (rz1+t1)*s0}
			p1Out1 := math3d.Vec3{X: xMid, Y: c.Y + (ry1+t1)*c1, Z: c.Z + (rz1+t1)*s1}
			p1In1 := math3d.Vec3{X: xMid, Y: c.Y + ry1*c1, Z: c.Z + rz1*s1}

			p2In0 := math3d.Vec3{X: xEnd, Y: c.Y + ry2*c0, Z: c.Z + rz2*s0}
			p2Out0 := math3d.Vec3{X: xEnd, Y: c.Y + (ry2+t2)*c0, Z: c.Z + (rz2+t2)*s0}
			p2Out1 := math3d.Vec3{X: xEnd, Y: c.Y + (ry2+t2)*c1, Z: c.Z + (rz2+t2)*s1}
			p2In1 := math3d.Vec3{X: xEnd, Y: c.Y + ry2*c1, Z: c.Z + rz2*s1}

			appendOrientedPrism(mb, p0In0, p0Out0, p0Out1, p0In1, p1In0, p1Out0, p1Out1, p1In1, compID, panelID)
			appendOrientedPrism(mb, p1In0, p1Out0, p1Out1, p1In1, p2In0, p2Out0, p2Out1, p2In1, compID, panelID)
		}
	}
	appendCDPetalLayer(0.0, 0.34, 0.0, 0.0)
	appendCDPetalLayer(0.5*dTheta, 0.32, 0.58*thick, 0.03*L)

	appendAnnularLoft(mb, c.Y, c.Z, []annularStation{
		{x: x0 + 0.04*L, outY: 0.79 * ryCollar, outZ: 0.79 * rzCollar, inY: 0.72 * ryCollar, inZ: 0.72 * rzCollar},
		{x: x0 + 0.24*L, outY: 0.79 * ryCollar, outZ: 0.79 * rzCollar, inY: 0.68 * ryCollar, inZ: 0.68 * rzCollar},
		{x: x0 + 0.44*L, outY: 0.78 * ryCollar, outZ: 0.78 * rzCollar, inY: 0.71 * ryCollar, inZ: 0.71 * rzCollar},
		{x: x0 + 0.64*L, outY: 0.74 * ryCollar, outZ: 0.74 * rzCollar, inY: 0.66 * ryCollar, inZ: 0.66 * rzCollar},
		{x: x0 + 0.84*L, outY: 0.73 * ryCollar, outZ: 0.73 * rzCollar, inY: 0.67 * ryCollar, inZ: 0.67 * rzCollar},
	}, 20, compID, panelID)

	appendLoft(mb, c.Y, c.Z, []axialStation{
		{x: x0 + 0.06*L, ry: 0.25 * ryCollar, rz: 0.25 * rzCollar, exp: 2},
		{x: x0 + 0.22*L, ry: 0.27 * ryCollar, rz: 0.27 * rzCollar, exp: 2},
		{x: x0 + 0.40*L, ry: 0.17 * ryCollar, rz: 0.17 * rzCollar, exp: 2},
		{x: x0 + 0.56*L, ry: 0.015 * ryCollar, rz: 0.015 * rzCollar, exp: 2},
	}, 16, compID, panelID)

	innerGutterR := math.Max(0.032*rMean, 0.0055)
	outerGutterR := math.Max(0.036*rMean, 0.006)
	appendTorusRing(mb, x0+0.34*L, c.Y, c.Z, 0.36*ryCollar, 0.36*rzCollar, innerGutterR, 16, 4, compID, panelID)
	appendTorusRing(mb, x0+0.42*L, c.Y, c.Z, 0.54*ryCollar, 0.54*rzCollar, outerGutterR, 18, 4, compID, panelID)

	spokeR := math.Max(0.020*rMean, 0.004)
	const nSpokes = 6
	for i := 0; i < nSpokes; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nSpokes)
		ct, st := math.Cos(th), math.Sin(th)
		p0 := math3d.Vec3{X: x0 + 0.35*L, Y: c.Y + 0.18*ryCollar*ct, Z: c.Z + 0.18*rzCollar*st}
		p1 := math3d.Vec3{X: x0 + 0.39*L, Y: c.Y + 0.67*ryCollar*ct, Z: c.Z + 0.67*rzCollar*st}
		appendTubeSegment(mb, p0, p1, spokeR, spokeR*0.86, 5, compID, panelID)
	}
}

func appendFuelPipeManifold(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	appendHWBox(mb, c, math3d.Vec3{X: 0.28 * L, Y: 0.45 * W, Z: 0.42 * H}, compID, panelID)
	pipeR := math.Max(0.018, math.Min(W, H)*0.11)
	for _, yf := range [3]float64{-0.32, 0.0, 0.32} {
		y := c.Y + yf*W
		appendOrientedCylinder(mb,
			math3d.Vec3{X: c.X - 0.5*L, Y: y, Z: c.Z},
			math3d.Vec3{X: c.X + 0.5*L, Y: y, Z: c.Z},
			pipeR, pipeR, 10, compID, panelID,
		)
	}
	appendOrientedCylinder(mb,
		math3d.Vec3{X: c.X - 0.35*L, Y: c.Y - 0.36*W, Z: c.Z},
		math3d.Vec3{X: c.X - 0.35*L, Y: c.Y + 0.36*W, Z: c.Z},
		pipeR*1.15, pipeR*1.15, 10, compID, panelID,
	)
	appendOrientedCylinder(mb,
		math3d.Vec3{X: c.X + 0.35*L, Y: c.Y - 0.36*W, Z: c.Z},
		math3d.Vec3{X: c.X + 0.35*L, Y: c.Y + 0.36*W, Z: c.Z},
		pipeR*1.15, pipeR*1.15, 10, compID, panelID,
	)
}

// AppendPipePolyline appends a multi-segment cylindrical pipe with joint collars along pts.
func AppendPipePolyline(mb *scene.MeshBuffer, pts []math3d.Vec3, radius float64, compID uint32, panelID *uint32) {
	if len(pts) < 2 {
		return
	}
	for i := 1; i < len(pts); i++ {
		if pts[i].Sub(pts[i-1]).Norm() < 1e-4 {
			continue
		}
		appendOrientedCylinder(mb, pts[i-1], pts[i], radius, radius, 10, compID, panelID)
	}
	for i := 1; i < len(pts)-1; i++ {
		dPrev := pts[i].Sub(pts[i-1])
		dNext := pts[i+1].Sub(pts[i])
		if dPrev.Norm() < 1e-4 || dNext.Norm() < 1e-4 {
			continue
		}
		pA := pts[i].Sub(dPrev.Normalized().Scale(math.Min(radius*1.4, dPrev.Norm()*0.3)))
		pB := pts[i].Add(dNext.Normalized().Scale(math.Min(radius*1.4, dNext.Norm()*0.3)))
		appendOrientedCylinder(mb, pA, pB, radius*1.18, radius*1.18, 10, compID, panelID)
	}
}

// AppendCurvedAirTunnel appends a smooth S-curved superellipse-to-circle air intake duct.
func AppendCurvedAirTunnel(
	mb *scene.MeshBuffer,
	pStart, pEnd math3d.Vec3,
	ryStart, rzStart, rEnd float64,
	compID uint32,
	panelID *uint32,
) {
	if pEnd.Sub(pStart).Norm() < 0.05 {
		return
	}
	const nStations = 8
	const nSeg = 16
	rings := make([][]math3d.Vec3, nStations)
	for i := 0; i < nStations; i++ {
		u := float64(i) / float64(nStations-1)
		s := u * u * (3 - 2*u)
		x := pStart.X + (pEnd.X-pStart.X)*u
		y := pStart.Y + (pEnd.Y-pStart.Y)*s
		z := pStart.Z + (pEnd.Z-pStart.Z)*s
		ry := ryStart + (rEnd-ryStart)*u
		rz := rzStart + (rEnd-rzStart)*u
		exp := 4.0 - 2.0*u
		rings[i] = hwSuperEllipseRing(x, y, z, ry, rz, exp, nSeg)
	}
	appendLoftedRings(mb, rings, compID, panelID, false, false)
}
