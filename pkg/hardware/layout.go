package hardware

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Node3D represents a named 3D reference coordinate in vehicle CAD space (+X aft, +Y right, +Z up).
type Node3D struct {
	ID          string      `json:"id"`
	PositionCAD math3d.Vec3 `json:"position_cad"`
}

// BaySpec defines an axis-aligned rectangular internal equipment/engine/battery bay.
type BaySpec struct {
	ID     string      `json:"id"`
	Name   string      `json:"name,omitempty"`
	MinCAD math3d.Vec3 `json:"min_cad"`
	MaxCAD math3d.Vec3 `json:"max_cad"`
}

// BodySection defines a superellipse cross-section at an axial station along a body/hull.
type BodySection struct {
	StationX float64 `json:"station_x"`
	CenterZ  float64 `json:"center_z"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	ExpTop   float64 `json:"exp_top,omitempty"`
	ExpBot   float64 `json:"exp_bot,omitempty"`
}

// BodyEnvelope describes a lofted superellipse body (aircraft fuselage, marine hull, chassis).
type BodyEnvelope struct {
	ID              string        `json:"id"`
	Name            string        `json:"name,omitempty"`
	Role            string        `json:"role,omitempty"`
	OriginCAD       math3d.Vec3   `json:"origin_cad"`
	Sections        []BodySection `json:"sections"`
	OpenAft         bool          `json:"open_aft,omitempty"`
	WallThicknessMM float64       `json:"wall_thickness_mm,omitempty"`
}

// SurfaceSection defines a spanwise airfoil/hydrofoil section of a SurfaceEnvelope.
type SurfaceSection struct {
	SpanY       float64     `json:"span_y"`
	Chord       float64     `json:"chord"`
	SweepRad    float64     `json:"sweep_rad,omitempty"`
	SweepFrac   float64     `json:"sweep_frac,omitempty"`
	Dihedral    float64     `json:"dihedral,omitempty"`
	ThickMax    float64     `json:"thick_max,omitempty"`
	AirfoilCode string      `json:"airfoil_code,omitempty"`
	OffsetCAD   math3d.Vec3 `json:"offset_cad,omitempty"`
}

// SurfaceEnvelope describes a lifting/control surface (wing, stabilator, hydrofoil, aero wing).
type SurfaceEnvelope struct {
	ID              string           `json:"id"`
	Name            string           `json:"name,omitempty"`
	Role            string           `json:"role,omitempty"`
	Symmetric       bool             `json:"symmetric"`
	OriginCAD       math3d.Vec3      `json:"origin_cad"`
	Sections        []SurfaceSection `json:"sections"`
	SkinThicknessMM float64          `json:"skin_thickness_mm,omitempty"`
}

// NacelleSpec describes an external pod/nacelle station for engine placement.
type NacelleSpec struct {
	ID        string      `json:"id"`
	OriginCAD math3d.Vec3 `json:"origin_cad"`
	Length    float64     `json:"length"`
	MaxDia    float64     `json:"max_dia"`
	Symmetric bool        `json:"symmetric"`
}

// MassItemSpec provides a fallback lumped structural mass item when no lofted body is present.
type MassItemSpec struct {
	ID     string      `json:"id"`
	MassKg float64     `json:"mass_kg"`
	CGCAD  math3d.Vec3 `json:"cg_cad"`
}

// Envelope is the domain-agnostic vehicle/vessel/chassis outer mold line and bay
// container used for packaging audits, plumbing, built-up mass, and coupled deltas.
type Envelope struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Classification string            `json:"classification,omitempty"`
	MaterialSpec   string            `json:"material_spec,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	SRef           float64           `json:"s_ref,omitempty"`
	CRef           float64           `json:"c_ref,omitempty"`
	BRef           float64           `json:"b_ref,omitempty"`
	MRCCAD         math3d.Vec3       `json:"mrc_cad,omitempty"`
	NLimitPos      float64           `json:"n_limit_pos,omitempty"`
	Bodies         []BodyEnvelope    `json:"bodies,omitempty"`
	Wings          []SurfaceEnvelope `json:"wings,omitempty"`
	Bays           []BaySpec         `json:"bays,omitempty"`
	Nacelles       []NacelleSpec     `json:"nacelles,omitempty"`
	MassItems      []MassItemSpec    `json:"mass_items,omitempty"`
}

