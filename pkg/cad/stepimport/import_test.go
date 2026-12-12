package stepimport

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/cad/step3d"
)

func buildBoxSTEP(baseID int, name string, x0, y0, z0, x1, y1, z1 float64) string {
	var sb strings.Builder
	pts := [8][3]float64{
		{x0, y0, z0}, {x1, y0, z0}, {x1, y1, z0}, {x0, y1, z0},
		{x0, y0, z1}, {x1, y0, z1}, {x1, y1, z1}, {x0, y1, z1},
	}
	for i, p := range pts {
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('P%d',(%.4f,%.4f,%.4f));\n", baseID+i, i, p[0], p[1], p[2])
	}
	faces := [6][4]int{
		{0, 3, 2, 1}, {4, 5, 6, 7},
		{0, 1, 5, 4}, {2, 3, 7, 6},
		{0, 4, 7, 3}, {1, 2, 6, 5},
	}
	faceIDs := make([]string, 6)
	for f, q := range faces {
		pl := baseID + 10 + f*3
		fb := pl + 1
		af := pl + 2
		fmt.Fprintf(&sb, "#%d=POLY_LOOP('',(#%d,#%d,#%d,#%d));\n", pl, baseID+q[0], baseID+q[1], baseID+q[2], baseID+q[3])
		fmt.Fprintf(&sb, "#%d=FACE_OUTER_BOUND('',#%d,.T.);\n", fb, pl)
		fmt.Fprintf(&sb, "#%d=ADVANCED_FACE('F%d',(#%d),#999,.T.);\n", af, f, fb)
		faceIDs[f] = fmt.Sprintf("#%d", af)
	}
	sh := baseID + 30
	sol := baseID + 31
	fmt.Fprintf(&sb, "#%d=CLOSED_SHELL('',(%s));\n", sh, strings.Join(faceIDs, ","))
	fmt.Fprintf(&sb, "#%d=MANIFOLD_SOLID_BREP('%s',#%d);\n", sol, name, sh)
	return sb.String()
}

