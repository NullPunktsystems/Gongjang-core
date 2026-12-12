package step3d

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func buildBoxSTEP(baseID int, name string, x0, y0, z0, x1, y1, z1 float64) string {
	var sb strings.Builder
	pts := [8][3]float64{
		{x0, y0, z0}, {x1, y0, z0}, {x1, y1, z0}, {x0, y1, z0},
		{x0, y0, z1}, {x1, y0, z1}, {x1, y1, z1}, {x0, y1, z1},
	}
	for i, p := range pts {
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('',(%.4f,%.4f,%.4f));\n", baseID+i, p[0], p[1], p[2])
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
		fmt.Fprintf(&sb, "#%d=ADVANCED_FACE('',(#%d),#999,.T.);\n", af, fb)
		faceIDs[f] = fmt.Sprintf("#%d", af)
	}
	sh := baseID + 30
	sol := baseID + 31
	fmt.Fprintf(&sb, "#%d=CLOSED_SHELL('',(%s));\n", sh, strings.Join(faceIDs, ","))
	fmt.Fprintf(&sb, "#%d=MANIFOLD_SOLID_BREP('%s',#%d);\n", sol, name, sh)
	return sb.String()
}

func TestParseSTEP_MultiSolidBoxAssembly(t *testing.T) {
	t.Parallel()

	var sb strings.Builder
	sb.WriteString("ISO-10303-21;\nHEADER;\nENDSEC;\nDATA;\n")
	sb.WriteString("#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n")
	sb.WriteString(buildBoxSTEP(100, "SUBSTRATE", -25, -20, 0, 25, 20, 1.6))
	sb.WriteString(buildBoxSTEP(200, "MOD_A", -10, -5, 1.6, 0, 5, 6.6))
	sb.WriteString(buildBoxSTEP(300, "MOD_B", 5, -4, 1.6, 15, 4, 9.6))
	sb.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")

	mesh, err := ParseSTEP([]byte(sb.String()))
	if err != nil {
		t.Fatalf("ParseSTEP: %v", err)
	}

	if len(mesh.Solids) != 3 {
		t.Errorf("solids = %d, want 3", len(mesh.Solids))
	}
	if len(mesh.Triangles) != 36 {
		t.Errorf("triangles = %d, want 36 (12 per box solid)", len(mesh.Triangles))
	}
	if math.Abs(mesh.BBoxMin[0]-(-25)) > 1e-4 || math.Abs(mesh.BBoxMax[0]-25) > 1e-4 {
		t.Errorf("X bbox [%.3f, %.3f], want [-25, 25]", mesh.BBoxMin[0], mesh.BBoxMax[0])
	}
	if math.Abs(mesh.BBoxMin[1]-(-20)) > 1e-4 || math.Abs(mesh.BBoxMax[1]-20) > 1e-4 {
		t.Errorf("Y bbox [%.3f, %.3f], want [-20, 20]", mesh.BBoxMin[1], mesh.BBoxMax[1])
	}
	if math.Abs(mesh.BBoxMax[2]-9.6) > 1e-4 {
		t.Errorf("Z max = %.3f, want 9.6", mesh.BBoxMax[2])
	}
}