// ComponentPlacement is an alias for HardwareItem for generic vehicle packaging APIs.
type ComponentPlacement = HardwareItem

// HardwareItem represents a placed instance of a hardware subsystem in CAD
// coordinates (+X aft, +Y right, +Z up, SI meters).
type HardwareItem struct {
	ID             string      `json:"id"`
	CatalogID      string      `json:"catalog_id"`
	Name           string      `json:"name"`
	Category       Category    `json:"category"`
	Mount          MountType   `json:"mount"`
	Symmetric      bool        `json:"symmetric"`
	PositionCAD    math3d.Vec3 `json:"position_cad"`
	RotationDeg    math3d.Vec3 `json:"rotation_deg,omitempty"`
	LengthM        float64     `json:"length_m"`
	WidthM         float64     `json:"width_m"`
	HeightM        float64     `json:"height_m"`
	DryMassKg      float64     `json:"dry_mass_kg"`
	FuelCapacityKg float64     `json:"fuel_capacity_kg"`
	FuelFraction   float64     `json:"fuel_fraction"`
	ThrustSLkN     float64     `json:"thrust_sl_kn"`
	PowerGenKW     float64     `json:"power_gen_kw"`
	PowerDrawKW    float64     `json:"power_draw_kw"`
	HeatRejectKW   float64     `json:"heat_reject_kw"`
	CoolingCapKW   float64     `json:"cooling_cap_kw"`
	DragAreaM2     float64     `json:"drag_area_m2"`
	RCSBoostDBsm   float64     `json:"rcs_boost_dbsm"`
	CaptureAreaM2  float64     `json:"capture_area_m2,omitempty"`
	DuctBendDeg    float64     `json:"duct_bend_deg,omitempty"`
}

// InstanceCount returns 2 if Symmetric is true and |PositionCAD.Y| > 1e-4, else 1.
func (it HardwareItem) InstanceCount() int {
	if it.Symmetric && math.Abs(it.PositionCAD.Y) > 1e-4 {
		return 2
	}
	return 1
}

// InstanceCenters returns the 1 or 2 CAD centers for this item.
func (it HardwareItem) InstanceCenters() []math3d.Vec3 {
	if it.InstanceCount() == 2 {
		p := it.PositionCAD
		return []math3d.Vec3{p, {X: p.X, Y: -p.Y, Z: p.Z}}
	}
	return []math3d.Vec3{it.PositionCAD}
}

// RotatePointEulerDeg rotates point p by Euler XYZ angles (Roll X, Pitch Y, Yaw Z) in degrees.
func RotatePointEulerDeg(p, rotDeg math3d.Vec3) math3d.Vec3 {
	if rotDeg.X == 0 && rotDeg.Y == 0 && rotDeg.Z == 0 {
		return p
	}
	const d2r = math.Pi / 180.0
	sx, cx := math.Sincos(rotDeg.X * d2r)
	sy, cy := math.Sincos(rotDeg.Y * d2r)
	sz, cz := math.Sincos(rotDeg.Z * d2r)

	// Roll (X)
	y1 := p.Y*cx - p.Z*sx
	z1 := p.Y*sx + p.Z*cx
	x1 := p.X

	// Pitch (Y)
	x2 := x1*cy + z1*sy
	z2 := -x1*sy + z1*cy
	y2 := y1

	// Yaw (Z)
	x3 := x2*cz - y2*sz
	y3 := x2*sz + y2*cz
	return math3d.Vec3{X: x3, Y: y3, Z: z2}
}

func rotatedBoxCornersEulerDeg(center, half, rotDeg math3d.Vec3) [8]math3d.Vec3 {
	signs := [8][3]float64{
		{-1, -1, -1}, {+1, -1, -1}, {-1, +1, -1}, {+1, +1, -1},
		{-1, -1, +1}, {+1, -1, +1}, {-1, +1, +1}, {+1, +1, +1},
	}
	var out [8]math3d.Vec3
	for i, s := range signs {
		local := math3d.Vec3{X: s[0] * half.X, Y: s[1] * half.Y, Z: s[2] * half.Z}
		out[i] = center.Add(RotatePointEulerDeg(local, rotDeg))
	}
	return out
}

func rotatedBBoxEulerDeg(center, half, rotDeg math3d.Vec3) math3d.BBox3 {
	corners := rotatedBoxCornersEulerDeg(center, half, rotDeg)
	bb := math3d.EmptyBBox3()
	for _, c := range corners {
		bb.Expand(c)
	}
	return bb
}

