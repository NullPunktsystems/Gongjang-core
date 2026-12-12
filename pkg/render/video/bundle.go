package video

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// ExportBundle exports a scene.Scene, optional articulated parts, and optional
// livery decals into a self-contained Blender Cycles animation directory.
func (r *StudioVideoRenderer) ExportBundle(
	dir string,
	sc *scene.Scene,
	parts []ArticulatedPart,
	opts VideoOptions,
) (*VideoBundleInfo, error) {
	if sc == nil && len(parts) == 0 {
		return nil, ErrEmptyScene
	}
	norm, err := ValidateVideoOptions(opts)
	if err != nil {
		return nil, err
	}
	bbox := computeSceneBBox(sc, parts)
	if bbox.IsEmpty() {
		return nil, ErrEmptyScene
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("video: create bundle dir: %w", err)
	}

	objName := "scene.obj"
	objPath := filepath.Join(dir, objName)
	triCount, surfManifests, err := exportSceneOBJ(objPath, sc, parts)
	if err != nil {
		return nil, fmt.Errorf("video: export obj: %w", err)
	}

	decalManifests, err := exportSceneDecals(dir, sc)
	if err != nil {
		return nil, fmt.Errorf("video: export decals: %w", err)
	}

	cams, states := ComputeCameraPath(bbox, norm)
	frames := make([]VideoFrameManifest, len(cams))
	for i, cam := range cams {
		right, up, fwd := cam.Basis()
		eye := cam.Eye()
		angles := make(map[string]float64, len(parts))
		for _, p := range parts {
			if p.AngleFn != nil {
				angles[p.Name] = math.Round(p.AngleFn(states[i])*1000.0) / 1000.0
			} else {
				angles[p.Name] = 0
			}
		}
		frames[i] = VideoFrameManifest{
			Index:            i,
			Eye:              [3]float64{eye.X, eye.Y, eye.Z},
			Right:            [3]float64{right.X, right.Y, right.Z},
			Up:               [3]float64{up.X, up.Y, up.Z},
			Forward:          [3]float64{fwd.X, fwd.Y, fwd.Z},
			FOVDeg:           cam.FOVDeg,
			SurfaceAnglesDeg: angles,
		}
	}

	title := strings.TrimSpace(norm.Title)
	if title == "" {
		title = "Gongjang Studio Showcase"
	}

	manifest := VideoManifest{
		Title:        title,
		OBJFile:      objName,
		OutMP4:       "showcase.mp4",
		Width:        norm.Width,
		Height:       norm.Height,
		FPS:          norm.FPS,
		Samples:      norm.Samples,
		Preset:       string(norm.Preset),
		Device:       norm.Device,
		Denoise:      norm.Denoise,
		Choreography: string(norm.Choreography),
		BBoxMin:      [3]float64{bbox.Min.X, bbox.Min.Y, bbox.Min.Z},
		BBoxMax:      [3]float64{bbox.Max.X, bbox.Max.Y, bbox.Max.Z},
		Surfaces:     surfManifests,
		Decals:       decalManifests,
		Frames:       frames,
	}

	manifestPath := filepath.Join(dir, "video_manifest.json")
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("video: marshal manifest: %w", err)
	}
	if err := os.WriteFile(manifestPath, rawManifest, 0o600); err != nil {
		return nil, fmt.Errorf("video: write manifest: %w", err)
	}

	scriptPath := filepath.Join(dir, "render_video.py")
	if err := os.WriteFile(scriptPath, []byte(BuildBlenderVideoScript()), 0o600); err != nil {
		return nil, fmt.Errorf("video: write blender script: %w", err)
	}

	return &VideoBundleInfo{
		Dir:           dir,
		OBJPath:       objPath,
		ManifestPath:  manifestPath,
		ScriptPath:    scriptPath,
		FrameCount:    len(frames),
		SurfaceCount:  len(surfManifests),
		DecalCount:    len(decalManifests),
		TriangleCount: triCount,
	}, nil
}

func computeSceneBBox(sc *scene.Scene, parts []ArticulatedPart) math3d.BBox3 {
	bb := math3d.EmptyBBox3()
	expandMesh := func(mb *scene.MeshBuffer) {
		if mb == nil || len(mb.Positions) < 3 {
			return
		}
		if mb.BBox.IsEmpty() {
			mb.ComputeBBox()
		}
		if !mb.BBox.IsEmpty() {
			bb.Expand(mb.BBox.Min)
			bb.Expand(mb.BBox.Max)
		}
	}
	if sc != nil {
		expandMesh(sc.Primary)
		for _, mp := range sc.MovingParts {
			expandMesh(mp.Mesh)
		}
		for _, hp := range sc.HardwareParts {
			expandMesh(hp.Mesh)
		}
	}
	for _, p := range parts {
		expandMesh(p.Mesh)
	}
	return bb
}