func TestParseSTEP_VendorBRepAndUnits(t *testing.T) {
	t.Parallel()

	vendorSTEP := `ISO-10303-21;
HEADER;
FILE_DESCRIPTION(('Vendor Inductor 3D Model'),'2;1');
FILE_NAME('L_10MM.step','2026-01-01T00:00:00',('Vendor'),('Corp'),'CAD','CAD','');
FILE_SCHEMA(('AUTOMOTIVE_DESIGN'));
ENDSEC;
DATA;
/* Unit block in metres */
#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT($,.METRE.));
#10=CARTESIAN_POINT('P0',(0.0, 0.0, 0.0));
#11=CARTESIAN_POINT('P1',(0.010, 0.0, 0.0));
#12=CARTESIAN_POINT('P2',(0.010, 0.010, 0.0));
#13=CARTESIAN_POINT('P3',(0.0, 0.010, 0.0));
#14=CARTESIAN_POINT('P4',(0.0, 0.0, 0.012));
#15=CARTESIAN_POINT('P5',(0.010, 0.0, 0.012));
#16=CARTESIAN_POINT('P6',(0.010, 0.010, 0.012));
#17=CARTESIAN_POINT('P7',(0.0, 0.010, 0.012));
#20=VERTEX_POINT('',#10);
#21=VERTEX_POINT('',#11);
#22=VERTEX_POINT('',#12);
#23=VERTEX_POINT('',#13);
#24=VERTEX_POINT('',#14);
#25=VERTEX_POINT('',#15);
#26=VERTEX_POINT('',#16);
#27=VERTEX_POINT('',#17);
#30=EDGE_CURVE('',#24,#25,#999,.T.);
#31=EDGE_CURVE('',#26,#25,#999,.T.);
#32=EDGE_CURVE('',#26,#27,#999,.T.);
#33=EDGE_CURVE('',#27,#24,#999,.T.);
#40=ORIENTED_EDGE('',*,*,#30,.T.);
#41=ORIENTED_EDGE('',*,*,#31,.F.);
#42=ORIENTED_EDGE('',*,*,#32,.T.);
#43=ORIENTED_EDGE('',*,*,#33,.T.);
#50=EDGE_LOOP('TopLoop',
  (#40,#41,#42,#43));
#51=FACE_OUTER_BOUND('',#50,.T.);
#60=ADVANCED_FACE('TopFace',(#51),#998,.T.);
#70=POLY_LOOP('BottomPoly',(#10,#13,#12,#11));
#71=FACE_OUTER_BOUND('',#70,.T.);
#72=ADVANCED_FACE('BottomFace',(#71),#998,.T.);
#80=CLOSED_SHELL('InductorBody',(#60,#72));
#90=MANIFOLD_SOLID_BREP('VENDOR_IND_10MM',#80);
ENDSEC;
END-ISO-10303-21;
`

	mesh, err := ParseSTEP([]byte(vendorSTEP))
	if err != nil {
		t.Fatalf("ParseSTEP(vendor): %v", err)
	}
	if len(mesh.Solids) != 1 || mesh.Solids[0].Name != "VENDOR_IND_10MM" {
		t.Fatalf("unexpected solids: %+v", mesh.Solids)
	}
	if len(mesh.Triangles) != 4 {
		t.Errorf("triangles = %d, want 4 (2 quads)", len(mesh.Triangles))
	}
	if math.Abs(mesh.BBoxMax[0]-10.0) > 1e-5 || math.Abs(mesh.BBoxMax[1]-10.0) > 1e-5 || math.Abs(mesh.BBoxMax[2]-12.0) > 1e-5 {
		t.Errorf("BBoxMax = %v, want [10, 10, 12] mm", mesh.BBoxMax)
	}
}