// InstanceRotations returns the 1 or 2 Euler XYZ rotation vectors (degrees) for this item.
func (it HardwareItem) InstanceRotations() []math3d.Vec3 {
	r := it.RotationDeg
	if it.InstanceCount() == 2 {
		return []math3d.Vec3{r, {X: -r.X, Y: r.Y, Z: -r.Z}}
	}
	return []math3d.Vec3{r}
}

// InstanceOBBCorners returns the 8 rotated world-space corners for each placed instance.
func (it HardwareItem) InstanceOBBCorners() [][8]math3d.Vec3 {
	centers := it.InstanceCenters()
	rots := it.InstanceRotations()
	half := math3d.Vec3{
		X: 0.5 * math.Abs(it.LengthM),
		Y: 0.5 * math.Abs(it.WidthM),
		Z: 0.5 * math.Abs(it.HeightM),
	}
	out := make([][8]math3d.Vec3, len(centers))
	for i, c := range centers {
		out[i] = rotatedBoxCornersEulerDeg(c, half, rots[i])
	}
	return out
}

// RotatedAABB returns the 1 or 2 tight world-space AABBs enclosing each rotated instance.
func (it HardwareItem) RotatedAABB() []math3d.BBox3 {
	centers := it.InstanceCenters()
	rots := it.InstanceRotations()
	half := math3d.Vec3{
		X: 0.5 * math.Abs(it.LengthM),
		Y: 0.5 * math.Abs(it.WidthM),
		Z: 0.5 * math.Abs(it.HeightM),
	}
	out := make([]math3d.BBox3, len(centers))
	for i, c := range centers {
		out[i] = rotatedBBoxEulerDeg(c, half, rots[i])
	}
	return out
}

// InstanceBBoxes returns the 1 or 2 axis-aligned bounding boxes for this item.
func (it HardwareItem) InstanceBBoxes() []math3d.BBox3 {
	return it.RotatedAABB()
}

// HardwareLayout holds the complete internal & external hardware packaging of a vehicle.
type HardwareLayout struct {
	Items        []HardwareItem `json:"items"`
	FuelFraction float64        `json:"fuel_fraction"`
}

// Clone returns a deep copy of the HardwareLayout.
func (l *HardwareLayout) Clone() *HardwareLayout {
	if l == nil {
		return &HardwareLayout{FuelFraction: 1.0}
	}
	cp := &HardwareLayout{
		Items:        make([]HardwareItem, len(l.Items)),
		FuelFraction: l.FuelFraction,
	}
	copy(cp.Items, l.Items)
	return cp
}

// AddFromCatalog instantiates a catalog entry at posCAD and appends it to the layout.
func (l *HardwareLayout) AddFromCatalog(catalogID, instanceID string, posCAD math3d.Vec3, symmetric bool) (*HardwareItem, error) {
	if l == nil {
		return nil, fmt.Errorf("hardware: nil layout")
	}
	entry, ok := Lookup(catalogID)
	if !ok {
		return nil, fmt.Errorf("hardware: unknown catalog id %q", catalogID)
	}
	id := strings.TrimSpace(instanceID)
	if id == "" {
		id = fmt.Sprintf("%s_%d", entry.ID, len(l.Items)+1)
	}
	fuelFrac := l.FuelFraction
	if fuelFrac <= 0 && entry.FuelCapacityKg > 0 {
		fuelFrac = 1.0
	}
	if fuelFrac > 1.0 {
		fuelFrac = 1.0
	}
	item := HardwareItem{
		ID:             id,
		CatalogID:      entry.ID,
		Name:           entry.Name,
		Category:       entry.Category,
		Mount:          entry.Mount,
		Symmetric:      symmetric,
		PositionCAD:    posCAD,
		LengthM:        entry.LengthM,
		WidthM:         entry.WidthM,
		HeightM:        entry.HeightM,
		DryMassKg:      entry.DryMassKg,
		FuelCapacityKg: entry.FuelCapacityKg,
		FuelFraction:   fuelFrac,
		ThrustSLkN:     entry.ThrustSLkN,
		PowerGenKW:     entry.PowerGenKW,
		PowerDrawKW:    entry.PowerDrawKW,
		HeatRejectKW:   entry.HeatRejectKW,
		CoolingCapKW:   entry.CoolingCapKW,
		DragAreaM2:     entry.DragAreaM2,
		RCSBoostDBsm:   entry.RCSBoostDBsm,
		CaptureAreaM2:  entry.CaptureAreaM2,
		DuctBendDeg:    entry.DuctBendDeg,
	}
	l.Items = append(l.Items, item)
	return &l.Items[len(l.Items)-1], nil
}