func TestParseSTEP_HeaderPlacementsAndRoundTripWithStep3D(t *testing.T) {
	t.Parallel()

	var sb strings.Builder
	sb.WriteString("ISO-10303-21;\nHEADER;\n")
	sb.WriteString("FILE_DESCRIPTION(('Nullpunkt Avionics Tray Assembly'),'2;1');\n")
	sb.WriteString("FILE_NAME('tray.step','2026-12-12T10:00:00',('Cinder'),('Nullpunkt'),'Gongjang','Aperture','');\n")
	sb.WriteString("FILE_SCHEMA(('AP242_MANAGED_MODEL_BASED_3D_ENGINEERING_MIM_LF'));\n")
	sb.WriteString("ENDSEC;\nDATA;\n")
	sb.WriteString("/* Millimeter SI units */\n")
	sb.WriteString("#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n")
	sb.WriteString("#2=CARTESIAN_POINT('Origin',(0.0,0.0,0.0));\n")
	sb.WriteString("#3=DIRECTION('ZAxis',(0.0,0.0,1.0));\n")
	sb.WriteString("#4=DIRECTION('XAxis',(1.0,0.0,0.0));\n")
	sb.WriteString("#5=AXIS2_PLACEMENT_3D('WorldFrame',#2,#3,#4);\n")
	sb.WriteString(buildBoxSTEP(100, "SUBSTRATE", -25, -20, 0, 25, 20, 1.6))
	sb.WriteString(buildBoxSTEP(200, "MODULE_A", -10, -5, 1.6, 10, 5, 8.6))
	sb.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")
	raw := []byte(sb.String())

	imp, err := ParseSTEP(raw)
	if err != nil {
		t.Fatalf("ParseSTEP: %v", err)
	}
	if imp.Header.FileName != "tray.step" || len(imp.Header.Schemas) != 1 || imp.Header.Schemas[0] != "AP242_MANAGED_MODEL_BASED_3D_ENGINEERING_MIM_LF" {
		t.Fatalf("unexpected Header: %+v", imp.Header)
	}
	if imp.UnitName != "mm" || math.Abs(imp.UnitScaleToMeters-0.001) > 1e-9 {
		t.Fatalf("unexpected units: %s scale=%g", imp.UnitName, imp.UnitScaleToMeters)
	}
	if len(imp.Directions) != 2 || len(imp.Placements) != 1 || imp.Placements[0].Name != "WorldFrame" {
		t.Fatalf("unexpected directions/placements: dirs=%d placements=%+v", len(imp.Directions), imp.Placements)
	}
	if len(imp.Solids) != 2 || len(imp.MeshBuffers) != 2 {
		t.Fatalf("expected 2 solids & 2 MeshBuffers, got solids=%d meshes=%d", len(imp.Solids), len(imp.MeshBuffers))
	}
	totalTris := 0
	for _, mb := range imp.MeshBuffers {
		totalTris += mb.TriangleCount()
		if mb.BBox.IsEmpty() {
			t.Fatalf("MeshBuffer %q has empty BBox", mb.RevisionID)
		}
	}
	if totalTris != 24 {
		t.Fatalf("total triangles = %d, want 24", totalTris)
	}
	if !imp.HasBounds || math.Abs(imp.BoundsMin.X-(-25)) > 1e-4 || math.Abs(imp.BoundsMax.Z-8.6) > 1e-4 {
		t.Fatalf("unexpected bounds: min=%+v max=%+v", imp.BoundsMin, imp.BoundsMax)
	}

	// Cross-check parity against Gongjang-core/pkg/cad/step3d.ParseSTEP.
	refMesh, err := step3d.ParseSTEP(raw)
	if err != nil {
		t.Fatalf("step3d.ParseSTEP: %v", err)
	}
	if len(refMesh.Triangles) != totalTris {
		t.Fatalf("stepimport triangles=%d != step3d triangles=%d", totalTris, len(refMesh.Triangles))
	}
}

func TestParseSTEP_EdgeLoopAndMetersUnits(t *testing.T) {
	t.Parallel()

	stepText := `ISO-10303-21;
HEADER;
FILE_DESCRIPTION(('EdgeLoop Plate'),'2;1');
FILE_NAME('plate.step','2026-01-01T00:00:00',('Eng'),('NP'),'CAD','CAD','');
FILE_SCHEMA(('AUTOMOTIVE_DESIGN'));
ENDSEC;
DATA;
#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT($,.METRE.));
#10=CARTESIAN_POINT('P0',(0.0,0.0,0.0));
#11=CARTESIAN_POINT('P1',(1.0,0.0,0.0));
#12=CARTESIAN_POINT('P2',(1.0,2.0,0.0));
#13=CARTESIAN_POINT('P3',(0.0,2.0,0.0));
#20=VERTEX_POINT('',#10);
#21=VERTEX_POINT('',#11);
#22=VERTEX_POINT('',#12);
#23=VERTEX_POINT('',#13);
#30=EDGE_CURVE('',#20,#21,#99,.T.);
#31=EDGE_CURVE('',#22,#21,#99,.T.);
#32=EDGE_CURVE('',#22,#23,#99,.T.);
#33=EDGE_CURVE('',#23,#20,#99,.T.);
#40=ORIENTED_EDGE('',*,*,#30,.T.);
#41=ORIENTED_EDGE('',*,*,#31,.F.);
#42=ORIENTED_EDGE('',*,*,#32,.T.);
#43=ORIENTED_EDGE('',*,*,#33,.T.);
#50=EDGE_LOOP('OuterLoop',(#40,#41,#42,#43));
#51=FACE_OUTER_BOUND('',#50,.T.);
#60=ADVANCED_FACE('PlateFace',(#51),#98,.T.);
ENDSEC;
END-ISO-10303-21;
`
	imp, err := ParseSTEP([]byte(stepText))
	if err != nil {
		t.Fatalf("ParseSTEP(edge_loop): %v", err)
	}
	if imp.UnitName != "m" || imp.UnitScaleToMeters != 1.0 {
		t.Fatalf("expected metre units, got %s (%g)", imp.UnitName, imp.UnitScaleToMeters)
	}
	if len(imp.MeshBuffers) != 1 || imp.MeshBuffers[0].TriangleCount() != 2 {
		t.Fatalf("expected 1 loose MeshBuffer with 2 triangles, got %+v", imp.MeshBuffers)
	}
}