func TestParseSTEP_HostileInputsNeverPanic(t *testing.T) {
	t.Parallel()

	oversized := make([]byte, MaxSTEPBytes+1)
	copy(oversized, "ISO-10303-21;DATA;")

	var tooMany strings.Builder
	tooMany.WriteString("ISO-10303-21;\nDATA;\n")
	for i := 1; i <= MaxSTEPEntities+5; i++ {
		tooMany.WriteString("#1=CARTESIAN_POINT('',(0.,0.,0.));\n")
	}
	tooMany.WriteString("ENDSEC;\n")

	deepNested := "ISO-10303-21;DATA;#1=CARTESIAN_POINT(''," + strings.Repeat("(", 200) + "0.,0.,0." + strings.Repeat(")", 200) + ");ENDSEC;"

	tests := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: nil},
		{name: "no header", data: []byte("DATA;#1=CARTESIAN_POINT('',(0.,0.,0.));ENDSEC;")},
		{name: "no data section", data: []byte("ISO-10303-21;HEADER;ENDSEC;END-ISO-10303-21;")},
		{name: "oversized > 16 MiB", data: oversized},
		{name: "exceeds 100k entities", data: []byte(tooMany.String())},
		{name: "deeply nested parens", data: []byte(deepNested)},
		{name: "dangling cyclic refs", data: []byte("ISO-10303-21;DATA;#1=MANIFOLD_SOLID_BREP('X',#1);#2=ADVANCED_FACE('',(#2),#2,.T.);ENDSEC;")},
		{name: "NaN coordinates", data: []byte("ISO-10303-21;DATA;#1=CARTESIAN_POINT('',(NaN,Inf,0.));ENDSEC;")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseSTEP(tt.data)
			if err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestCheck3DMechanicalClashes(t *testing.T) {
	t.Parallel()

	makeAssembly := func() AssemblySpec {
		return AssemblySpec{
			Name:            "AVIONICS_TRAY",
			BaseThicknessMM: 1.6,
			Enclosure: EnclosureBox{
				Name:  "AVIONICS_BAY",
				MinMM: [3]float64{-40, -30, -8},
				MaxMM: [3]float64{40, 30, 15},
			},
			Bodies: []Body3D{
				{
					ID:        "U1",
					XMM:       0,
					YMM:       0,
					WidthMM:   10,
					LengthMM:  10,
					Side:      "top",
					HeightZMM: 2.0,
				},
				{
					ID:        "C_BOT",
					XMM:       0,
					YMM:       0,
					WidthMM:   6,
					LengthMM:  6,
					Side:      "bottom",
					HeightZMM: 2.0,
				},
			},
		}
	}

	t.Run("clean assembly passes with opposite-side bodies", func(t *testing.T) {
		t.Parallel()
		spec := makeAssembly()
		rep, err := Check3DMechanicalClashes(spec, nil, 0.5)
		if err != nil {
			t.Fatalf("Check3DMechanicalClashes: %v", err)
		}
		if !rep.Passed || len(rep.Violations) != 0 {
			t.Errorf("expected clean assembly to pass, violations: %+v", rep.Violations)
		}
	})

	t.Run("tall inductor hits bay roof", func(t *testing.T) {
		t.Parallel()
		spec := makeAssembly()
		spec.Bodies = append(spec.Bodies, Body3D{
			ID:        "L1",
			XMM:       15,
			YMM:       0,
			WidthMM:   8,
			LengthMM:  8,
			Side:      "top",
			HeightZMM: 14.0, // 1.6 + 14.0 = 15.6 mm > 15.0 mm roof
		})
		rep, err := Check3DMechanicalClashes(spec, nil, 0.5)
		if err != nil {
			t.Fatalf("Check3DMechanicalClashes: %v", err)
		}
		if rep.Passed {
			t.Fatal("expected roof collision to fail")
		}
		foundLid := false
		for _, v := range rep.Violations {
			if v.Kind == ClashEnclosureLid && v.ItemA == "L1" {
				foundLid = true
				if math.Abs(v.PenetrationMM-0.6) > 1e-4 {
					t.Errorf("penetration = %.4f, want 0.6000", v.PenetrationMM)
				}
			}
		}
		if !foundLid {
			t.Errorf("expected ClashEnclosureLid for L1, got %+v", rep.Violations)
		}
	})

	t.Run("body-to-body 3D interference and custom STEP body", func(t *testing.T) {
		t.Parallel()
		spec := makeAssembly()
		spec.Bodies = append(spec.Bodies, Body3D{
			ID:        "C1",
			XMM:       8,
			YMM:       0,
			WidthMM:   2,
			LengthMM:  2,
			Side:      "top",
			HeightZMM: 2.0,
		})
		custom := map[string]Mesh3D{
			"C1": {
				Name: "C1_STEP",
				Vertices: [][3]float64{
					{-4, -2, 0}, {4, -2, 0}, {4, 2, 0}, {-4, 2, 0},
					{-4, -2, 5}, {4, -2, 5}, {4, 2, 5}, {-4, 2, 5},
				},
			},
		}
		rep, err := Check3DMechanicalClashes(spec, custom, 0.5)
		if err != nil {
			t.Fatalf("Check3DMechanicalClashes: %v", err)
		}
		if rep.Passed {
			t.Fatal("expected body interference to fail")
		}
		foundComp := false
		for _, v := range rep.Violations {
			if v.Kind == ClashComponentInterference && v.Severity == "error" {
				foundComp = true
			}
		}
		if !foundComp {
			t.Errorf("expected ClashComponentInterference error, got %+v", rep.Violations)
		}
	})

	t.Run("tall-part keepout obstacle violation", func(t *testing.T) {
		t.Parallel()
		spec := makeAssembly()
		spec.Bodies = append(spec.Bodies, Body3D{
			ID:        "C_TALL",
			XMM:       -15,
			YMM:       10,
			WidthMM:   6,
			LengthMM:  6,
			Side:      "top",
			HeightZMM: 8.5,
		})
		spec.Obstacles = []Obstacle3D{
			{
				ID:           "KO_LOW_PROFILE",
				XMM:          -15,
				YMM:          10,
				WidthMM:      12,
				LengthMM:     12,
				Side:         "top",
				MaxHeightZMM: 5.0,
			},
		}
		rep, err := Check3DMechanicalClashes(spec, nil, 0.5)
		if err != nil {
			t.Fatalf("Check3DMechanicalClashes: %v", err)
		}
		if rep.Passed {
			t.Fatal("expected keepout height violation to fail")
		}
		foundKO := false
		for _, v := range rep.Violations {
			if v.Kind == ClashKeepoutHeight && v.ItemA == "C_TALL" && v.ItemB == "KO_LOW_PROFILE" {
				foundKO = true
			}
		}
		if !foundKO {
			t.Errorf("expected ClashKeepoutHeight for C_TALL, got %+v", rep.Violations)
		}
	})

	t.Run("circular restricted obstacle and explicit Z placement", func(t *testing.T) {
		t.Parallel()
		spec := AssemblySpec{
			Name: "BATTERY_PACK",
			Bodies: []Body3D{
				{ID: "CELL_1", XMM: 0, YMM: 0, ZMM: 0, WidthMM: 20, LengthMM: 20, HeightZMM: 60},
				{ID: "CELL_2", XMM: 0, YMM: 0, ZMM: 65, WidthMM: 20, LengthMM: 20, HeightZMM: 60},
			},
			Obstacles: []Obstacle3D{
				{ID: "BOLT_BOSS", XMM: 8, YMM: 0, RadiusMM: 4, RestrictBodies: true},
			},
		}
		rep, err := Check3DMechanicalClashes(spec, nil, 1.0)
		if err != nil {
			t.Fatalf("Check3DMechanicalClashes: %v", err)
		}
		if rep.Passed {
			t.Fatal("expected circular restricted obstacle violation")
		}
		foundZone := false
		for _, v := range rep.Violations {
			if v.Kind == ClashKeepoutZone && v.ItemB == "BOLT_BOSS" {
				foundZone = true
			}
			if v.Kind == ClashComponentInterference {
				t.Errorf("stacked cells with 5mm Z gap should not interfere: %+v", v)
			}
		}
		if !foundZone {
			t.Errorf("expected ClashKeepoutZone for BOLT_BOSS, got %+v", rep.Violations)
		}
	})

	t.Run("rejects non-finite or negative body dimensions", func(t *testing.T) {
		t.Parallel()
		nanSpec := AssemblySpec{
			Bodies: []Body3D{
				{ID: "U1", XMM: math.NaN(), YMM: 0, WidthMM: 10, LengthMM: 10, HeightZMM: 2},
				{ID: "U2", XMM: 0, YMM: 0, WidthMM: 10, LengthMM: 10, HeightZMM: 2},
			},
		}
		if _, err := Check3DMechanicalClashes(nanSpec, nil, 0.5); err == nil {
			t.Fatal("expected error for NaN body coordinate instead of silent pass")
		}
		negSpec := AssemblySpec{
			Bodies: []Body3D{
				{ID: "U_NEG", XMM: 0, YMM: 0, WidthMM: -10, LengthMM: 10, HeightZMM: 2},
			},
		}
		if _, err := Check3DMechanicalClashes(negSpec, nil, 0.5); err == nil {
			t.Fatal("expected error for negative body width")
		}
	})
}