// Remove deletes the HardwareItem with the given ID. Returns true if removed.
func (l *HardwareLayout) Remove(id string) bool {
	if l == nil {
		return false
	}
	for i := range l.Items {
		if l.Items[i].ID == id {
			l.Items = append(l.Items[:i], l.Items[i+1:]...)
			return true
		}
	}
	return false
}

// Clear removes all placed items from the layout.
func (l *HardwareLayout) Clear() {
	if l == nil {
		return
	}
	l.Items = []HardwareItem{}
}

// TotalThrustN returns the summed sea-level static thrust (N) across all placed
// propulsion hardware items, accounting for symmetric twins.
func (l *HardwareLayout) TotalThrustN() float64 {
	if l == nil {
		return 0
	}
	var total float64
	for _, it := range l.Items {
		if isFinite(it.ThrustSLkN) && it.ThrustSLkN > 0 {
			total += it.ThrustSLkN * 1000.0 * float64(it.InstanceCount())
		}
	}
	return total
}

// Move translates the HardwareItem with the given ID by delta in CAD coordinates.
func (l *HardwareLayout) Move(id string, delta math3d.Vec3) bool {
	if l == nil {
		return false
	}
	for i := range l.Items {
		if l.Items[i].ID == id {
			l.Items[i].PositionCAD = l.Items[i].PositionCAD.Add(delta)
			return true
		}
	}
	return false
}

// Find returns a pointer to the HardwareItem with the given ID, or nil.
func (l *HardwareLayout) Find(id string) *HardwareItem {
	if l == nil {
		return nil
	}
	for i := range l.Items {
		if l.Items[i].ID == id {
			return &l.Items[i]
		}
	}
	return nil
}

type bodySectionEval struct {
	originY float64
	centerZ float64
	halfW   float64
	halfH   float64
	expTop  float64
	expBot  float64
	valid   bool
}

func evalBodyAt(b BodyEnvelope, x float64) bodySectionEval {
	if len(b.Sections) < 2 {
		return bodySectionEval{}
	}
	xLocal := x - b.OriginCAD.X
	secs := b.Sections
	if xLocal < secs[0].StationX-1e-6 || xLocal > secs[len(secs)-1].StationX+1e-6 {
		return bodySectionEval{}
	}
	idx := 0
	for i := 0; i < len(secs)-1; i++ {
		if xLocal >= secs[i].StationX-1e-9 && xLocal <= secs[i+1].StationX+1e-9 {
			idx = i
			break
		}
	}
	s0, s1 := secs[idx], secs[idx+1]
	dx := s1.StationX - s0.StationX
	t := 0.0
	if math.Abs(dx) > 1e-9 {
		t = clampFloat((xLocal-s0.StationX)/dx, 0, 1)
	}
	eTop0, eTop1 := s0.ExpTop, s1.ExpTop
	if eTop0 <= 0 {
		eTop0 = 2.0
	}
	if eTop1 <= 0 {
		eTop1 = 2.0
	}
	eBot0, eBot1 := s0.ExpBot, s1.ExpBot
	if eBot0 <= 0 {
		eBot0 = 2.0
	}
	if eBot1 <= 0 {
		eBot1 = 2.0
	}
	return bodySectionEval{
		originY: b.OriginCAD.Y,
		centerZ: b.OriginCAD.Z + s0.CenterZ + t*(s1.CenterZ-s0.CenterZ),
		halfW:   0.5 * (s0.Width + t*(s1.Width-s0.Width)),
		halfH:   0.5 * (s0.Height + t*(s1.Height-s0.Height)),
		expTop:  eTop0 + t*(eTop1-eTop0),
		expBot:  eBot0 + t*(eBot1-eBot0),
		valid:   true,
	}
}