func TestParseSTEP_HostileInputsRejected(t *testing.T) {
	t.Parallel()

	oversized := make([]byte, MaxSTEPBytes+1)
	copy(oversized, "ISO-10303-21;DATA;")

	deep := "ISO-10303-21;DATA;#1=CARTESIAN_POINT(''," + strings.Repeat("(", MaxParenDepth+5) + "0.,0.,0." + strings.Repeat(")", MaxParenDepth+5) + ");ENDSEC;"

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"missing_marker", []byte("DATA;#1=CARTESIAN_POINT('',(0.,0.,0.));ENDSEC;")},
		{"missing_data", []byte("ISO-10303-21;HEADER;ENDSEC;END-ISO-10303-21;")},
		{"oversized", oversized},
		{"deep_parens", []byte(deep)},
		{"nan_coord", []byte("ISO-10303-21;DATA;#1=CARTESIAN_POINT('',(NaN,0.,0.));ENDSEC;")},
		{"inf_coord", []byte("ISO-10303-21;DATA;#1=CARTESIAN_POINT('',(Inf,0.,0.));ENDSEC;")},
		{"unterminated_comment", []byte("ISO-10303-21;/* unclosed DATA;")},
		{"cyclic_only", []byte("ISO-10303-21;DATA;#1=MANIFOLD_SOLID_BREP('X',#1);ENDSEC;")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseSTEP(tc.data); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseSTEP_QuotedSectionMarkersUnclosedParensAndUnitIsolation(t *testing.T) {
	t.Parallel()

	// Quoted 'DATA;' / 'ENDSEC;' in HEADER and 'SI_UNIT .METRE.' in a PRODUCT string
	// must not hijack section extraction or override millimeter SI_UNIT scaling.
	stepText := "ISO-10303-21;\nHEADER;\n" +
		"FILE_DESCRIPTION(('Note containing DATA; and ENDSEC; tokens'),'2;1');\n" +
		"ENDSEC;\nDATA;\n" +
		"#1=PRODUCT('SI_UNIT .METRE. description','P1','',());\n" +
		"#2=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n" +
		buildBoxSTEP(100, "PART #1", 0, 0, 0, 10, 10, 5) +
		"ENDSEC;\nEND-ISO-10303-21;\n"

	imp, err := ParseSTEP([]byte(stepText))
	if err != nil {
		t.Fatalf("ParseSTEP with quoted markers failed: %v", err)
	}
	if imp.UnitName != "mm" || math.Abs(imp.UnitScaleToMeters-0.001) > 1e-12 {
		t.Fatalf("PRODUCT string hijacked units: got %s (%g), want mm (0.001)", imp.UnitName, imp.UnitScaleToMeters)
	}
	if len(imp.Solids) != 1 || imp.Solids[0].Name != "PART #1" {
		t.Fatalf("unexpected solids: %+v", imp.Solids)
	}

	// Unclosed '(' in entity must return an error.
	if _, err := ParseSTEP([]byte("ISO-10303-21;DATA;#1=CARTESIAN_POINT('',(0.,0.,0.);ENDSEC;")); err == nil {
		t.Fatal("expected error on unclosed parenthesis")
	}
	// Unterminated quote must return an error.
	if _, err := ParseSTEP([]byte("ISO-10303-21;DATA;#1=CARTESIAN_POINT('unclosed,(0.,0.,0.));ENDSEC;")); err == nil {
		t.Fatal("expected error on unterminated string literal")
	}
}
