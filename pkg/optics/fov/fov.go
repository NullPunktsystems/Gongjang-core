package fov

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// FOVShape selects either a rectangular camera/EO pyramid or a circular LiDAR/radar-altimeter cone.
type FOVShape uint8

const (
	FOVRectangular FOVShape = iota
	FOVCircular
)

// CockpitConfig configures civilian pilot eye-point visibility and approach sightline evaluation
// per SAE AS580B and FAR/CS-25.773 cockpit ergonomics.
type CockpitConfig struct {
	DesignEyePointCAD     math3d.Vec3 // Pilot Design Eye Point (DEP) in CAD coordinates [m]
	ApproachAlphaDeg      float64     // Landing approach angle of attack [deg]
	GlidepathDeg          float64     // Approach glidepath angle below horizontal [deg] (0 defaults to 3.0 deg unless ExplicitZeroGlidepath)
	ExplicitZeroGlidepath bool        // Keep GlidepathDeg == 0 when true
	ThresholdEyeHeightM   float64     // Eye height over runway threshold for ground-intercept sightline [m] (default 15.0 m)
	TargetDownVisionDeg   float64     // Civil SAE AS580B static over-the-nose depression target [deg] (default 17.0 deg)
	MinApproachMarginDeg  float64     // Minimum downward sightline margin below horizon on approach [deg] (default 4.5 deg)
	MinClearanceM         float64     // Near clip distance around pilot eye point [m] (default 0.05 m)
	MaxRayRangeM          float64     // Occluder raycast range [m] (default 200.0 m)
	AzimuthStepDeg        float64     // Angular step for 360-deg panoramic horizon mask [deg] (default 5.0 deg)
}

// HorizonSample records the vertical visibility window at one cockpit azimuth station.
type HorizonSample struct {
	AzimuthDeg                 float64 // 0 = straight ahead (-X), +90 = starboard (+Y), -90 = port (-Y)
	LowestUnobstructedElevDeg  float64 // Negative value = downward vision angle below reference level plane
	HighestUnobstructedElevDeg float64 // Roof / overhead canopy brow cutoff elevation
	HorizonClear               bool    // True when level sightline (elevation = 0 deg) is unobstructed
	LowerOccluderID            string
}

// CockpitVisibilityResult summarizes over-the-nose downward vision, approach sightline margins,
// and the 360-degree azimuthal panoramic horizon mask.
type CockpitVisibilityResult struct {
	OverNoseDownAngleDeg       float64 // Static downward vision angle theta_down at az = 0 (+deg downward)
	ForwardSectorMinDownDeg    float64 // Minimum downward vision angle across forward [-15, +15] deg sector
	ApproachPitchAttitudeDeg   float64 // Pitch attitude theta = ApproachAlphaDeg - GlidepathDeg
	VelocityVectorMarginDeg    float64 // theta_down - ApproachAlphaDeg (margin below velocity vector)
	ApproachHorizonMarginDeg   float64 // theta_down - ApproachPitchAttitudeDeg (depression below ground horizon)
	VisibleGroundInterceptM    float64 // Runway surface distance ahead of eye point visible over nose (+Inf if blocked)
	RunwayThresholdVisible     bool
	MeetsSAEAS580              bool
	PanoramicHorizonClearPct   float64
	NoseBlockingOccluderID     string
	HorizonMask                []HorizonSample
}

// SensorFOVConfig configures a parametric 3D camera, LiDAR, or stabilized gimbal FOV frustum.
type SensorFOVConfig struct {
	ID               string
	OriginCAD        math3d.Vec3
	Shape            FOVShape
	PanDeg           float64 // Azimuth: 0 = forward (-X), +90 = starboard (+Y)
	TiltDeg          float64 // Elevation: 0 = level, -90 = nadir (-Z), +90 = zenith (+Z)
	RollDeg          float64 // Sensor roll around boresight [deg]
	HFOVDeg          float64 // Horizontal full FOV (or full cone apex angle for FOVCircular) [deg]
	VFOVDeg          float64 // Vertical full FOV for FOVRectangular [deg]
	MinRangeM        float64 // Near clip clearance from sensor housing [m] (default 0.02 m)
	MaxRangeM        float64 // Maximum sensor range [m]
	AzimuthSamples   int     // Grid columns (or circumferential rays for FOVCircular; default 48)
	ElevationSamples int     // Grid rows (or radial rings for FOVCircular; default 48)
}