func pointInsideBody(b BodyEnvelope, p math3d.Vec3, clearance float64) bool {
	ev := evalBodyAt(b, p.X)
	if !ev.valid {
		return false
	}
	a := ev.halfW - clearance
	bh := ev.halfH - clearance
	if a <= 1e-4 || bh <= 1e-4 {
		return false
	}
	dy := math.Abs(p.Y - ev.originY)
	dz := p.Z - ev.centerZ
	exp := ev.expTop
	if dz < 0 {
		exp = ev.expBot
	}
	if exp < 1.0 {
		exp = 1.0
	}
	norm := math.Pow(dy/a, exp) + math.Pow(math.Abs(dz)/bh, exp)
	return norm <= 1.0+1e-6
}

func maxHalfZAtY(ev bodySectionEval, absDY, clearance float64, upper bool) float64 {
	a := ev.halfW - clearance
	b := ev.halfH - clearance
	if a <= 1e-4 || b <= 1e-4 || absDY >= a {
		return 0
	}
	exp := ev.expTop
	if !upper {
		exp = ev.expBot
	}
	if exp < 1.0 {
		exp = 1.0
	}
	rem := 1.0 - math.Pow(absDY/a, exp)
	if rem <= 0 {
		return 0
	}
	return b * math.Pow(rem, 1.0/exp)
}

func primaryBodyBounds(env *Envelope) (BodyEnvelope, float64, float64, float64, bool) {
	if env == nil || len(env.Bodies) == 0 {
		return BodyEnvelope{}, 0, 0, 0, false
	}
	bestIdx := 0
	bestLen := -1.0
	for i, f := range env.Bodies {
		if len(f.Sections) < 2 {
			continue
		}
		l := math.Abs(f.Sections[len(f.Sections)-1].StationX - f.Sections[0].StationX)
		if l > bestLen {
			bestLen = l
			bestIdx = i
		}
	}
	f := env.Bodies[bestIdx]
	if len(f.Sections) < 2 || bestLen <= 1e-4 {
		return BodyEnvelope{}, 0, 0, 0, false
	}
	x0 := f.OriginCAD.X + f.Sections[0].StationX
	x1 := f.OriginCAD.X + f.Sections[len(f.Sections)-1].StationX
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	return f, x0, x1, x1 - x0, true
}

