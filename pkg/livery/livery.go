// Package livery provides aerospace paint schemes, component material
// assignments, squadron/airline markings, procedural vector decals, custom
// PNG logo support, and 3D surface projection evaluation for Aperture.
package livery

import (
	"image/color"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Decal kind identifiers.
const (
	DecalStarAndBarsLowVis = "star_and_bars_lowvis"
	DecalStarAndBarsHiVis  = "star_and_bars_hivis"
	DecalRoundelTactical   = "roundel_tactical"
	DecalTailChevron       = "tail_chevron"
	DecalDangerIntake      = "danger_intake"
	DecalTailSerial        = "tail_serial"
	DecalAirlineStripe     = "airline_stripe"
	DecalCustomPNGLogo     = "custom_png_logo"
)

// Target 3D aircraft surface identifiers for planar decal projection.
const (
	SurfaceFuselageSide = "fuselage_side"
	SurfaceWingUpper    = "wing_upper"
	SurfaceWingLower    = "wing_lower"
	SurfaceTailFin      = "tail_fin"
)

// DecalSpec defines a single exterior marking, insignia, serial number,
// cheatline, or custom PNG company/squadron logo projected onto the aircraft.
type DecalSpec struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Surface     string      `json:"surface"`
	AnchorCAD   math3d.Vec3 `json:"anchor_cad"`
	SizeM       [2]float64  `json:"size_m"` // [width, height] in CAD meters
	RotationDeg float64     `json:"rotation_deg"`
	MirrorLR    bool        `json:"mirror_lr"`
	Tint        color.RGBA  `json:"tint"`
	Opacity     float32     `json:"opacity"`
	Text        string      `json:"text,omitempty"`
	CustomPNG   []byte      `json:"custom_png,omitempty"`
}

// LiverySpec defines the complete exterior material, paint scheme, and marking
// configuration of an aircraft.
type LiverySpec struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	BaseScheme         string            `json:"base_scheme"`
	ComponentMaterials map[string]string `json:"component_materials"`
	AccentColor        color.RGBA        `json:"accent_color"`
	TailNumber         string            `json:"tail_number"`
	AirlineOrSquadron  string            `json:"airline_or_squadron"`
	Decals             []DecalSpec       `json:"decals"`
}

// Clone returns a deep copy of the LiverySpec so callers can customize presets
// without mutating shared slices or maps.
func (l LiverySpec) Clone() LiverySpec {
	out := l
	if l.ComponentMaterials != nil {
		out.ComponentMaterials = make(map[string]string, len(l.ComponentMaterials))
		for k, v := range l.ComponentMaterials {
			out.ComponentMaterials[k] = v
		}
	}
	if len(l.Decals) > 0 {
		out.Decals = make([]DecalSpec, len(l.Decals))
		for i, d := range l.Decals {
			if len(d.CustomPNG) > 0 {
				cp := make([]byte, len(d.CustomPNG))
				copy(cp, d.CustomPNG)
				d.CustomPNG = cp
			}
			out.Decals[i] = d
		}
	}
	return out
}

