// Package export3d writes generic triangle meshes as binary glTF 2.0 (.glb),
// binary or ASCII STL, and Wavefront OBJ. It depends only on the standard library.
package export3d

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

//go:embed data/pbr_materials.json
var pbrMaterialsJSON []byte

// DefaultMaterial is the preset used when a mesh names no or an unknown material.
const DefaultMaterial = "default"

// Material is a glTF metallic-roughness PBR preset.
type Material struct {
	BaseColor   [4]float64 `json:"base_color"`
	Metallic    float64    `json:"metallic"`
	Roughness   float64    `json:"roughness"`
	DoubleSided bool       `json:"double_sided,omitempty"`
}

var (
	matOnce  sync.Once
	matTable map[string]Material
	matErr   error
)

func materials() (map[string]Material, error) {
	matOnce.Do(func() {
		matErr = json.Unmarshal(pbrMaterialsJSON, &matTable)
		if matErr == nil {
			if _, ok := matTable[DefaultMaterial]; !ok {
				matErr = errors.New("export3d: material table lacks default preset")
			}
		}
	})
	return matTable, matErr
}

// MaterialPreset returns the named preset and whether it exists.
func MaterialPreset(name string) (Material, bool) {
	t, err := materials()
	if err != nil {
		return Material{}, false
	}
	m, ok := t[name]
	return m, ok
}