// FitItemInBody places a catalog item inside the body axial zone [xMin, xMax]
// automatically sizing L/W/H so every corner clears the body superellipse by margin.
func FitItemInBody(
	b BodyEnvelope,
	catalogID, instanceID string,
	xMin, xMax float64,
	yCenter float64,
	symmetric bool,
	zFrac float64,
	desiredScale float64,
	margin float64,
) (HardwareItem, bool) {
	entry, ok := Lookup(catalogID)
	if !ok || xMax <= xMin+0.05 {
		return HardwareItem{}, false
	}
	xCenter := 0.5 * (xMin + xMax)
	availLen := xMax - xMin

	const nSamples = 7
	minHalfW := math.Inf(1)
	var evals [nSamples]bodySectionEval
	for i := 0; i < nSamples; i++ {
		x := xMin + (xMax-xMin)*float64(i)/float64(nSamples-1)
		ev := evalBodyAt(b, x)
		if !ev.valid {
			return HardwareItem{}, false
		}
		evals[i] = ev
		if ev.halfW < minHalfW {
			minHalfW = ev.halfW
		}
	}
	if minHalfW <= margin+0.04 {
		return HardwareItem{}, false
	}

	L := math.Min(entry.LengthM*desiredScale, availLen)
	if L < 0.08 {
		L = availLen * 0.9
	}

	var W float64
	if symmetric {
		gapHalf := 0.03
		availW := (minHalfW - margin) - gapHalf
		if availW <= 0.06 {
			return HardwareItem{}, false
		}
		W = math.Min(entry.WidthM*desiredScale, availW*0.82)
		if W < 0.06 {
			W = availW * 0.75
		}
		yMin := gapHalf + 0.5*W
		yMax := (minHalfW - margin) - 0.5*W
		if yMax < yMin {
			W = math.Max(0.05, availW*0.7)
			yMin = gapHalf + 0.5*W
			yMax = (minHalfW - margin) - 0.5*W
		}
		if yCenter < yMin {
			yCenter = yMin
		}
		if yCenter > yMax {
			yCenter = 0.5 * (yMin + yMax)
		}
	} else {
		availW := 2.0 * (minHalfW - margin)
		W = math.Min(entry.WidthM*desiredScale, availW*0.78)
		if W < 0.06 {
			W = availW * 0.70
		}
		yCenter = b.OriginCAD.Y
	}

	outerAbsY := math.Abs(yCenter-b.OriginCAD.Y) + 0.5*W
	zTopLim, zBotLim := math.Inf(1), math.Inf(-1)
	for _, ev := range evals {
		topH := maxHalfZAtY(ev, outerAbsY, margin, true)
		botH := maxHalfZAtY(ev, outerAbsY, margin, false)
		if ev.centerZ+topH < zTopLim {
			zTopLim = ev.centerZ + topH
		}
		if ev.centerZ-botH > zBotLim {
			zBotLim = ev.centerZ - botH
		}
	}
	availH := zTopLim - zBotLim
	if availH <= 0.06 {
		W *= 0.65
		if symmetric {
			yCenter = 0.03 + 0.5*W
		}
		outerAbsY = math.Abs(yCenter-b.OriginCAD.Y) + 0.5*W
		zTopLim, zBotLim = math.Inf(1), math.Inf(-1)
		for _, ev := range evals {
			topH := maxHalfZAtY(ev, outerAbsY, margin, true)
			botH := maxHalfZAtY(ev, outerAbsY, margin, false)
			if ev.centerZ+topH < zTopLim {
				zTopLim = ev.centerZ + topH
			}
			if ev.centerZ-botH > zBotLim {
				zBotLim = ev.centerZ - botH
			}
		}
		availH = zTopLim - zBotLim
		if availH <= 0.05 {
			return HardwareItem{}, false
		}
	}

	H := math.Min(entry.HeightM*desiredScale, availH*0.86)
	if H < 0.05 {
		H = availH * 0.80
	}
	zLo := zBotLim + 0.5*H
	zHi := zTopLim - 0.5*H
	zCenter := 0.5 * (zLo + zHi)
	if zHi > zLo {
		u := clampFloat(0.5*(zFrac+1.0), 0, 1)
		zCenter = zLo + u*(zHi-zLo)
	}

	return HardwareItem{
		ID:             instanceID,
		CatalogID:      entry.ID,
		Name:           entry.Name,
		Category:       entry.Category,
		Mount:          MountInternal,
		Symmetric:      symmetric,
		PositionCAD:    math3d.Vec3{X: xCenter, Y: yCenter, Z: zCenter},
		LengthM:        L,
		WidthM:         W,
		HeightM:        H,
		DryMassKg:      entry.DryMassKg,
		FuelCapacityKg: entry.FuelCapacityKg,
		FuelFraction:   1.0,
		ThrustSLkN:     entry.ThrustSLkN,
		PowerGenKW:     entry.PowerGenKW,
		PowerDrawKW:    entry.PowerDrawKW,
		HeatRejectKW:   entry.HeatRejectKW,
		CoolingCapKW:   entry.CoolingCapKW,
		DragAreaM2:     entry.DragAreaM2,
		RCSBoostDBsm:   entry.RCSBoostDBsm,
		CaptureAreaM2:  entry.CaptureAreaM2,
		DuctBendDeg:    entry.DuctBendDeg,
	}, true
}