// Presets returns all 6 built-in aerospace livery presets in deterministic order.
func Presets() []LiverySpec {
	return []LiverySpec{
		{
			ID:                "have_glass_v",
			Name:              "Have Glass V Stealth Fighter",
			BaseScheme:        "FS 36170 Low-Observable Metallic RAM",
			AccentColor:       color.RGBA{R: 110, G: 118, B: 128, A: 255},
			TailNumber:        "AF 26-001",
			AirlineOrSquadron: "422 TES",
			ComponentMaterials: map[string]string{
				"fuselage":  "have_glass_v",
				"main_wing": "have_glass_v",
				"lerx":      "have_glass_v",
				"hstab":     "have_glass_v",
				"vstab":     "have_glass_v",
				"vtail":     "have_glass_v",
				"canopy":    "ito_gold_canopy",
				"radome":    "quartz_radome",
				"aft_deck":  "ti_6al_4v_raw",
			},
			Decals: []DecalSpec{
				{
					ID:        "insignia_fuselage",
					Kind:      DecalStarAndBarsLowVis,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 7.4, Y: 0.0, Z: 0.12},
					SizeM:     [2]float64{1.9, 0.95},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 124, G: 132, B: 142, A: 255},
					Opacity:   0.85,
				},
				{
					ID:        "insignia_wing",
					Kind:      DecalStarAndBarsLowVis,
					Surface:   SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 8.6, Y: 2.8, Z: 0.0},
					SizeM:     [2]float64{1.8, 0.95},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 124, G: 132, B: 142, A: 255},
					Opacity:   0.85,
				},
				{
					ID:        "intake_danger",
					Kind:      DecalDangerIntake,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 5.0, Y: 0.0, Z: 0.05},
					SizeM:     [2]float64{0.95, 0.45},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 148, G: 152, B: 158, A: 255},
					Opacity:   0.80,
				},
				{
					ID:        "tail_serial",
					Kind:      DecalTailSerial,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 12.8, Y: 0.0, Z: 1.45},
					SizeM:     [2]float64{1.7, 0.55},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 136, G: 144, B: 154, A: 255},
					Opacity:   0.88,
					Text:      "AF 26-001",
				},
			},
		},
		{
			ID:                "compass_ghost",
			Name:              "Air Superiority Compass Ghost",
			BaseScheme:        "FS 36375 / FS 36118 Two-Tone Air Superiority",
			AccentColor:       color.RGBA{R: 88, G: 102, B: 118, A: 255},
			TailNumber:        "AF 26-104",
			AirlineOrSquadron: "1ST FW",
			ComponentMaterials: map[string]string{
				"fuselage":  "tactical_ghost_gray",
				"main_wing": "tactical_ghost_gray",
				"lerx":      "tactical_ghost_gray",
				"hstab":     "tactical_ghost_gray",
				"vstab":     "tactical_ghost_gray",
				"vtail":     "tactical_ghost_gray",
				"canopy":    "ito_gold_canopy",
				"radome":    "quartz_radome",
				"aft_deck":  "ti_6al_4v_raw",
			},
			Decals: []DecalSpec{
				{
					ID:        "insignia_fuselage",
					Kind:      DecalStarAndBarsHiVis,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 7.4, Y: 0.0, Z: 0.12},
					SizeM:     [2]float64{1.9, 0.95},
					MirrorLR:  true,
					Opacity:   0.95,
				},
				{
					ID:        "insignia_wing",
					Kind:      DecalStarAndBarsHiVis,
					Surface:   SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 8.6, Y: 2.8, Z: 0.0},
					SizeM:     [2]float64{1.8, 0.95},
					MirrorLR:  true,
					Opacity:   0.95,
				},
				{
					ID:        "intake_danger",
					Kind:      DecalDangerIntake,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 4.9, Y: 0.0, Z: 0.05},
					SizeM:     [2]float64{0.95, 0.45},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 215, G: 42, B: 38, A: 255},
					Opacity:   0.95,
				},
				{
					ID:        "tail_flash",
					Kind:      DecalTailChevron,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 12.6, Y: 0.0, Z: 2.1},
					SizeM:     [2]float64{1.8, 0.65},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 224, G: 178, B: 32, A: 255},
					Opacity:   0.92,
				},
				{
					ID:        "tail_serial",
					Kind:      DecalTailSerial,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 12.6, Y: 0.0, Z: 1.35},
					SizeM:     [2]float64{1.7, 0.55},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 32, G: 38, B: 46, A: 255},
					Opacity:   0.92,
					Text:      "AF 26-104",
				},
			},
		},
		{
			ID:                "raptor_metallic",
			Name:              "Raptor Metallic LO",
			BaseScheme:        "FS 36251 Anti-Glint Silver-Gray Metallic RAM",
			AccentColor:       color.RGBA{R: 158, G: 168, B: 180, A: 255},
			TailNumber:        "AF 26-022",
			AirlineOrSquadron: "94 FS",
			ComponentMaterials: map[string]string{
				"fuselage":  "raptor_metallic_ram",
				"main_wing": "raptor_metallic_ram",
				"lerx":      "raptor_metallic_ram",
				"hstab":     "raptor_metallic_ram",
				"vstab":     "raptor_metallic_ram",
				"vtail":     "raptor_metallic_ram",
				"canopy":    "ito_gold_canopy",
				"radome":    "quartz_radome",
				"aft_deck":  "ti_6al_4v_raw",
			},
			Decals: []DecalSpec{
				{
					ID:        "roundel_wing",
					Kind:      DecalRoundelTactical,
					Surface:   SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 9.2, Y: 3.1, Z: 0.0},
					SizeM:     [2]float64{1.6, 1.6},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 92, G: 100, B: 112, A: 255},
					Opacity:   0.82,
				},
				{
					ID:        "insignia_fuselage",
					Kind:      DecalStarAndBarsLowVis,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 8.2, Y: 0.0, Z: 0.14},
					SizeM:     [2]float64{2.0, 1.0},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 94, G: 102, B: 114, A: 255},
					Opacity:   0.82,
				},
				{
					ID:        "tail_chevron",
					Kind:      DecalTailChevron,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 14.5, Y: 0.0, Z: 1.8},
					SizeM:     [2]float64{1.7, 0.7},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 84, G: 92, B: 104, A: 255},
					Opacity:   0.80,
				},
				{
					ID:        "tail_serial",
					Kind:      DecalTailSerial,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 14.2, Y: 0.0, Z: 1.1},
					SizeM:     [2]float64{1.7, 0.55},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 78, G: 86, B: 98, A: 255},
					Opacity:   0.86,
					Text:      "AF 26-022",
				},
			},
		},
		{
			ID:                "nasa_flight_test",
			Name:              "NASA / Flight-Test High-Vis",
			BaseScheme:        "FS 17925 Gloss White + FS 12197 High-Vis Orange",
			AccentColor:       color.RGBA{R: 236, G: 92, B: 28, A: 255},
			TailNumber:        "N836NA",
			AirlineOrSquadron: "NASA AFRC",
			ComponentMaterials: map[string]string{
				"fuselage":  "airline_gloss_white",
				"main_wing": "flight_test_orange",
				"lerx":      "airline_gloss_white",
				"hstab":     "flight_test_orange",
				"vstab":     "flight_test_orange",
				"vtail":     "flight_test_orange",
				"canopy":    "ito_gold_canopy",
				"radome":    "quartz_radome",
				"aft_deck":  "ti_6al_4v_raw",
			},
			Decals: []DecalSpec{
				{
					ID:        "cheatline",
					Kind:      DecalAirlineStripe,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 7.5, Y: 0.0, Z: 0.06},
					SizeM:     [2]float64{10.5, 0.65},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 16, G: 78, B: 162, A: 255},
					Opacity:   0.95,
				},
				{
					ID:        "wing_roundel",
					Kind:      DecalRoundelTactical,
					Surface:   SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 8.6, Y: 2.8, Z: 0.0},
					SizeM:     [2]float64{1.6, 1.6},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 245, G: 248, B: 252, A: 255},
					Opacity:   0.95,
				},
				{
					ID:        "intake_danger",
					Kind:      DecalDangerIntake,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 4.8, Y: 0.0, Z: 0.06},
					SizeM:     [2]float64{0.95, 0.45},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 215, G: 38, B: 32, A: 255},
					Opacity:   0.95,
				},
				{
					ID:        "tail_serial",
					Kind:      DecalTailSerial,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 12.6, Y: 0.0, Z: 1.5},
					SizeM:     [2]float64{1.8, 0.58},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 20, G: 28, B: 42, A: 255},
					Opacity:   0.95,
					Text:      "N836NA",
				},
			},
		},
		{
			ID:                "factory_primer",
			Name:              "Aperture Factory Primer",
			BaseScheme:        "MIL-PRF-23377 Zinc Chromate Green + Bare Composite",
			AccentColor:       color.RGBA{R: 134, G: 164, B: 112, A: 255},
			TailNumber:        "X-26A",
			AirlineOrSquadron: "APERTURE FLIGHT TEST",
			ComponentMaterials: map[string]string{
				"fuselage":  "zinc_chromate_primer",
				"main_wing": "cfrp_im7_8552",
				"lerx":      "cfrp_im7_8552",
				"hstab":     "cfrp_im7_8552",
				"vstab":     "zinc_chromate_primer",
				"vtail":     "zinc_chromate_primer",
				"canopy":    "ito_gold_canopy",
				"radome":    "quartz_radome",
				"aft_deck":  "ti_6al_4v_raw",
			},
			Decals: []DecalSpec{
				{
					ID:        "factory_serial_fuselage",
					Kind:      DecalTailSerial,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 7.4, Y: 0.0, Z: 0.10},
					SizeM:     [2]float64{2.2, 0.65},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 26, G: 30, B: 34, A: 255},
					Opacity:   0.92,
					Text:      "X-26A",
				},
				{
					ID:        "intake_danger",
					Kind:      DecalDangerIntake,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 4.8, Y: 0.0, Z: 0.05},
					SizeM:     [2]float64{0.95, 0.45},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 220, G: 44, B: 34, A: 255},
					Opacity:   0.95,
				},
			},
		},
		{
			ID:                "commercial_airline",
			Name:              "Commercial Airline Flagship",
			BaseScheme:        "AMS 3095 Gloss White + Sapphire Cheatline & Tail Emblem",
			AccentColor:       color.RGBA{R: 18, G: 84, B: 178, A: 255},
			TailNumber:        "N26AS",
			AirlineOrSquadron: "APERTURE AIRWAYS",
			ComponentMaterials: map[string]string{
				"fuselage":  "airline_gloss_white",
				"main_wing": "al_2024_polished",
				"lerx":      "al_2024_polished",
				"hstab":     "al_2024_polished",
				"vstab":     "airline_gloss_white",
				"vtail":     "airline_gloss_white",
				"canopy":    "quartz_radome",
				"radome":    "airline_gloss_white",
				"aft_deck":  "al_2024_polished",
			},
			Decals: []DecalSpec{
				{
					ID:        "airline_cheatline",
					Kind:      DecalAirlineStripe,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 7.5, Y: 0.0, Z: 0.08},
					SizeM:     [2]float64{11.0, 0.72},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 18, G: 84, B: 178, A: 255},
					Opacity:   0.96,
				},
				{
					ID:        "tail_emblem",
					Kind:      DecalTailChevron,
					Surface:   SurfaceTailFin,
					AnchorCAD: math3d.Vec3{X: 12.6, Y: 0.0, Z: 1.95},
					SizeM:     [2]float64{2.1, 1.05},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 18, G: 84, B: 178, A: 255},
					Opacity:   0.96,
				},
				{
					ID:        "registration_fuselage",
					Kind:      DecalTailSerial,
					Surface:   SurfaceFuselageSide,
					AnchorCAD: math3d.Vec3{X: 11.2, Y: 0.0, Z: 0.16},
					SizeM:     [2]float64{2.0, 0.55},
					MirrorLR:  true,
					Tint:      color.RGBA{R: 22, G: 32, B: 48, A: 255},
					Opacity:   0.94,
					Text:      "N26AS",
				},
				{
					ID:        "registration_wing",
					Kind:      DecalTailSerial,
					Surface:   SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 8.6, Y: 2.8, Z: 0.0},
					SizeM:     [2]float64{2.0, 0.65},
					MirrorLR:  false,
					Tint:      color.RGBA{R: 22, G: 32, B: 48, A: 255},
					Opacity:   0.92,
					Text:      "N26AS",
				},
			},
		},
	}
}

