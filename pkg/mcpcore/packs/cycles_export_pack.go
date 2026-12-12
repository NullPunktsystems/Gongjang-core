package packs

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/cycles"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

type meshExportRequest struct {
	Name      string    `json:"name,omitempty"`
	Positions []float32 `json:"positions"` // flat [x0,y0,z0, ...]
	Indices   []uint32  `json:"indices"`   // flat triangle indices [i0,i1,i2, ...]
}

// RegisterCyclesExport registers Cycles studio preset/option tools and 3D OBJ/STL mesh exporters.
func RegisterCyclesExport(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "cycles_presets_list"),
		Description: "List embedded Blender Cycles studio lighting and backdrop presets.",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		presets, err := cycles.Presets()
		if err != nil {
			return nil, schema.InternalErr(fmt.Sprintf("load cycles presets: %v", err))
		}
		return map[string]any{
			"count":   len(presets),
			"presets": presets,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "cycles_validate_options"),
		Description: "Validate and normalize headless Cycles render options (resolution, samples, preset, device).",
		InputSchema: schema.Object().
			Integer("width", "Image width in pixels (320..3840)", schema.Default(1280)).
			Integer("height", "Image height in pixels (320..3840)", schema.Default(720)).
			Integer("samples", "Path-tracing samples (16..512)", schema.Default(64)).
			String("preset", "Studio preset ID", schema.Default(cycles.DefaultPreset)).
			String("device", "Render device (auto, cpu, cuda, optix, hip, metal)", schema.Default("auto")).
			Boolean("denoise", "Enable Cycles denoiser", schema.Default(true)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		opts := cycles.DefaultOptions()
		if opts.Width, err = args.Int("width", opts.Width); err != nil {
			return nil, err
		}
		if opts.Height, err = args.Int("height", opts.Height); err != nil {
			return nil, err
		}
		if opts.Samples, err = args.Int("samples", opts.Samples); err != nil {
			return nil, err
		}
		if opts.Preset, err = args.String("preset", opts.Preset); err != nil {
			return nil, err
		}
		if opts.Device, err = args.String("device", opts.Device); err != nil {
			return nil, err
		}
		if opts.Denoise, err = args.Bool("denoise", opts.Denoise); err != nil {
			return nil, err
		}
		norm, err := cycles.ValidateOptions(opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("invalid cycles options: %v", err))
		}
		return map[string]any{
			"width":   norm.Width,
			"height":  norm.Height,
			"samples": norm.Samples,
			"preset":  norm.Preset,
			"device":  norm.Device,
			"denoise": norm.Denoise,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	meshSchema := schema.Object().
		String("name", "Mesh/solid name", schema.Default("part")).
		Array("positions", "Flat vertex positions [x0,y0,z0,...]", schema.NumberItems(), schema.IsRequired()).
		Array("indices", "Flat 0-based triangle indices [i0,i1,i2,...]", schema.IntegerItems(), schema.IsRequired()).
		Build()

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "export3d_mesh_obj"),
		Description: "Export a triangle mesh to Wavefront OBJ text along with vertex/triangle counts and bounding box.",
		InputSchema: meshSchema,
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		mb, name, err := decodeMeshBuffer(raw)
		if err != nil {
			return nil, err
		}
		obj := encodeWavefrontOBJ(name, mb)
		return map[string]any{
			"name":       name,
			"vertices":   len(mb.Positions) / 3,
			"triangles":  mb.TriangleCount(),
			"bbox_min":   [3]float64{mb.BBox.Min.X, mb.BBox.Min.Y, mb.BBox.Min.Z},
			"bbox_max":   [3]float64{mb.BBox.Max.X, mb.BBox.Max.Y, mb.BBox.Max.Z},
			"obj_bytes":  len(obj),
			"obj":        obj,
		}, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "export3d_mesh_stl"),
		Description: "Export a triangle mesh to ASCII STL text with outward facet normals and bounding box.",
		InputSchema: meshSchema,
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		mb, name, err := decodeMeshBuffer(raw)
		if err != nil {
			return nil, err
		}
		stl := encodeASCIISTL(name, mb)
		return map[string]any{
			"name":      name,
			"vertices":  len(mb.Positions) / 3,
			"triangles": mb.TriangleCount(),
			"stl_bytes": len(stl),
			"stl":       stl,
		}, nil
	})
}

func decodeMeshBuffer(raw json.RawMessage) (*scene.MeshBuffer, string, error) {
	req, err := schema.Decode[meshExportRequest](raw)
	if err != nil {
		return nil, "", err
	}
	if len(req.Positions) == 0 || len(req.Positions)%3 != 0 {
		return nil, "", schema.InvalidParam("positions must be a non-empty multiple of 3")
	}
	if len(req.Indices) == 0 || len(req.Indices)%3 != 0 {
		return nil, "", schema.InvalidParam("indices must be a non-empty multiple of 3")
	}
	nVerts := uint32(len(req.Positions) / 3)
	for i, idx := range req.Indices {
		if idx >= nVerts {
			return nil, "", schema.InvalidParam(fmt.Sprintf("indices[%d]=%d out of bounds (vertices=%d)", i, idx, nVerts))
		}
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "part"
	}
	mb := &scene.MeshBuffer{
		Positions: req.Positions,
		Indices:   req.Indices,
	}
	mb.ComputeBBox()
	return mb, name, nil
}

func encodeWavefrontOBJ(name string, mb *scene.MeshBuffer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "o %s\n", name)
	for i := 0; i+2 < len(mb.Positions); i += 3 {
		fmt.Fprintf(&b, "v %.6f %.6f %.6f\n", mb.Positions[i], mb.Positions[i+1], mb.Positions[i+2])
	}
	for i := 0; i+2 < len(mb.Indices); i += 3 {
		fmt.Fprintf(&b, "f %d %d %d\n", mb.Indices[i]+1, mb.Indices[i+1]+1, mb.Indices[i+2]+1)
	}
	return b.String()
}

func encodeASCIISTL(name string, mb *scene.MeshBuffer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "solid %s\n", name)
	for i := 0; i+2 < len(mb.Indices); i += 3 {
		i0, i1, i2 := int(mb.Indices[i])*3, int(mb.Indices[i+1])*3, int(mb.Indices[i+2])*3
		ax, ay, az := float64(mb.Positions[i0]), float64(mb.Positions[i0+1]), float64(mb.Positions[i0+2])
		bx, by, bz := float64(mb.Positions[i1]), float64(mb.Positions[i1+1]), float64(mb.Positions[i1+2])
		cx, cy, cz := float64(mb.Positions[i2]), float64(mb.Positions[i2+1]), float64(mb.Positions[i2+2])
		ux, uy, uz := bx-ax, by-ay, bz-az
		vx, vy, vz := cx-ax, cy-ay, cz-az
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		mag := math.Sqrt(nx*nx + ny*ny + nz*nz)
		if mag > 1e-12 {
			nx, ny, nz = nx/mag, ny/mag, nz/mag
		}
		fmt.Fprintf(&b, "  facet normal %.6e %.6e %.6e\n    outer loop\n", nx, ny, nz)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", ax, ay, az)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", bx, by, bz)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", cx, cy, cz)
		b.WriteString("    endloop\n  endfacet\n")
	}
	fmt.Fprintf(&b, "endsolid %s\n", name)
	return b.String()
}