// DefaultLayoutForEnvelope generates a zero-protrusion, zero-clash default
// internal/propulsion/fuel/avionics layout scaled to env's primary body.
func DefaultLayoutForEnvelope(env *Envelope) *HardwareLayout {
	layout := &HardwareLayout{FuelFraction: 1.0}
	if env == nil {
		return layout
	}
	f, x0, _, fLen, hasFuse := primaryBodyBounds(env)
	if !hasFuse {
		return layout
	}

	idLower := strings.ToLower(env.ID + " " + env.Name + " " + env.Classification + " " + strings.Join(env.Tags, " "))
	is5thGen := strings.Contains(idLower, "5th") || strings.Contains(idLower, "stealth") || strings.Contains(idLower, "ref5")
	isAirliner := strings.Contains(idLower, "airliner") || strings.Contains(idLower, "747") || fLen > 30.0
	isUAV := strings.Contains(idLower, "uav") || strings.Contains(idLower, "hale") || strings.Contains(idLower, "drone")
	isGA := strings.Contains(idLower, "ga") || strings.Contains(idLower, "c172") || (fLen < 10.5 && !isUAV && !is5thGen)
	isFighter := !isAirliner && !isUAV && !isGA && (is5thGen || strings.Contains(idLower, "fighter") || strings.Contains(idLower, "f16") || strings.Contains(idLower, "f-16"))

	margin := math.Max(0.03, math.Min(0.08, fLen*0.004))
	civilFallback := map[string]string{
		"aesa_an_apg_77":        "sensor_fairing_eo",
		"eots_irst_turret":      "camera_gimbal_stabilized",
		"iwb_main_bay":          "payload_pod_standard",
		"tvc_2d_stealth_nozzle": "axisym_ab_nozzle",
	}
	addFitted := func(catID, instID string, fStart, fEnd, yOff float64, sym bool, zFrac, scale float64) *HardwareItem {
		if _, ok := Lookup(catID); !ok {
			if fb, has := civilFallback[catID]; has {
				catID = fb
			}
		}
		it, ok := FitItemInBody(f, catID, instID, x0+fStart*fLen, x0+fEnd*fLen, yOff, sym, zFrac, scale, margin)
		if !ok {
			return nil
		}
		layout.Items = append(layout.Items, it)
		return &layout.Items[len(layout.Items)-1]
	}

	switch {
	case is5thGen:
		addFitted("aesa_an_apg_77", "nose_aesa_radar", 0.08, 0.145, 0, false, 0.0, 1.0)
		addFitted("eots_irst_turret", "nose_eots", 0.155, 0.195, 0, false, -0.5, 1.0)
		addFitted("aces_ii_cockpit", "pilot_cockpit", 0.205, 0.315, 0, false, 0.25, 1.0)
		addFitted("retractable_nose_gear_bay", "nose_gear_bay", 0.325, 0.395, 0, false, -0.45, 1.0)
		addFitted("avionics_ecs_rack", "avionics_ecs", 0.405, 0.465, 0, false, 0.15, 1.0)
		addFitted("dsi_s_duct", "s_duct_inlet", 0.475, 0.615, 0.65, true, 0.0, 0.85)
		addFitted("fuselage_conformal_tank", "fwd_fuel_tank", 0.625, 0.705, 0, false, 0.0, 1.0)
		addFitted("iwb_main_bay", "main_weapons_bay", 0.715, 0.765, 0, false, -0.25, 0.9)
		addFitted("f119_pw_100", "main_engine", 0.775, 0.905, 0.62, true, 0.0, 0.92)
		addFitted("tvc_2d_stealth_nozzle", "tvc_nozzle", 0.915, 0.975, 0.60, true, 0.0, 0.88)

	case isFighter:
		addFitted("aesa_an_apg_77", "nose_aesa_radar", 0.09, 0.15, 0, false, 0.0, 0.85)
		addFitted("aces_ii_cockpit", "pilot_cockpit", 0.16, 0.28, 0, false, 0.20, 0.95)
		addFitted("retractable_nose_gear_bay", "nose_gear_bay", 0.29, 0.35, 0, false, -0.40, 0.90)
		addFitted("avionics_ecs_rack", "avionics_ecs", 0.36, 0.42, 0, false, 0.10, 0.95)
		addFitted("intake_duct_pitot", "chin_intake_duct", 0.43, 0.52, 0, false, -0.25, 0.90)
		addFitted("fuselage_conformal_tank", "main_fuel_tank", 0.53, 0.62, 0, false, 0.0, 0.95)
		addFitted("retractable_main_gear_bay", "main_gear_bay", 0.63, 0.69, 0.35, true, -0.35, 0.85)
		addFitted("f110_ge_129", "main_engine", 0.70, 0.91, 0, false, 0.0, 0.95)
		addFitted("axisym_ab_nozzle", "exhaust_nozzle", 0.915, 0.998, 0, false, 0.0, 0.98)

	case isAirliner:
		addFitted("aesa_an_apg_77", "weather_radar", 0.03, 0.06, 0, false, 0.0, 1.4)
		addFitted("aces_ii_cockpit", "flight_deck", 0.08, 0.14, 0, false, 0.35, 2.0)
		addFitted("retractable_nose_gear_bay", "nose_gear_bay", 0.15, 0.20, 0, false, -0.55, 1.8)
		addFitted("avionics_ecs_rack", "avionics_ecs", 0.22, 0.28, 0, false, -0.20, 2.0)
		if tank := addFitted("fuselage_conformal_tank", "center_fuel_tank", 0.35, 0.55, 0, false, -0.25, 3.0); tank != nil {
			tank.FuelCapacityKg = 48000.0
			tank.DryMassKg = 1850.0
			tank.CoolingCapKW = 120.0
		}
		addFitted("retractable_main_gear_bay", "main_gear_bay", 0.58, 0.66, 1.4, true, -0.45, 2.0)
		if len(env.Nacelles) > 0 {
			for i, nac := range env.Nacelles {
				center := math3d.Vec3{X: nac.OriginCAD.X + 0.5*nac.Length, Y: nac.OriginCAD.Y, Z: nac.OriginCAD.Z}
				if it, err := layout.AddFromCatalog("cfm56_7b", fmt.Sprintf("wing_engine_%d", i+1), center, nac.Symmetric); err == nil {
					it.Mount = MountExternal
					it.LengthM = math.Max(nac.Length*0.85, 2.5)
					it.WidthM = math.Max(nac.MaxDia*0.85, 1.8)
					it.HeightM = it.WidthM
					it.ThrustSLkN = 209.0
					it.DryMassKg = 3850.0
				}
			}
		} else {
			_, _ = layout.AddFromCatalog("cfm56_7b", "wing_engine_inb", math3d.Vec3{X: x0 + 0.40*fLen, Y: 10.5, Z: -2.2}, true)
		}

	case isUAV:
		addFitted("aesa_an_apg_77", "satcom_sar_payload", 0.08, 0.15, 0, false, 0.1, 0.85)
		addFitted("retractable_nose_gear_bay", "nose_gear_bay", 0.16, 0.24, 0, false, -0.4, 0.80)
		addFitted("avionics_ecs_rack", "mission_avionics_ecs", 0.25, 0.33, 0, false, 0.0, 0.90)
		addFitted("solid_state_battery_pack", "hv_battery_pack", 0.34, 0.41, 0, false, -0.2, 0.90)
		addFitted("intake_duct_cheek", "dorsal_intake_duct", 0.42, 0.50, 0, false, 0.2, 0.85)
		addFitted("fuselage_conformal_tank", "main_fuel_tank", 0.51, 0.63, 0, false, 0.0, 0.95)
		addFitted("retractable_main_gear_bay", "main_gear_bay", 0.64, 0.70, 0.22, true, -0.35, 0.75)
		addFitted("ej200", "hale_turbofan", 0.72, 0.92, 0, false, 0.0, 0.75)

	case isGA:
		if eng := addFitted("pt6a_67", "nose_engine", 0.08, 0.24, 0, false, 0.0, 0.85); eng != nil {
			eng.PowerGenKW = 24.0
		}
		addFitted("intake_duct_pitot", "cowl_intake_duct", 0.25, 0.31, 0, false, -0.2, 0.35)
		if av := addFitted("avionics_ecs_rack", "avionics_stack", 0.32, 0.38, 0, false, 0.0, 0.65); av != nil {
			av.PowerDrawKW = 4.0
			av.HeatRejectKW = 2.5
			av.CoolingCapKW = 25.0
		}
		addFitted("aces_ii_cockpit", "cabin_cockpit", 0.40, 0.56, 0, false, 0.05, 0.85)
		if tank := addFitted("fuselage_conformal_tank", "aft_fuel_tank", 0.58, 0.72, 0, false, 0.0, 0.70); tank != nil {
			tank.FuelCapacityKg = 180.0
			tank.DryMassKg = 25.0
		}
		addFitted("retractable_main_gear_bay", "main_gear_bay", 0.74, 0.84, 0, false, -0.25, 0.60)

	default:
		if eng := addFitted("ej200", "main_engine", 0.68, 0.90, 0, false, 0.0, 0.85); eng != nil {
			eng.PowerGenKW = 50.0
		}
		addFitted("aces_ii_cockpit", "cockpit_bay", 0.16, 0.30, 0, false, 0.15, 0.85)
		addFitted("avionics_ecs_rack", "avionics_ecs", 0.32, 0.41, 0, false, 0.0, 0.85)
		addFitted("intake_duct_cheek", "intake_duct", 0.43, 0.51, 0, false, 0.0, 0.85)
		addFitted("fuselage_conformal_tank", "main_fuel_tank", 0.53, 0.66, 0, false, 0.0, 0.85)
	}

	for i := range layout.Items {
		layout.Items[i].FuelFraction = layout.FuelFraction
	}
	return layout
}