// PresetByID looks up a built-in livery preset by ID.
func PresetByID(id string) (LiverySpec, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, p := range Presets() {
		if p.ID == want {
			return p, true
		}
	}
	return LiverySpec{}, false
}

// DefaultLivery returns the default industrial machined titanium/graphite finish preset.
func DefaultLivery() LiverySpec {
	p, _ := PresetByID("compass_ghost")
	return p
}

// NormalizeComponentRole maps arbitrary CAD component names (e.g. "chined_fuselage",
// "vtail", "MAIN_WING") to canonical material keys.
func NormalizeComponentRole(compName string) string {
	s := strings.ToLower(strings.TrimSpace(compName))
	switch {
	case s == "":
		return "fuselage"
	case strings.Contains(s, "canopy") || strings.Contains(s, "cockpit"):
		return "canopy"
	case strings.Contains(s, "radome") || strings.Contains(s, "nose"):
		return "radome"
	case strings.Contains(s, "vstab") || strings.Contains(s, "vtail") || strings.Contains(s, "fin"):
		return "vstab"
	case strings.Contains(s, "hstab") || strings.Contains(s, "htail") || strings.Contains(s, "stabilator") || strings.Contains(s, "canard"):
		return "hstab"
	case strings.Contains(s, "lerx") || strings.Contains(s, "strake"):
		return "lerx"
	case strings.Contains(s, "wing"):
		return "main_wing"
	case strings.Contains(s, "fuselage") || strings.Contains(s, "body") || strings.Contains(s, "fus"):
		return "fuselage"
	case strings.Contains(s, "nacelle") || strings.Contains(s, "inlet") || strings.Contains(s, "nozzle"):
		return "aft_deck"
	default:
		return s
	}
}