// SectorCell stores the raycast state and differential solid angle of one angular FOV cell.
type SectorCell struct {
	DirectionCAD  math3d.Vec3
	SolidAngleSr  float64
	Occluded      bool
	Transmittance float64 // 1.0 = clear, 0.0 = opaque obstruction, (0,1) = partial prop disk
	HitDistanceM  float64
	EndPointCAD   math3d.Vec3
	OccluderID    string
	Category      string
}

// FrustumRay represents a 3D visualization ray segment from sensor origin to occlusion hit or MaxRangeM.
type FrustumRay struct {
	StartCAD   math3d.Vec3
	EndCAD     math3d.Vec3
	Occluded   bool
	OccluderID string
}

// FOVOcclusionResult holds the exact solid-angle occlusion metrics, 2D angular sector map,
// and 3D frustum visualization rays and surface mesh.
type FOVOcclusionResult struct {
	TotalSolidAngleSr        float64
	UnobstructedSolidAngleSr float64
	OccludedSolidAngleSr     float64
	UnobstructedFraction     float64 // [0, 1]
	UnobstructedPct          float64 // [0, 100]
	OccludedPct              float64 // [0, 100]
	OcclusionByCategory      map[string]float64
	OcclusionByID            map[string]float64
	SectorMap                [][]SectorCell
	VisualizationRays        []FrustumRay
	FrustumMesh              *mesh.PanelMesh
}

