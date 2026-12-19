package nesting

import (
	"github.com/klauspost/compress/zip"
	"bytes"
	"github.com/klauspost/compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strconv"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/compute"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

var fixed3MFEpoch = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

// ExportShellBinarySTL validates watertight manifoldness and writes a binary STL
// mesh in millimeter units.
func ExportShellBinarySTL(headerLabel string, tris []TriangleMM) ([]byte, error) {
	if _, err := ValidateWatertightMesh(tris); err != nil {
		return nil, err
	}
	clean := sanitizeHeaderText(headerLabel)
	if clean == "" {
		clean = "Nullpunkt Thin-Wall Shell (mm)"
	}
	// Binary STL header must not start with "solid " so slicers do not confuse it with ASCII STL.
	if len(clean) >= 5 && (clean[:5] == "solid" || clean[:5] == "SOLID") {
		clean = "Nullpunkt_" + clean
	}
	header := make([]byte, 80)
	copy(header, clean)

	var b bytes.Buffer
	b.Grow(84 + 50*len(tris))
	b.Write(header)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(tris)))

	for _, tr := range tris {
		n := tr.N
		if n.Norm() < 1e-12 {
			n = tr.B.Sub(tr.A).Cross(tr.C.Sub(tr.A)).Normalized()
		}
		for _, v := range [4]math3d.Vec3{n, tr.A, tr.B, tr.C} {
			_ = binary.Write(&b, binary.LittleEndian, float32(v.X))
			_ = binary.Write(&b, binary.LittleEndian, float32(v.Y))
			_ = binary.Write(&b, binary.LittleEndian, float32(v.Z))
		}
		_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	}
	return b.Bytes(), nil
}

// ExportShellASCIISTL validates watertight manifoldness and writes an ASCII STL
// solid in millimeter units.
func ExportShellASCIISTL(solidName string, tris []TriangleMM) ([]byte, error) {
	if _, err := ValidateWatertightMesh(tris); err != nil {
		return nil, err
	}
	name := sanitizeHeaderText(solidName)
	if name == "" {
		name = "thin_wall_shell"
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "solid %s\n", name)
	for _, tr := range tris {
		n := tr.N
		if n.Norm() < 1e-12 {
			n = tr.B.Sub(tr.A).Cross(tr.C.Sub(tr.A)).Normalized()
		}
		fmt.Fprintf(&b, "  facet normal %.6e %.6e %.6e\n    outer loop\n", n.X, n.Y, n.Z)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", tr.A.X, tr.A.Y, tr.A.Z)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", tr.B.X, tr.B.Y, tr.B.Z)
		fmt.Fprintf(&b, "      vertex %.6e %.6e %.6e\n", tr.C.X, tr.C.Y, tr.C.Z)
		b.WriteString("    endloop\n  endfacet\n")
	}
	fmt.Fprintf(&b, "endsolid %s\n", name)
	return b.Bytes(), nil
}