// ResolveMaterial determines the MaterialSpec for a surface point given the
// active LiverySpec, component name, and bounding-box-relative fuselage zones
// (dielectric radome nose and Ti-6Al-4V aft exhaust deck).
func ResolveMaterial(liv *LiverySpec, compName string, posCAD, normalCAD math3d.Vec3, bbox math3d.BBox3) materials.MaterialSpec {
	role := NormalizeComponentRole(compName)

	// Sub-zone detection on fuselage: nose radome and aft exhaust deck.
	// Canopy glazing is assigned solely to real canopy/cockpit components.
	if role == "fuselage" && !bbox.IsEmpty() {
		acLen := bbox.Max.X - bbox.Min.X
		if acLen > 1e-3 {
			xFrac := (posCAD.X - bbox.Min.X) / acLen
			if xFrac < 0.13 {
				role = "radome"
			} else if xFrac > 0.88 {
				role = "aft_deck"
			}
		}
	}

	if liv != nil && liv.ComponentMaterials != nil {
		if matID, ok := liv.ComponentMaterials[compName]; ok {
			if m, found := materials.Lookup(matID); found {
				return m
			}
		}
		if matID, ok := liv.ComponentMaterials[role]; ok {
			if m, found := materials.Lookup(matID); found {
				return m
			}
		}
		if matID, ok := liv.ComponentMaterials["fuselage"]; ok {
			if m, found := materials.Lookup(matID); found {
				return m
			}
		}
	}
	return materials.DefaultForComponent(role, "fighter")
}