// MaterialNames returns all preset names in sorted order.
func MaterialNames() []string {
	t, err := materials()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(t))
	for n := range t {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Mesh is an indexed triangle mesh. Indices holds three entries per triangle.
// Normals, when non-nil, must be parallel to Vertices; otherwise they are
// derived from the geometry.
type Mesh struct {
	Name     string
	Material string
	Vertices [][3]float64
	Normals  [][3]float64
	Indices  []uint32
}

// Scene is an ordered collection of meshes exported together.
type Scene struct {
	Name      string
	Generator string
	Meshes    []Mesh
}

// Validate reports structural problems that would produce a corrupt file.
func (m *Mesh) Validate() error {
	if len(m.Indices)%3 != 0 {
		return fmt.Errorf("export3d: mesh %q index count %d not a multiple of 3", m.Name, len(m.Indices))
	}
	if m.Normals != nil && len(m.Normals) != len(m.Vertices) {
		return fmt.Errorf("export3d: mesh %q has %d normals for %d vertices", m.Name, len(m.Normals), len(m.Vertices))
	}
	for _, i := range m.Indices {
		if int(i) >= len(m.Vertices) {
			return fmt.Errorf("export3d: mesh %q index %d out of range (%d vertices)", m.Name, i, len(m.Vertices))
		}
	}
	for _, v := range m.Vertices {
		for _, c := range v {
			if math.IsNaN(c) || math.IsInf(c, 0) {
				return fmt.Errorf("export3d: mesh %q has non-finite vertex", m.Name)
			}
		}
	}
	return nil
}

// TriangleCount returns the number of triangles.
func (m *Mesh) TriangleCount() int { return len(m.Indices) / 3 }

func (s *Scene) validate() error {
	for i := range s.Meshes {
		if err := s.Meshes[i].Validate(); err != nil {
			return err
		}
	}
	return nil
}

func sub(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func normalize(v [3]float64) [3]float64 {
	l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if l < 1e-18 {
		return [3]float64{}
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}
}

// FaceNormal returns the unit normal of triangle t (counter-clockwise winding).
func (m *Mesh) FaceNormal(t int) [3]float64 {
	a, b, c := m.Vertices[m.Indices[3*t]], m.Vertices[m.Indices[3*t+1]], m.Vertices[m.Indices[3*t+2]]
	return normalize(cross(sub(b, a), sub(c, a)))
}

// VertexNormals returns Normals if set, else area-weighted smooth normals.
func (m *Mesh) VertexNormals() [][3]float64 {
	if m.Normals != nil {
		return m.Normals
	}
	out := make([][3]float64, len(m.Vertices))
	for t := 0; t < m.TriangleCount(); t++ {
		ia, ib, ic := m.Indices[3*t], m.Indices[3*t+1], m.Indices[3*t+2]
		n := cross(sub(m.Vertices[ib], m.Vertices[ia]), sub(m.Vertices[ic], m.Vertices[ia]))
		for _, i := range [3]uint32{ia, ib, ic} {
			for k := 0; k < 3; k++ {
				out[i][k] += n[k]
			}
		}
	}
	for i := range out {
		out[i] = normalize(out[i])
	}
	return out
}

// AddBox appends a flat-shaded axis-aligned box spanning min..max.
func (m *Mesh) AddBox(min, max [3]float64) {
	x0, y0, z0, x1, y1, z1 := min[0], min[1], min[2], max[0], max[1], max[2]
	faces := []struct {
		n [3]float64
		v [4][3]float64
	}{
		{[3]float64{0, 0, 1}, [4][3]float64{{x0, y0, z1}, {x1, y0, z1}, {x1, y1, z1}, {x0, y1, z1}}},
		{[3]float64{0, 0, -1}, [4][3]float64{{x0, y0, z0}, {x0, y1, z0}, {x1, y1, z0}, {x1, y0, z0}}},
		{[3]float64{0, -1, 0}, [4][3]float64{{x0, y0, z0}, {x1, y0, z0}, {x1, y0, z1}, {x0, y0, z1}}},
		{[3]float64{0, 1, 0}, [4][3]float64{{x1, y1, z0}, {x0, y1, z0}, {x0, y1, z1}, {x1, y1, z1}}},
		{[3]float64{1, 0, 0}, [4][3]float64{{x1, y0, z0}, {x1, y1, z0}, {x1, y1, z1}, {x1, y0, z1}}},
		{[3]float64{-1, 0, 0}, [4][3]float64{{x0, y1, z0}, {x0, y0, z0}, {x0, y0, z1}, {x0, y1, z1}}},
	}
	if m.Normals == nil && len(m.Vertices) > 0 {
		m.Normals = m.VertexNormals()
	}
	for _, f := range faces {
		base := uint32(len(m.Vertices))
		for _, v := range f.v {
			m.Vertices = append(m.Vertices, v)
			m.Normals = append(m.Normals, f.n)
		}
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
}

// ---------------------------------------------------------------------------
// glTF 2.0 binary
// ---------------------------------------------------------------------------

const (
	glbMagic     = 0x46546C67 // "glTF"
	glbVersion   = 2
	glbChunkJSON = 0x4E4F534A
	glbChunkBIN  = 0x004E4942

	compFloat  = 5126
	compUint32 = 5125
	targetArr  = 34962
	targetElem = 34963
)

type gltfDoc struct {
	Asset       map[string]string `json:"asset"`
	Scene       int               `json:"scene"`
	Scenes      []gltfScene       `json:"scenes"`
	Nodes       []gltfNode        `json:"nodes"`
	Meshes      []gltfMesh        `json:"meshes"`
	Materials   []gltfMaterial    `json:"materials"`
	Accessors   []gltfAccessor    `json:"accessors"`
	BufferViews []gltfBufferView  `json:"bufferViews"`
	Buffers     []gltfBuffer      `json:"buffers"`
}

type gltfScene struct {
	Name  string `json:"name,omitempty"`
	Nodes []int  `json:"nodes"`
}

type gltfNode struct {
	Name string `json:"name,omitempty"`
	Mesh int    `json:"mesh"`
}

type gltfMesh struct {
	Name       string          `json:"name,omitempty"`
	Primitives []gltfPrimitive `json:"primitives"`
}

type gltfPrimitive struct {
	Attributes map[string]int `json:"attributes"`
	Indices    int            `json:"indices"`
	Material   int            `json:"material"`
	Mode       int            `json:"mode"`
}

type gltfMaterial struct {
	Name        string  `json:"name"`
	PBR         gltfPBR `json:"pbrMetallicRoughness"`
	AlphaMode   string  `json:"alphaMode,omitempty"`
	DoubleSided bool    `json:"doubleSided,omitempty"`
}

type gltfPBR struct {
	BaseColorFactor [4]float64 `json:"baseColorFactor"`
	MetallicFactor  float64    `json:"metallicFactor"`
	RoughnessFactor float64    `json:"roughnessFactor"`
}

type gltfAccessor struct {
	BufferView    int       `json:"bufferView"`
	ComponentType int       `json:"componentType"`
	Count         int       `json:"count"`
	Type          string    `json:"type"`
	Min           []float64 `json:"min,omitempty"`
	Max           []float64 `json:"max,omitempty"`
}

type gltfBufferView struct {
	Buffer     int `json:"buffer"`
	ByteOffset int `json:"byteOffset"`
	ByteLength int `json:"byteLength"`
	Target     int `json:"target"`
}

type gltfBuffer struct {
	ByteLength int `json:"byteLength"`
}

func align4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

// EncodeGLB serialises s as a binary glTF 2.0 container. Meshes without
// triangles are skipped. Coordinates are written unchanged (glTF expects metres).
func EncodeGLB(s *Scene) ([]byte, error) {
	if s == nil {
		return nil, errors.New("export3d: nil scene")
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	table, err := materials()
	if err != nil {
		return nil, fmt.Errorf("export3d: load materials: %w", err)
	}
	gen := s.Generator
	if gen == "" {
		gen = "gongjang-core export3d"
	}
	doc := gltfDoc{Asset: map[string]string{"version": "2.0", "generator": gen}}
	matIndex := map[string]int{}
	var bin bytes.Buffer

	addView := func(target int, write func()) int {
		align4(&bin)
		off := bin.Len()
		write()
		doc.BufferViews = append(doc.BufferViews, gltfBufferView{ByteOffset: off, ByteLength: bin.Len() - off, Target: target})
		return len(doc.BufferViews) - 1
	}
	putF32 := func(v float32) { _ = binary.Write(&bin, binary.LittleEndian, v) }

	var sceneNodes []int
	for mi := range s.Meshes {
		m := &s.Meshes[mi]
		if len(m.Indices) == 0 {
			continue
		}
		name := m.Material
		if _, ok := table[name]; !ok {
			name = DefaultMaterial
		}
		idx, ok := matIndex[name]
		if !ok {
			p := table[name]
			idx = len(doc.Materials)
			matIndex[name] = idx
			gm := gltfMaterial{Name: name, DoubleSided: p.DoubleSided,
				PBR: gltfPBR{BaseColorFactor: p.BaseColor, MetallicFactor: p.Metallic, RoughnessFactor: p.Roughness}}
			if p.BaseColor[3] < 1 {
				gm.AlphaMode = "BLEND"
			}
			doc.Materials = append(doc.Materials, gm)
		}

		lo := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
		hi := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
		posView := addView(targetArr, func() {
			for _, v := range m.Vertices {
				for k := 0; k < 3; k++ {
					f := float32(v[k])
					lo[k] = math.Min(lo[k], float64(f))
					hi[k] = math.Max(hi[k], float64(f))
					putF32(f)
				}
			}
		})
		normals := m.VertexNormals()
		nrmView := addView(targetArr, func() {
			for _, n := range normals {
				putF32(float32(n[0]))
				putF32(float32(n[1]))
				putF32(float32(n[2]))
			}
		})
		idxView := addView(targetElem, func() {
			for _, i := range m.Indices {
				_ = binary.Write(&bin, binary.LittleEndian, i)
			}
		})

		acc := len(doc.Accessors)
		doc.Accessors = append(doc.Accessors,
			gltfAccessor{BufferView: posView, ComponentType: compFloat, Count: len(m.Vertices), Type: "VEC3", Min: lo[:], Max: hi[:]},
			gltfAccessor{BufferView: nrmView, ComponentType: compFloat, Count: len(normals), Type: "VEC3"},
			gltfAccessor{BufferView: idxView, ComponentType: compUint32, Count: len(m.Indices), Type: "SCALAR"},
		)
		meshIdx := len(doc.Meshes)
		doc.Meshes = append(doc.Meshes, gltfMesh{Name: m.Name, Primitives: []gltfPrimitive{{
			Attributes: map[string]int{"POSITION": acc, "NORMAL": acc + 1},
			Indices:    acc + 2, Material: idx, Mode: 4,
		}}})
		sceneNodes = append(sceneNodes, len(doc.Nodes))
		doc.Nodes = append(doc.Nodes, gltfNode{Name: m.Name, Mesh: meshIdx})
	}
	if sceneNodes == nil {
		sceneNodes = []int{}
	}
	align4(&bin)
	doc.Scenes = []gltfScene{{Name: s.Name, Nodes: sceneNodes}}
	doc.Buffers = []gltfBuffer{{ByteLength: bin.Len()}}

	js, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("export3d: marshal gltf: %w", err)
	}
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}

	total := 12 + 8 + len(js) + 8 + bin.Len()
	out := make([]byte, 0, total)
	le := binary.LittleEndian
	out = le.AppendUint32(out, glbMagic)
	out = le.AppendUint32(out, glbVersion)
	out = le.AppendUint32(out, uint32(total))
	out = le.AppendUint32(out, uint32(len(js)))
	out = le.AppendUint32(out, glbChunkJSON)
	out = append(out, js...)
	out = le.AppendUint32(out, uint32(bin.Len()))
	out = le.AppendUint32(out, glbChunkBIN)
	out = append(out, bin.Bytes()...)
	return out, nil
}

// WriteGLB encodes s and writes the container to w.
func WriteGLB(w io.Writer, s *Scene) error {
	data, err := EncodeGLB(s)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// ---------------------------------------------------------------------------
// STL
// ---------------------------------------------------------------------------

func triangleCount(s *Scene) int {
	n := 0
	for i := range s.Meshes {
		n += s.Meshes[i].TriangleCount()
	}
	return n
}

// WriteSTLBinary writes every mesh in s as one binary STL solid.
func WriteSTLBinary(w io.Writer, s *Scene) error {
	if s == nil {
		return errors.New("export3d: nil scene")
	}
	if err := s.validate(); err != nil {
		return err
	}
	var hdr [80]byte
	copy(hdr[:], "gongjang-core export3d binary STL")
	buf := bytes.NewBuffer(make([]byte, 0, 84+50*triangleCount(s)))
	buf.Write(hdr[:])
	_ = binary.Write(buf, binary.LittleEndian, uint32(triangleCount(s)))
	for i := range s.Meshes {
		m := &s.Meshes[i]
		for t := 0; t < m.TriangleCount(); t++ {
			n := m.FaceNormal(t)
			var rec [50]byte
			put := func(off int, v [3]float64) {
				for k := 0; k < 3; k++ {
					binary.LittleEndian.PutUint32(rec[off+4*k:], math.Float32bits(float32(v[k])))
				}
			}
			put(0, n)
			for k := 0; k < 3; k++ {
				put(12+12*k, m.Vertices[m.Indices[3*t+k]])
			}
			buf.Write(rec[:])
		}
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// WriteSTLASCII writes every mesh in s as one ASCII STL solid.
func WriteSTLASCII(w io.Writer, s *Scene) error {
	if s == nil {
		return errors.New("export3d: nil scene")
	}
	if err := s.validate(); err != nil {
		return err
	}
	name := sanitizeName(s.Name, "scene")
	var b strings.Builder
	fmt.Fprintf(&b, "solid %s\n", name)
	for i := range s.Meshes {
		m := &s.Meshes[i]
		for t := 0; t < m.TriangleCount(); t++ {
			n := m.FaceNormal(t)
			fmt.Fprintf(&b, "  facet normal %.7g %.7g %.7g\n    outer loop\n", n[0], n[1], n[2])
			for k := 0; k < 3; k++ {
				v := m.Vertices[m.Indices[3*t+k]]
				fmt.Fprintf(&b, "      vertex %.7g %.7g %.7g\n", v[0], v[1], v[2])
			}
			b.WriteString("    endloop\n  endfacet\n")
		}
	}
	fmt.Fprintf(&b, "endsolid %s\n", name)
	_, err := io.WriteString(w, b.String())
	return err
}

// ---------------------------------------------------------------------------
// OBJ
// ---------------------------------------------------------------------------

// WriteOBJ writes s as Wavefront OBJ with per-vertex normals; each mesh becomes
// an object group. Indices are global across meshes as the format requires.
func WriteOBJ(w io.Writer, s *Scene) error {
	if s == nil {
		return errors.New("export3d: nil scene")
	}
	if err := s.validate(); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# gongjang-core export3d\n")
	base := 1
	for i := range s.Meshes {
		m := &s.Meshes[i]
		fmt.Fprintf(&b, "o %s\n", sanitizeName(m.Name, fmt.Sprintf("mesh_%d", i)))
		for _, v := range m.Vertices {
			fmt.Fprintf(&b, "v %.8g %.8g %.8g\n", v[0], v[1], v[2])
		}
		for _, n := range m.VertexNormals() {
			fmt.Fprintf(&b, "vn %.6g %.6g %.6g\n", n[0], n[1], n[2])
		}
		for t := 0; t < m.TriangleCount(); t++ {
			a, c, d := int(m.Indices[3*t])+base, int(m.Indices[3*t+1])+base, int(m.Indices[3*t+2])+base
			fmt.Fprintf(&b, "f %d//%d %d//%d %d//%d\n", a, a, c, c, d, d)
		}
		base += len(m.Vertices)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func sanitizeName(s, fallback string) string {
	s = strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return fallback
	}
	return s
}