// EvaluateCockpitVisibility computes pilot over-the-nose downward vision angle theta_down,
// approach runway sightline margins, and the 360-degree azimuthal panoramic horizon mask.
func EvaluateCockpitVisibility(cfg CockpitConfig, occluders []Occluder, propDisks []PropDiskOccluder) (*CockpitVisibilityResult, error) {
	if !cfg.DesignEyePointCAD.IsFinite() {
		return nil, ErrNonFiniteInput
	}
	for _, v := range []float64{
		cfg.ApproachAlphaDeg, cfg.GlidepathDeg, cfg.ThresholdEyeHeightM,
		cfg.TargetDownVisionDeg, cfg.MinApproachMarginDeg, cfg.MinClearanceM,
		cfg.MaxRayRangeM, cfg.AzimuthStepDeg,
	} {
		if !isFinite(v) {
			return nil, ErrNonFiniteInput
		}
	}
	prepOccs, prepProps, err := validateOccluders(occluders, propDisks)
	if err != nil {
		return nil, err
	}

	glide := cfg.GlidepathDeg
	if glide == 0 && !cfg.ExplicitZeroGlidepath {
		glide = 3.0
	}
	eyeH := cfg.ThresholdEyeHeightM
	if eyeH <= 0 {
		eyeH = 15.0
	}
	targetDown := cfg.TargetDownVisionDeg
	if targetDown <= 0 {
		targetDown = 17.0
	}
	minMargin := cfg.MinApproachMarginDeg
	if minMargin <= 0 {
		minMargin = 4.5
	}
	tMin := cfg.MinClearanceM
	if tMin <= 0 {
		tMin = 0.05
	}
	tMax := cfg.MaxRayRangeM
	if tMax <= tMin {
		tMax = 200.0
	}
	azStep := cfg.AzimuthStepDeg
	if azStep <= 0 {
		azStep = 5.0
	}
	if azStep < 0.5 {
		azStep = 0.5
	}

	// lowestClearElevation finds the lowest elevation angle [deg] at azimuth azRad that has a clear
	// sightline below the cockpit reference plane, accounting for glareshield/nose cowling curvature.
	lowestClearElevation := func(azRad float64) (lowDeg, highDeg float64, horizonClear bool, lowID string) {
		isBlocked := func(elDeg float64) (bool, string) {
			dir := dirFromAzElCAD(azRad, elDeg*math.Pi/180.0)
			hit := traceRay(cfg.DesignEyePointCAD, dir, tMin, tMax, prepOccs, prepProps)
			if hit.Hit && hit.Transmittance < 0.5 {
				return true, hit.OccluderID
			}
			return false, ""
		}

		// Coarse 2-deg scan downward from +30 deg to -86 deg to locate upper boundary of nose/sill obstruction.
		horizonBlocked, hID := isBlocked(0.0)
		horizonClear = !horizonBlocked

		// Find lowest clear elevation starting from the first clear angle near horizon and stepping downward.
		startClearDeg := 0.0
		foundClear := horizonClear
		if !foundClear {
			for el := 2.0; el <= 60.0; el += 2.0 {
				if blk, _ := isBlocked(el); !blk {
					startClearDeg = el
					foundClear = true
					break
				}
			}
		}
		if !foundClear {
			return 60.0, 60.0, false, hID
		}

		// Step downward from startClearDeg until hitting lower occluder, then bisect to 0.005 deg.
		prevClear := startClearDeg
		hitFloor := false
		var blockerID string
		for el := startClearDeg - 1.0; el >= -88.0; el -= 1.0 {
			if blk, id := isBlocked(el); blk {
				hitFloor = true
				blockerID = id
				lo, hi := el, prevClear // lo is blocked, hi is clear
				for iter := 0; iter < 14; iter++ {
					mid := 0.5 * (lo + hi)
					if b, midID := isBlocked(mid); b {
						lo = mid
						blockerID = midID
					} else {
						hi = mid
					}
				}
				lowDeg = hi
				break
			}
			prevClear = el
		}
		if !hitFloor {
			lowDeg = -88.0
		}

		// Step upward from startClearDeg to find canopy roof / brow cutoff.
		prevUp := startClearDeg
		hitRoof := false
		for el := startClearDeg + 2.0; el <= 88.0; el += 2.0 {
			if blk, _ := isBlocked(el); blk {
				hitRoof = true
				lo, hi := prevUp, el // lo is clear, hi is blocked
				for iter := 0; iter < 10; iter++ {
					mid := 0.5 * (lo + hi)
					if b, _ := isBlocked(mid); b {
						hi = mid
					} else {
						lo = mid
					}
				}
				highDeg = lo
				break
			}
			prevUp = el
		}
		if !hitRoof {
			highDeg = 88.0
		}
		return lowDeg, highDeg, horizonClear, blockerID
	}

	low0, _, _, noseBlocker := lowestClearElevation(0)
	thetaDown := -low0

	minFwdDown := thetaDown
	for azDeg := -15.0; azDeg <= 15.0; azDeg += 3.0 {
		lowAz, _, _, _ := lowestClearElevation(azDeg * math.Pi / 180.0)
		if -lowAz < minFwdDown {
			minFwdDown = -lowAz
		}
	}

	nAz := int(math.Round(360.0 / azStep))
	if nAz < 8 {
		nAz = 8
	}
	mask := make([]HorizonSample, 0, nAz)
	clearCount := 0
	for i := 0; i < nAz; i++ {
		azDeg := -180.0 + 360.0*float64(i)/float64(nAz)
		lowDeg, highDeg, hClear, blkID := lowestClearElevation(azDeg * math.Pi / 180.0)
		if hClear {
			clearCount++
		}
		mask = append(mask, HorizonSample{
			AzimuthDeg:                 azDeg,
			LowestUnobstructedElevDeg:  lowDeg,
			HighestUnobstructedElevDeg: highDeg,
			HorizonClear:               hClear,
			LowerOccluderID:            blkID,
		})
	}

	pitchDeg := cfg.ApproachAlphaDeg - glide
	velMargin := thetaDown - cfg.ApproachAlphaDeg
	horizMargin := thetaDown - pitchDeg

	interceptM := math.Inf(1)
	thresholdVis := horizMargin > 0.5
	if horizMargin > 1e-3 {
		interceptM = eyeH / math.Tan(horizMargin*math.Pi/180.0)
	}
	meets := thetaDown >= targetDown && horizMargin >= minMargin

	return &CockpitVisibilityResult{
		OverNoseDownAngleDeg:     thetaDown,
		ForwardSectorMinDownDeg:  minFwdDown,
		ApproachPitchAttitudeDeg: pitchDeg,
		VelocityVectorMarginDeg:  velMargin,
		ApproachHorizonMarginDeg: horizMargin,
		VisibleGroundInterceptM:  interceptM,
		RunwayThresholdVisible:   thresholdVis,
		MeetsSAEAS580:            meets,
		PanoramicHorizonClearPct: 100.0 * float64(clearCount) / float64(len(mask)),
		NoseBlockingOccluderID:   noseBlocker,
		HorizonMask:              mask,
	}, nil
}

