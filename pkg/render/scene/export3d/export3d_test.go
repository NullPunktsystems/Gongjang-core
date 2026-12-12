package export3d

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func boxScene() *Scene {
	m := Mesh{Name: "box", Material: "copper"}
	m.AddBox([3]float64{0, 0, 0}, [3]float64{1, 2, 3})
	return &Scene{Name: "test scene", Meshes: []Mesh{m}}
}

func TestGLBStructure(t *testing.T) {
	data, err := EncodeGLB(boxScene())
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint32(data[0:]) != 0x46546C67 || string(data[0:4]) != "glTF" {
		t.Fatalf("bad magic %x", data[0:4])
	}
	if le.Uint32(data[4:]) != 2 {
		t.Fatal("bad version")
	}
	if int(le.Uint32(data[8:])) != len(data) {
		t.Fatalf("header length %d != %d", le.Uint32(data[8:]), len(data))
	}
	jl := int(le.Uint32(data[12:]))
	if jl%4 != 0 || le.Uint32(data[16:]) != 0x4E4F534A {
		t.Fatalf("bad JSON chunk len=%d type=%x", jl, le.Uint32(data[16:]))
	}
	jsonBytes := data[20 : 20+jl]
	binOff := 20 + jl
	bl := int(le.Uint32(data[binOff:]))
	if bl%4 != 0 || le.Uint32(data[binOff+4:]) != 0x004E4942 {
		t.Fatalf("bad BIN chunk len=%d", bl)
	}
	if binOff+8+bl != len(data) {
		t.Fatal("BIN chunk does not end file")
	}

	var doc gltfDoc
	if err := json.Unmarshal(jsonBytes, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Asset["version"] != "2.0" || len(doc.Meshes) != 1 || len(doc.Materials) != 1 {
		t.Fatalf("unexpected doc: %+v", doc.Asset)
	}
	if doc.Materials[0].Name != "copper" || doc.Materials[0].PBR.MetallicFactor != 0.9 {
		t.Fatalf("material: %+v", doc.Materials[0])
	}
	if doc.Buffers[0].ByteLength != bl {
		t.Fatalf("buffer length %d != BIN chunk %d", doc.Buffers[0].ByteLength, bl)
	}
	for _, bv := range doc.BufferViews {
		if bv.ByteOffset%4 != 0 || bv.ByteOffset+bv.ByteLength > bl {
			t.Fatalf("bad buffer view %+v", bv)
		}
	}
	pos := doc.Accessors[0]
	if pos.Count != 24 || pos.Max[2] != 3 || pos.Min[0] != 0 {
		t.Fatalf("position accessor %+v", pos)
	}
	if doc.Accessors[2].Count != 36 {
		t.Fatalf("index count %d", doc.Accessors[2].Count)
	}
}

func TestGLBUnknownMaterialAndEmpty(t *testing.T) {
	s := boxScene()
	s.Meshes[0].Material = "nonexistent"
	data, err := EncodeGLB(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"name":"default"`)) {
		t.Fatal("expected fallback to default material")
	}
	if _, err := EncodeGLB(&Scene{}); err != nil {
		t.Fatalf("empty scene: %v", err)
	}
}

func TestSTLBinary(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteSTLBinary(&buf, boxScene()); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	n := binary.LittleEndian.Uint32(b[80:])
	if n != 12 {
		t.Fatalf("triangles = %d", n)
	}
	if len(b) != 84+50*12 {
		t.Fatalf("size = %d", len(b))
	}
	nz := math.Float32frombits(binary.LittleEndian.Uint32(b[84+8:]))
	if math.Abs(float64(nz)-1) > 1e-6 {
		t.Fatalf("first facet normal z = %v", nz)
	}
}

func TestSTLASCII(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteSTLASCII(&buf, boxScene()); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	if !strings.HasPrefix(s, "solid test_scene\n") || !strings.HasSuffix(s, "endsolid test_scene\n") {
		t.Fatalf("bad framing: %q", s[:40])
	}
	if c := strings.Count(s, "facet normal"); c != 12 {
		t.Fatalf("facets = %d", c)
	}
	if c := strings.Count(s, "vertex "); c != 36 {
		t.Fatalf("vertices = %d", c)
	}
}

func TestOBJMultiMeshOffsets(t *testing.T) {
	s := boxScene()
	m2 := Mesh{Name: "second"}
	m2.AddBox([3]float64{5, 5, 5}, [3]float64{6, 6, 6})
	s.Meshes = append(s.Meshes, m2)
	var buf bytes.Buffer
	if err := WriteOBJ(&buf, s); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if c := strings.Count(out, "\nv "); c != 48 {
		t.Fatalf("v lines = %d", c)
	}
	if c := strings.Count(out, "\nvn "); c != 48 {
		t.Fatalf("vn lines = %d", c)
	}
	if c := strings.Count(out, "\nf "); c != 24 {
		t.Fatalf("faces = %d", c)
	}
	if !strings.Contains(out, "f 25//25 26//26 27//27") {
		t.Fatal("second mesh indices not offset by first mesh vertices")
	}
}

func TestSmoothNormalsDerived(t *testing.T) {
	m := Mesh{Vertices: [][3]float64{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}, Indices: []uint32{0, 1, 2}}
	for _, n := range m.VertexNormals() {
		if n != [3]float64{0, 0, 1} {
			t.Fatalf("normal %v", n)
		}
	}
}

func TestValidation(t *testing.T) {
	bad := []Mesh{
		{Vertices: [][3]float64{{0, 0, 0}}, Indices: []uint32{0, 0}},
		{Vertices: [][3]float64{{0, 0, 0}}, Indices: []uint32{0, 0, 5}},
		{Vertices: [][3]float64{{math.NaN(), 0, 0}}, Indices: []uint32{0, 0, 0}},
		{Vertices: [][3]float64{{0, 0, 0}}, Normals: [][3]float64{}, Indices: []uint32{0, 0, 0}},
	}
	for i := range bad {
		if _, err := EncodeGLB(&Scene{Meshes: []Mesh{bad[i]}}); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
	if _, err := EncodeGLB(nil); err == nil {
		t.Error("nil scene should error")
	}
}

func TestMaterialPresets(t *testing.T) {
	names := MaterialNames()
	if len(names) < 5 {
		t.Fatalf("names: %v", names)
	}
	if _, ok := MaterialPreset(DefaultMaterial); !ok {
		t.Fatal("no default preset")
	}
	if m, ok := MaterialPreset("glass_tint"); !ok || m.BaseColor[3] >= 1 {
		t.Fatalf("glass preset: %+v", m)
	}
}