func countSceneTriangles(sc *scene.Scene, parts []ArticulatedPart) int {
	total := 0
	if sc != nil {
		if sc.Primary != nil {
			total += sc.Primary.TriangleCount()
		}
		for _, mp := range sc.MovingParts {
			if mp.Mesh != nil {
				total += mp.Mesh.TriangleCount()
			}
		}
		for _, hp := range sc.HardwareParts {
			if hp.Mesh != nil {
				total += hp.Mesh.TriangleCount()
			}
		}
	}
	for _, p := range parts {
		if p.Mesh != nil {
			total += p.Mesh.TriangleCount()
		}
	}
	return total
}

func exportSceneOBJ(objPath string, sc *scene.Scene, parts []ArticulatedPart) (int, []VideoSurfaceManifest, error) {
	f, err := os.Create(objPath)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = f.Close() }()

	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.WriteString("# Gongjang Studio Showcase OBJ (CAD meters: +X aft, +Y right, +Z up)\n"); err != nil {
		return 0, nil, err
	}

	vertOffset := 1
	triCount := 0
	writeMesh := func(objName, matName string, mb *scene.MeshBuffer) error {
		if mb == nil || mb.TriangleCount() == 0 {
			return nil
		}
		if _, err := fmt.Fprintf(bw, "o %s\nusemtl %s\ns 1\n", objName, matName); err != nil {
			return err
		}
		nVerts := len(mb.Positions) / 3
		for i := 0; i < nVerts; i++ {
			b := i * 3
			if _, err := fmt.Fprintf(bw, "v %.6f %.6f %.6f\n", mb.Positions[b], mb.Positions[b+1], mb.Positions[b+2]); err != nil {
				return err
			}
		}
		nTris := mb.TriangleCount()
		for t := 0; t < nTris; t++ {
			b := t * 3
			i0 := int(mb.Indices[b]) + vertOffset
			i1 := int(mb.Indices[b+1]) + vertOffset
			i2 := int(mb.Indices[b+2]) + vertOffset
			if _, err := fmt.Fprintf(bw, "f %d %d %d\n", i0, i1, i2); err != nil {
				return err
			}
		}
		vertOffset += nVerts
		triCount += nTris
		return nil
	}

	if sc != nil {
		if err := writeMesh("mat_stealth_ram", "mat_stealth_ram", sc.Primary); err != nil {
			return 0, nil, err
		}
		for idx, hp := range sc.HardwareParts {
			name := fmt.Sprintf("hardware_%02d", idx)
			if err := writeMesh(name, "mat_titanium_dark", hp.Mesh); err != nil {
				return 0, nil, err
			}
		}
		for idx, mp := range sc.MovingParts {
			name := fmt.Sprintf("moving_%02d", idx)
			if err := writeMesh(name, "mat_brushed_al", mp.Mesh); err != nil {
				return 0, nil, err
			}
		}
	}

	surfManifests := make([]VideoSurfaceManifest, 0, len(parts))
	for _, p := range parts {
		if p.Mesh == nil || p.Mesh.TriangleCount() == 0 {
			continue
		}
		mat := p.Material
		if mat == "" {
			mat = "mat_stealth_ram"
		}
		if err := writeMesh(p.Name, mat, p.Mesh); err != nil {
			return 0, nil, err
		}
		surfManifests = append(surfManifests, VideoSurfaceManifest{
			ObjectName:  p.Name,
			Material:    mat,
			Kind:        p.Kind,
			Side:        p.Side,
			HingeOrigin: [3]float64{p.HingeOrigin.X, p.HingeOrigin.Y, p.HingeOrigin.Z},
			HingeAxis:   [3]float64{p.HingeAxis.X, p.HingeAxis.Y, p.HingeAxis.Z},
		})
	}

	if err := bw.Flush(); err != nil {
		return 0, nil, err
	}
	if triCount == 0 {
		return 0, nil, ErrEmptyScene
	}
	return triCount, surfManifests, nil
}

func exportSceneDecals(dir string, sc *scene.Scene) ([]VideoDecalManifest, error) {
	if sc == nil || sc.Livery == nil || len(sc.Livery.Decals) == 0 {
		return []VideoDecalManifest{}, nil
	}
	decalDir := filepath.Join(dir, "decals")
	out := make([]VideoDecalManifest, 0, len(sc.Livery.Decals))
	for i, d := range sc.Livery.Decals {
		if len(d.CustomPNG) == 0 {
			continue
		}
		if err := os.MkdirAll(decalDir, 0o755); err != nil {
			return nil, err
		}
		relName := filepath.ToSlash(filepath.Join("decals", fmt.Sprintf("decal_%02d.png", i)))
		if err := os.WriteFile(filepath.Join(dir, relName), d.CustomPNG, 0o600); err != nil {
			return nil, err
		}
		op := float64(d.Opacity)
		if op <= 0 {
			op = 1.0
		}
		out = append(out, VideoDecalManifest{
			ID:          d.ID,
			ImageFile:   relName,
			Surface:     d.Surface,
			AnchorCAD:   [3]float64{d.AnchorCAD.X, d.AnchorCAD.Y, d.AnchorCAD.Z},
			SizeM:       d.SizeM,
			RotationDeg: d.RotationDeg,
			MirrorLR:    d.MirrorLR,
			Opacity:     op,
		})
	}
	return out, nil
}