// ComputeFOVOcclusion integrates unobstructed and occluded solid angles across a 3D
// rectangular or circular sensor FOV frustum against body meshes and spinning rotor disks.
func ComputeFOVOcclusion(cfg SensorFOVConfig, occluders []Occluder, propDisks []PropDiskOccluder) (*FOVOcclusionResult, error) {
	if !cfg.OriginCAD.IsFinite() {
		return nil, ErrNonFiniteInput
	}
	for _, v := range []float64{cfg.PanDeg, cfg.TiltDeg, cfg.RollDeg, cfg.HFOVDeg, cfg.VFOVDeg, cfg.MinRangeM, cfg.MaxRangeM} {
		if !isFinite(v) {
			return nil, ErrNonFiniteInput
		}
	}
	hfov := cfg.HFOVDeg
	vfov := cfg.VFOVDeg
	if cfg.Shape == FOVCircular && hfov == 0 {
		hfov = vfov
	}
	if hfov <= 0 || hfov >= 179.0 {
		return nil, fmt.Errorf("%w: HFOVDeg=%.2f", ErrInvalidFOV, hfov)
	}
	if cfg.Shape == FOVRectangular && (vfov <= 0 || vfov >= 179.0) {
		return nil, fmt.Errorf("%w: VFOVDeg=%.2f", ErrInvalidFOV, vfov)
	}
	tMin := cfg.MinRangeM
	if tMin == 0 {
		tMin = 0.02
	}
	if tMin < 0 || cfg.MaxRangeM <= tMin {
		return nil, fmt.Errorf("%w: MinRangeM=%.3f MaxRangeM=%.3f", ErrInvalidRange, tMin, cfg.MaxRangeM)
	}

	prepOccs, prepProps, err := validateOccluders(occluders, propDisks)
	if err != nil {
		return nil, err
	}

	nCols := cfg.AzimuthSamples
	if nCols <= 0 {
		nCols = 48
	}
	nRows := cfg.ElevationSamples
	if nRows <= 0 {
		nRows = 48
	}

	boresight, right, up := sensorBasisCAD(cfg.PanDeg, cfg.TiltDeg, cfg.RollDeg)

	sectors := make([][]SectorCell, nRows)
	allCells := make([]SectorCell, nRows*nCols)
	for r := 0; r < nRows; r++ {
		sectors[r] = allCells[r*nCols : (r+1)*nCols]
	}
	byCat := make(map[string]float64)
	byID := make(map[string]float64)
	var totalOmega, clearOmega float64
	visRays := make([]FrustumRay, 0, 64)
	rayStrideR := maxInt(1, nRows/6)
	rayStrideC := maxInt(1, nCols/6)

	if cfg.Shape == FOVCircular {
		halfCone := 0.5 * hfov * math.Pi / 180.0
		oneMinusCos := 1.0 - math.Cos(halfCone)
		omegaExact := 2.0 * math.Pi * oneMinusCos
		dOmega := omegaExact / float64(nRows*nCols)

		for r := 0; r < nRows; r++ {
			// Equal-solid-angle radial stratification: cos(theta) uniform in [cos(halfCone), 1].
			u := (float64(r) + 0.5) / float64(nRows)
			cosTheta := 1.0 - u*oneMinusCos
			sinTheta := math.Sqrt(math.Max(0, 1.0-cosTheta*cosTheta))
			for c := 0; c < nCols; c++ {
				phi := 2.0 * math.Pi * (float64(c) + 0.5) / float64(nCols)
				dir := boresight.Scale(cosTheta).
					Add(right.Scale(sinTheta * math.Cos(phi))).
					Add(up.Scale(sinTheta * math.Sin(phi))).
					Normalized()

				cell := evalSectorRay(cfg.OriginCAD, dir, dOmega, tMin, cfg.MaxRangeM, prepOccs, prepProps)
				sectors[r][c] = cell
				totalOmega += dOmega
				clearOmega += dOmega * cell.Transmittance
				if blk := dOmega * (1.0 - cell.Transmittance); blk > 0 {
					byCat[cell.Category] += blk
					byID[cell.OccluderID] += blk
				}
				if r == nRows-1 || (r%rayStrideR == 0 && c%rayStrideC == 0) {
					visRays = append(visRays, FrustumRay{
						StartCAD:   cfg.OriginCAD,
						EndCAD:     cell.EndPointCAD,
						Occluded:   cell.Occluded,
						OccluderID: cell.OccluderID,
					})
				}
			}
		}
	} else {
		tanH := math.Tan(0.5 * hfov * math.Pi / 180.0)
		tanV := math.Tan(0.5 * vfov * math.Pi / 180.0)
		du := (2.0 * tanH) / float64(nCols)
		dv := (2.0 * tanV) / float64(nRows)

		for r := 0; r < nRows; r++ {
			// Top-to-bottom or bottom-to-top tangent-plane coordinate v in [-tanV, +tanV].
			v := -tanV + (float64(r)+0.5)*dv
			for c := 0; c < nCols; c++ {
				u := -tanH + (float64(c)+0.5)*du
				// Exact gnomonic Jacobian dOmega = du * dv / (1 + u^2 + v^2)^(3/2).
				r2 := 1.0 + u*u + v*v
				dOmega := (du * dv) / (r2 * math.Sqrt(r2))
				dir := boresight.Add(right.Scale(u)).Add(up.Scale(v)).Normalized()

				cell := evalSectorRay(cfg.OriginCAD, dir, dOmega, tMin, cfg.MaxRangeM, prepOccs, prepProps)
				sectors[r][c] = cell
				totalOmega += dOmega
				clearOmega += dOmega * cell.Transmittance
				if blk := dOmega * (1.0 - cell.Transmittance); blk > 0 {
					byCat[cell.Category] += blk
					byID[cell.OccluderID] += blk
				}
				isBorder := r == 0 || r == nRows-1 || c == 0 || c == nCols-1
				if (isBorder && (r%rayStrideR == 0 || c%rayStrideC == 0)) || (r%rayStrideR == 0 && c%rayStrideC == 0) {
					visRays = append(visRays, FrustumRay{
						StartCAD:   cfg.OriginCAD,
						EndCAD:     cell.EndPointCAD,
						Occluded:   cell.Occluded,
						OccluderID: cell.OccluderID,
					})
				}
			}
		}
	}

	occludedOmega := math.Max(0, totalOmega-clearOmega)
	var clearFrac float64
	if totalOmega > 0 {
		clearFrac = math.Max(0, math.Min(1, clearOmega/totalOmega))
		for k, v := range byCat {
			byCat[k] = v / totalOmega
		}
		for k, v := range byID {
			byID[k] = v / totalOmega
		}
	}

	fMesh := buildFrustumMesh(cfg, hfov, vfov, boresight, right, up, tMin, prepOccs, prepProps)

	return &FOVOcclusionResult{
		TotalSolidAngleSr:        totalOmega,
		UnobstructedSolidAngleSr: clearOmega,
		OccludedSolidAngleSr:     occludedOmega,
		UnobstructedFraction:     clearFrac,
		UnobstructedPct:          100.0 * clearFrac,
		OccludedPct:              100.0 * (1.0 - clearFrac),
		OcclusionByCategory:      byCat,
		OcclusionByID:            byID,
		SectorMap:                sectors,
		VisualizationRays:        visRays,
		FrustumMesh:              fMesh,
	}, nil
}