// ExportShell3MF validates watertight manifoldness of every section in sections
// and packages them into a pure-Go OPC .3mf archive with deduplicated indexed
// millimeter vertices in 3D/3dmodel.model, [Content_Types].xml, and _rels/.rels.
func ExportShell3MF(title string, sections []ShellSectionMesh, metadata map[string]string) ([]byte, error) {
	if len(sections) == 0 {
		return nil, fmt.Errorf("%w: no shell sections to export", ErrInvalidShellSpec)
	}
	if title == "" {
		title = "Nullpunkt Thin-Wall Shell"
	}

	// Validate watertightness, deduplicate vertices, and serialize per-section XML
	// concurrently while preserving deterministic section order.
	secXML := make([][]byte, len(sections))
	secErrs := make([]error, len(sections))
	compute.RunIndexedParallel(len(sections), 0, func(idx int) {
		sec := sections[idx]
		verts, idxTris, err := validateAndIndexTriangles(sec.Triangles)
		if err != nil {
			secErrs[idx] = fmt.Errorf("3mf object %d (%s): %w", idx+1, sec.Name, err)
			return
		}
		objID := idx + 1
		objName := sec.Name
		if objName == "" {
			objName = fmt.Sprintf("section_%02d", objID)
		}
		buf := make([]byte, 0, len(verts)*52+len(idxTris)*44+160)
		buf = append(buf, `    <object id="`...)
		buf = strconv.AppendInt(buf, int64(objID), 10)
		buf = append(buf, `" name="`...)
		buf = append(buf, xmlEscape(objName)...)
		buf = append(buf, `" type="model">`+"\n      <mesh>\n        <vertices>\n"...)
		for _, v := range verts {
			buf = append(buf, `          <vertex x="`...)
			buf = strconv.AppendFloat(buf, v.X, 'f', 4, 64)
			buf = append(buf, `" y="`...)
			buf = strconv.AppendFloat(buf, v.Y, 'f', 4, 64)
			buf = append(buf, `" z="`...)
			buf = strconv.AppendFloat(buf, v.Z, 'f', 4, 64)
			buf = append(buf, `"/>`+"\n"...)
		}
		buf = append(buf, "        </vertices>\n        <triangles>\n"...)
		for _, ft := range idxTris {
			buf = append(buf, `          <triangle v1="`...)
			buf = strconv.AppendInt(buf, int64(ft[0]), 10)
			buf = append(buf, `" v2="`...)
			buf = strconv.AppendInt(buf, int64(ft[1]), 10)
			buf = append(buf, `" v3="`...)
			buf = strconv.AppendInt(buf, int64(ft[2]), 10)
			buf = append(buf, `"/>`+"\n"...)
		}
		buf = append(buf, "        </triangles>\n      </mesh>\n    </object>\n"...)
		secXML[idx] = buf
	})
	for _, err := range secErrs {
		if err != nil {
			return nil, err
		}
	}

	totalXMLBytes := 1024 + len(sections)*32
	for _, b := range secXML {
		totalXMLBytes += len(b)
	}
	var modelXML bytes.Buffer
	modelXML.Grow(totalXMLBytes)
	modelXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	modelXML.WriteString(`<model unit="millimeter" xml:lang="en-US" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">` + "\n")
	fmt.Fprintf(&modelXML, `  <metadata name="Title">%s</metadata>`+"\n", xmlEscape(title))
	fmt.Fprintf(&modelXML, `  <metadata name="Application">Nullpunkt</metadata>`+"\n")

	metaKeys := make([]string, 0, len(metadata))
	for k := range metadata {
		metaKeys = append(metaKeys, k)
	}
	sort.Strings(metaKeys)
	for _, k := range metaKeys {
		fmt.Fprintf(&modelXML, `  <metadata name="%s">%s</metadata>`+"\n", xmlEscape(k), xmlEscape(metadata[k]))
	}

	modelXML.WriteString("  <resources>\n")
	for _, b := range secXML {
		modelXML.Write(b)
	}
	modelXML.WriteString("  </resources>\n  <build>\n")
	for idx := range sections {
		fmt.Fprintf(&modelXML, `    <item objectid="%d"/>`+"\n", idx+1)
	}
	modelXML.WriteString("  </build>\n</model>\n")

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	addEntry := func(name string, payload []byte) error {
		hdr := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: fixed3MFEpoch,
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(payload)
		return err
	}

	const contentTypesXML = `<?xml version="1.0" encoding="UTF-8"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="model" ContentType="application/vnd.ms-package.3dmanufacturing-3dmodel+xml"/>` +
		`</Types>`
	const relsXML = `<?xml version="1.0" encoding="UTF-8"?>` +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Target="/3D/3dmodel.model" Id="rel0" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/>` +
		`</Relationships>`

	if err := addEntry("[Content_Types].xml", []byte(contentTypesXML)); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := addEntry("_rels/.rels", []byte(relsXML)); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := addEntry("3D/3dmodel.model", modelXML.Bytes()); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return zipBuf.Bytes(), nil
}

type qVertSlot struct {
	key     qVert
	idPlus1 uint32
}

func hashQVert(q qVert) uint64 {
	h := uint64(q.x)*0x9e3779b97f4a7c15 ^ uint64(q.y)*0xbf58476d1ce4e5b9 ^ uint64(q.z)*0x94d049bb133111eb
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	return h
}

type halfEdgeSlot struct {
	key   uint64
	count uint32
}

func hashHalfEdge(k uint64) uint64 {
	k ^= k >> 30
	k *= 0xbf58476d1ce4e5b9
	k ^= k >> 27
	k *= 0x94d049bb133111eb
	k ^= k >> 31
	return k
}

// validateAndIndexTriangles validates watertight 2-manifold topology and
// deduplicates vertices in a single flat open-addressed pass (zero Go maps).
func validateAndIndexTriangles(tris []TriangleMM) ([]math3d.Vec3, [][3]int, error) {
	if len(tris) < 4 {
		return nil, nil, fmt.Errorf("%w: too few triangles (%d)", ErrNonManifoldMesh, len(tris))
	}

	estVerts := len(tris)/2 + 16
	vSize := 64
	for vSize < estVerts*2 {
		vSize <<= 1
	}
	vSlots := make([]qVertSlot, vSize)
	vMask := uint64(vSize - 1)
	verts := make([]math3d.Vec3, 0, estVerts)

	growVerts := func() {
		newSize := len(vSlots) * 2
		newMask := uint64(newSize - 1)
		ns := make([]qVertSlot, newSize)
		for i := range vSlots {
			if vSlots[i].idPlus1 == 0 {
				continue
			}
			p := hashQVert(vSlots[i].key) & newMask
			for ns[p].idPlus1 != 0 {
				p = (p + 1) & newMask
			}
			ns[p] = vSlots[i]
		}
		vSlots = ns
		vMask = newMask
	}

	lookupVert := func(v math3d.Vec3) (int, error) {
		if !v.IsFinite() {
			return -1, fmt.Errorf("%w: non-finite vertex (%v)", ErrNonManifoldMesh, v)
		}
		q := quantizeVert(v)
		p := hashQVert(q) & vMask
		for {
			s := &vSlots[p]
			if s.idPlus1 == 0 {
				idx := len(verts)
				s.key = q
				s.idPlus1 = uint32(idx + 1)
				verts = append(verts, v)
				if len(verts)*10 >= len(vSlots)*7 {
					growVerts()
				}
				return idx, nil
			}
			if s.key == q {
				return int(s.idPlus1 - 1), nil
			}
			p = (p + 1) & vMask
		}
	}

	eSize := 64
	for eSize < len(tris)*6 {
		eSize <<= 1
	}
	eSlots := make([]halfEdgeSlot, eSize)
	eMask := uint64(eSize - 1)
	addHalfEdge := func(u, v int) {
		key := (uint64(uint32(u)) << 32) | uint64(uint32(v))
		p := hashHalfEdge(key) & eMask
		for {
			s := &eSlots[p]
			if s.count == 0 {
				s.key = key
				s.count = 1
				return
			}
			if s.key == key {
				s.count++
				return
			}
			p = (p + 1) & eMask
		}
	}
	getHalfEdgeCount := func(u, v uint32) uint32 {
		key := (uint64(u) << 32) | uint64(v)
		p := hashHalfEdge(key) & eMask
		for {
			s := &eSlots[p]
			if s.count == 0 {
				return 0
			}
			if s.key == key {
				return s.count
			}
			p = (p + 1) & eMask
		}
	}

	outTris := make([][3]int, len(tris))
	var vol6 float64
	for ti, tr := range tris {
		if !tr.N.IsFinite() {
			return nil, nil, fmt.Errorf("%w: non-finite normal at triangle %d", ErrNonManifoldMesh, ti)
		}
		ia, err := lookupVert(tr.A)
		if err != nil {
			return nil, nil, err
		}
		ib, err := lookupVert(tr.B)
		if err != nil {
			return nil, nil, err
		}
		ic, err := lookupVert(tr.C)
		if err != nil {
			return nil, nil, err
		}
		if ia == ib || ib == ic || ic == ia {
			return nil, nil, fmt.Errorf("%w: degenerate collapsed triangle %d", ErrNonManifoldMesh, ti)
		}
		addHalfEdge(ia, ib)
		addHalfEdge(ib, ic)
		addHalfEdge(ic, ia)
		outTris[ti] = [3]int{ia, ib, ic}
		vol6 += tr.A.Dot(tr.B.Cross(tr.C))
	}

	boundary := 0
	nonManifold := 0
	for i := range eSlots {
		cnt := eSlots[i].count
		if cnt == 0 {
			continue
		}
		u := uint32(eSlots[i].key >> 32)
		v := uint32(eSlots[i].key)
		revCnt := getHalfEdgeCount(v, u)
		if cnt > 1 {
			nonManifold++
		}
		if revCnt == 0 {
			boundary++
		} else if revCnt != cnt {
			nonManifold++
		}
	}
	signedVol := vol6 / 6.0
	if boundary != 0 || nonManifold != 0 || signedVol <= 1e-3 {
		return nil, nil, fmt.Errorf("%w: boundary_edges=%d non_manifold_edges=%d signed_vol=%.4f mm^3",
			ErrNonManifoldMesh, boundary, nonManifold, signedVol)
	}
	return verts, outTris, nil
}

func indexDeduplicatedTriangles(tris []TriangleMM) ([]math3d.Vec3, [][3]int) {
	estVerts := len(tris)/2 + 16
	size := 64
	for size < estVerts*2 {
		size <<= 1
	}
	slots := make([]qVertSlot, size)
	mask := uint64(size - 1)
	verts := make([]math3d.Vec3, 0, estVerts)
	outTris := make([][3]int, len(tris))

	grow := func() {
		newSize := len(slots) * 2
		newMask := uint64(newSize - 1)
		newSlots := make([]qVertSlot, newSize)
		for i := range slots {
			if slots[i].idPlus1 == 0 {
				continue
			}
			p := hashQVert(slots[i].key) & newMask
			for newSlots[p].idPlus1 != 0 {
				p = (p + 1) & newMask
			}
			newSlots[p] = slots[i]
		}
		slots = newSlots
		mask = newMask
	}

	lookup := func(v math3d.Vec3) int {
		q := quantizeVert(v)
		p := hashQVert(q) & mask
		for {
			s := &slots[p]
			if s.idPlus1 == 0 {
				idx := len(verts)
				s.key = q
				s.idPlus1 = uint32(idx + 1)
				verts = append(verts, v)
				if len(verts)*10 >= len(slots)*7 {
					grow()
				}
				return idx
			}
			if s.key == q {
				return int(s.idPlus1 - 1)
			}
			p = (p + 1) & mask
		}
	}
	for i, tr := range tris {
		outTris[i] = [3]int{
			lookup(tr.A),
			lookup(tr.B),
			lookup(tr.C),
		}
	}
	return verts, outTris
}

// WriteShellBinarySTL writes a binary STL file atomically after safeio path validation.
func WriteShellBinarySTL(outPath, headerLabel string, tris []TriangleMM) error {
	if err := validateSafeOutputPath(outPath); err != nil {
		return err
	}
	data, err := ExportShellBinarySTL(headerLabel, tris)
	if err != nil {
		return err
	}
	return safeio.WriteFileAtomic(outPath, data, 0o644)
}

// WriteShell3MF writes a 3MF slicer package atomically after safeio path validation.
func WriteShell3MF(outPath, title string, sections []ShellSectionMesh, metadata map[string]string) error {
	if err := validateSafeOutputPath(outPath); err != nil {
		return err
	}
	data, err := ExportShell3MF(title, sections, metadata)
	if err != nil {
		return err
	}
	return safeio.WriteFileAtomic(outPath, data, 0o644)
}