func evalSectorRay(orig, dir math3d.Vec3, dOmega, tMin, tMax float64, occs []preparedOccluder, props []PropDiskOccluder) SectorCell {
	hit := traceRay(orig, dir, tMin, tMax, occs, props)
	if hit.Hit {
		return SectorCell{
			DirectionCAD:  dir,
			SolidAngleSr:  dOmega,
			Occluded:      hit.Transmittance < 1.0,
			Transmittance: hit.Transmittance,
			HitDistanceM:  hit.DistanceM,
			EndPointCAD:   hit.PointCAD,
			OccluderID:    hit.OccluderID,
			Category:      hit.Category,
		}
	}
	return SectorCell{
		DirectionCAD:  dir,
		SolidAngleSr:  dOmega,
		Occluded:      false,
		Transmittance: 1.0,
		HitDistanceM:  tMax,
		EndPointCAD:   orig.Add(dir.Scale(tMax)),
	}
}

// buildFrustumMesh builds a closed 3D PanelMesh representing the sensor frustum volume
// clipped at raycast occlusion hits along its perimeter boundary.
func buildFrustumMesh(
	cfg SensorFOVConfig,
	hfov, vfov float64,
	boresight, right, up math3d.Vec3,
	tMin float64,
	occs []preparedOccluder,
	props []PropDiskOccluder,
) *mesh.PanelMesh {
	var rimDirs []math3d.Vec3
	if cfg.Shape == FOVCircular {
		const nSeg = 32
		halfCone := 0.5 * hfov * math.Pi / 180.0
		ct, st := math.Cos(halfCone), math.Sin(halfCone)
		rimDirs = make([]math3d.Vec3, nSeg)
		for i := 0; i < nSeg; i++ {
			phi := 2.0 * math.Pi * float64(i) / float64(nSeg)
			rimDirs[i] = boresight.Scale(ct).
				Add(right.Scale(st * math.Cos(phi))).
				Add(up.Scale(st * math.Sin(phi))).
				Normalized()
		}
	} else {
		const nPerEdge = 8
		tanH := math.Tan(0.5 * hfov * math.Pi / 180.0)
		tanV := math.Tan(0.5 * vfov * math.Pi / 180.0)
		corners := [4][2]float64{{-tanH, -tanV}, {tanH, -tanV}, {tanH, tanV}, {-tanH, tanV}}
		rimDirs = make([]math3d.Vec3, 0, 4*nPerEdge)
		for e := 0; e < 4; e++ {
			a, b := corners[e], corners[(e+1)%4]
			for s := 0; s < nPerEdge; s++ {
				t := float64(s) / float64(nPerEdge)
				u := a[0] + (b[0]-a[0])*t
				v := a[1] + (b[1]-a[1])*t
				rimDirs = append(rimDirs, boresight.Add(right.Scale(u)).Add(up.Scale(v)).Normalized())
			}
		}
	}

	nRim := len(rimDirs)
	verts := make([]math3d.Vec3, 2+nRim)
	verts[0] = cfg.OriginCAD

	centerHit := traceRay(cfg.OriginCAD, boresight, tMin, cfg.MaxRangeM, occs, props)
	if centerHit.Hit {
		verts[1] = centerHit.PointCAD
	} else {
		verts[1] = cfg.OriginCAD.Add(boresight.Scale(cfg.MaxRangeM))
	}

	for i, d := range rimDirs {
		h := traceRay(cfg.OriginCAD, d, tMin, cfg.MaxRangeM, occs, props)
		if h.Hit {
			verts[2+i] = h.PointCAD
		} else {
			verts[2+i] = cfg.OriginCAD.Add(d.Scale(cfg.MaxRangeM))
		}
	}

	pm := &mesh.PanelMesh{
		Vertices:    verts,
		Faces:       make([][4]uint32, 0, 2*nRim),
		FaceIsTri:   make([]bool, 0, 2*nRim),
		Normals:     make([]math3d.Vec3, 0, 2*nRim),
		Areas:       make([]float64, 0, 2*nRim),
		ComponentID: make([]uint32, 0, 2*nRim),
		SurfaceID:   make([]uint32, 0, 2*nRim),
	}
	addTri := func(i0, i1, i2 uint32) {
		p0, p1, p2 := verts[i0], verts[i1], verts[i2]
		cr := p1.Sub(p0).Cross(p2.Sub(p0))
		pm.Faces = append(pm.Faces, [4]uint32{i0, i1, i2, i2})
		pm.FaceIsTri = append(pm.FaceIsTri, true)
		pm.Normals = append(pm.Normals, cr.Normalized())
		pm.Areas = append(pm.Areas, 0.5*cr.Norm())
		pm.ComponentID = append(pm.ComponentID, 0)
		pm.SurfaceID = append(pm.SurfaceID, 0)
	}
	for i := 0; i < nRim; i++ {
		cur := uint32(2 + i)
		nxt := uint32(2 + (i+1)%nRim)
		// Side wall triangle from apex (0) and far-cap triangle from boresight tip (1).
		addTri(0, cur, nxt)
		addTri(1, nxt, cur)
	}
	return pm
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
