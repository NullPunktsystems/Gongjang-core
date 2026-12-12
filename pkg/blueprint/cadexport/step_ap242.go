// Package cadexport implements pure-Go manufacturing CAD exporters:
// STEP AP242 Ed.3 (ISO 10303-21 / 10303-242) with ASME Y14.41 semantic PMI,
// IGES 5.3 NURBS, binary STL, Wavefront OBJ, 3MF, and 2D CNC DXF.
package cadexport

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Triangle is a single oriented 3D facet in millimeters.
type Triangle struct {
	N, A, B, C math3d.Vec3
}

// AssemblyPart represents one manufacturable part in a CAD Assembly.
type AssemblyPart struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Description  string            `json:"description,omitempty"`
	MaterialSpec string            `json:"material_spec,omitempty"`
	ControlNet   [2][4]math3d.Vec3 `json:"control_net"` // 2x4 NURBS surface control points [mm]
	HasNURBS     bool              `json:"has_nurbs"`
	Triangles    []Triangle        `json:"triangles,omitempty"`
	Contours2D   [][]math3d.Vec2   `json:"contours_2d,omitempty"`
}

// Assembly is a domain-agnostic CAD assembly ready for multi-format export.
type Assembly struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Revision     string         `json:"revision"`
	MaterialSpec string         `json:"material_spec"`
	ProfileTolMM float64        `json:"profile_tol_mm"`
	Parts        []AssemblyPart `json:"parts"`
}

// STEPPMIOptions controls semantic PMI and structural assembly inclusion in STEP AP242.
type STEPPMIOptions struct {
	IncludePMI               bool
	IncludeInternalStructure bool
	ProvenanceHash           string
}

func stepString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c < 0x20 || c == 0x7f {
			continue
		}
		if c == '\'' {
			b.WriteString("''")
			continue
		}
		if c == '\\' {
			b.WriteString(`\\`)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// ExportSTEPAP242 writes a deterministic, pure-Go ISO 10303-21 / STEP AP242 Ed.3
// file containing exact NURBS B-Rep surfaces (B_SPLINE_SURFACE_WITH_KNOTS),
// assembly product structure (NAUO), and embedded ASME Y14.41 semantic PMI.
func ExportSTEPAP242(a Assembly, opts STEPPMIOptions) ([]byte, error) {
	if a.ID == "" {
		a.ID = "ASSEMBLY"
	}
	if a.Name == "" {
		a.Name = a.ID
	}
	if a.Revision == "" {
		a.Revision = "A"
	}

	var b bytes.Buffer
	nextID := 10
	alloc := func() int {
		id := nextID
		nextID += 10
		return id
	}

	b.WriteString("ISO-10303-21;\nHEADER;\n")
	fmt.Fprintf(&b, "FILE_DESCRIPTION(('Gongjang-core Production CAD + Semantic PMI','REV=%s','PROV=%s'),'2;1');\n",
		stepString(a.Revision), stepString(opts.ProvenanceHash))
	fmt.Fprintf(&b, "FILE_NAME('%s.stp','2026-01-01T00:00:00',('Gongjang-core'),('Nullpunkt Systems'),'pkg/blueprint/cadexport','Gongjang-core','PRODUCTION');\n",
		stepString(a.ID))
	b.WriteString("FILE_SCHEMA(('AP242_MANAGED_MODEL_BASED_3D_ENGINEERING_MIM_LF { 1 0 10303 442 1 1 4 }'));\n")
	b.WriteString("ENDSEC;\nDATA;\n")

	appCtx := alloc()
	fmt.Fprintf(&b, "#%d=APPLICATION_CONTEXT('managed model based 3d engineering');\n", appCtx)
	appProto := alloc()
	fmt.Fprintf(&b, "#%d=APPLICATION_PROTOCOL_DEFINITION('international standard','ap242_managed_model_based_3d_engineering',2020,#%d);\n", appProto, appCtx)

	lenUnit := alloc()
	fmt.Fprintf(&b, "#%d=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n", lenUnit)
	angUnit := alloc()
	fmt.Fprintf(&b, "#%d=(NAMED_UNIT(*)PLANE_ANGLE_UNIT()SI_UNIT($,.RADIAN.));\n", angUnit)
	solidUnit := alloc()
	fmt.Fprintf(&b, "#%d=(NAMED_UNIT(*)SI_UNIT($,.STERADIAN.)SOLID_ANGLE_UNIT());\n", solidUnit)
	unc := alloc()
	fmt.Fprintf(&b, "#%d=UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.E-5),#%d,'distance_accuracy_value','CAD B-Rep tolerance');\n", unc, lenUnit)
	geomCtx := alloc()
	fmt.Fprintf(&b, "#%d=(GEOMETRIC_REPRESENTATION_CONTEXT(3)GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#%d))GLOBAL_UNIT_ASSIGNED_CONTEXT((#%d,#%d,#%d))REPRESENTATION_CONTEXT('CAD_FRAME','+X aft +Y right +Z up'));\n",
		geomCtx, unc, lenUnit, angUnit, solidUnit)

	prodCtx := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT_CONTEXT('',#%d,'mechanical');\n", prodCtx, appCtx)
	rootProd := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT('%s','%s','Top Assembly',(#%d));\n", rootProd, stepString(a.ID), stepString(a.Name), prodCtx)
	rootForm := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION_FORMATION('A','Rev %s',#%d);\n", rootForm, stepString(a.Revision), rootProd)
	defCtx := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION_CONTEXT('part definition',#%d,'design');\n", defCtx, appCtx)
	rootDef := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION('design','',#%d,#%d);\n", rootDef, rootForm, defCtx)
	rootShape := alloc()
	fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION_SHAPE('','',#%d);\n", rootShape, rootDef)

	origPt := alloc()
	fmt.Fprintf(&b, "#%d=CARTESIAN_POINT('Origin',(0.,0.,0.));\n", origPt)
	dirZ := alloc()
	fmt.Fprintf(&b, "#%d=DIRECTION('Z_WL',(0.,0.,1.));\n", dirZ)
	dirX := alloc()
	fmt.Fprintf(&b, "#%d=DIRECTION('X_FS',(1.,0.,0.));\n", dirX)
	worldAxis := alloc()
	fmt.Fprintf(&b, "#%d=AXIS2_PLACEMENT_3D('CAD_ORIGIN',#%d,#%d,#%d);\n", worldAxis, origPt, dirZ, dirX)

	var shapeFaces []int
	for _, part := range a.Parts {
		if !part.HasNURBS {
			continue
		}
		subProd := alloc()
		fmt.Fprintf(&b, "#%d=PRODUCT('%s','%s','Part B-Rep',(#%d));\n", subProd, stepString(part.ID), stepString(part.Name), prodCtx)
		subForm := alloc()
		fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION_FORMATION('A','',#%d);\n", subForm, subProd)
		subDef := alloc()
		fmt.Fprintf(&b, "#%d=PRODUCT_DEFINITION('design','',#%d,#%d);\n", subDef, subForm, defCtx)
		nauo := alloc()
		fmt.Fprintf(&b, "#%d=NEXT_ASSEMBLY_USAGE_OCCURRENCE('%s_INST','%s','',#%d,#%d,$);\n", nauo, stepString(part.ID), stepString(part.Name), rootDef, subDef)

		var ctrlIDs [2][4]int
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				pt := part.ControlNet[i][j]
				pid := alloc()
				fmt.Fprintf(&b, "#%d=CARTESIAN_POINT('',(%.6f,%.6f,%.6f));\n", pid, pt.X, pt.Y, pt.Z)
				ctrlIDs[i][j] = pid
			}
		}

		surfID := alloc()
		fmt.Fprintf(&b, "#%d=B_SPLINE_SURFACE_WITH_KNOTS('%s_SURF',1,3,((#%d,#%d,#%d,#%d),(#%d,#%d,#%d,#%d)),.UNSPECIFIED.,.F.,.F.,.F.,(2,2),(4,4),(0.,1.),(0.,1.),.UNSPECIFIED.);\n",
			surfID, stepString(part.ID),
			ctrlIDs[0][0], ctrlIDs[0][1], ctrlIDs[0][2], ctrlIDs[0][3],
			ctrlIDs[1][0], ctrlIDs[1][1], ctrlIDs[1][2], ctrlIDs[1][3])

		v0, v1, v2, v3 := alloc(), alloc(), alloc(), alloc()
		fmt.Fprintf(&b, "#%d=VERTEX_POINT('',#%d);\n", v0, ctrlIDs[0][0])
		fmt.Fprintf(&b, "#%d=VERTEX_POINT('',#%d);\n", v1, ctrlIDs[0][3])
		fmt.Fprintf(&b, "#%d=VERTEX_POINT('',#%d);\n", v2, ctrlIDs[1][3])
		fmt.Fprintf(&b, "#%d=VERTEX_POINT('',#%d);\n", v3, ctrlIDs[1][0])

		e0, e1, e2, e3 := alloc(), alloc(), alloc(), alloc()
		fmt.Fprintf(&b, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e0, v0, v1, surfID)
		fmt.Fprintf(&b, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e1, v1, v2, surfID)
		fmt.Fprintf(&b, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e2, v2, v3, surfID)
		fmt.Fprintf(&b, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e3, v3, v0, surfID)

		oe0, oe1, oe2, oe3 := alloc(), alloc(), alloc(), alloc()
		fmt.Fprintf(&b, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe0, e0)
		fmt.Fprintf(&b, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe1, e1)
		fmt.Fprintf(&b, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe2, e2)
		fmt.Fprintf(&b, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe3, e3)

		loopID := alloc()
		fmt.Fprintf(&b, "#%d=EDGE_LOOP('',(#%d,#%d,#%d,#%d));\n", loopID, oe0, oe1, oe2, oe3)
		boundID := alloc()
		fmt.Fprintf(&b, "#%d=FACE_OUTER_BOUND('',#%d,.T.);\n", boundID, loopID)
		faceID := alloc()
		fmt.Fprintf(&b, "#%d=ADVANCED_FACE('%s_FACE',(#%d),#%d,.T.);\n", faceID, stepString(part.ID), boundID, surfID)
		shapeFaces = append(shapeFaces, faceID)
	}

	if len(shapeFaces) > 0 {
		shellID := alloc()
		fmt.Fprintf(&b, "#%d=CLOSED_SHELL('OML_SHELL',(", shellID)
		for i, fid := range shapeFaces {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "#%d", fid)
		}
		b.WriteString("));\n")
		solidID := alloc()
		fmt.Fprintf(&b, "#%d=MANIFOLD_SOLID_BREP('%s_BREP',#%d);\n", solidID, stepString(a.ID), shellID)
		brepRep := alloc()
		fmt.Fprintf(&b, "#%d=ADVANCED_BREP_SHAPE_REPRESENTATION('%s_STEP',(#%d,#%d),#%d);\n", brepRep, stepString(a.ID), worldAxis, solidID, geomCtx)
		sdr := alloc()
		fmt.Fprintf(&b, "#%d=SHAPE_DEFINITION_REPRESENTATION(#%d,#%d);\n", sdr, rootShape, brepRep)
	}

	if opts.IncludePMI {
		dA, dB, dC := alloc(), alloc(), alloc()
		fmt.Fprintf(&b, "#%d=DATUM('A','DATUM_A',#%d,.F.,'A');\n", dA, rootShape)
		fmt.Fprintf(&b, "#%d=DATUM('B','DATUM_B',#%d,.F.,'B');\n", dB, rootShape)
		fmt.Fprintf(&b, "#%d=DATUM('C','DATUM_C',#%d,.F.,'C');\n", dC, rootShape)

		dSys := alloc()
		fmt.Fprintf(&b, "#%d=DATUM_SYSTEM('DRF_ABC','Primary Datum Frame',#%d,.F.,(#%d,#%d,#%d));\n", dSys, rootShape, dA, dB, dC)

		tolVal := a.ProfileTolMM
		if tolVal <= 0 {
			tolVal = 0.25
		}
		profMag := alloc()
		fmt.Fprintf(&b, "#%d=LENGTH_MEASURE_WITH_UNIT(LENGTH_MEASURE(%.4f),#%d);\n", profMag, tolVal, lenUnit)
		profTol := alloc()
		fmt.Fprintf(&b, "#%d=SURFACE_PROFILE_TOLERANCE('OML_PROFILE','ASME Y14.5-2018 Profile',#%d,#%d);\n", profTol, profMag, rootShape)

		posMag := alloc()
		fmt.Fprintf(&b, "#%d=LENGTH_MEASURE_WITH_UNIT(LENGTH_MEASURE(0.0800),#%d);\n", posMag, lenUnit)
		posTol := alloc()
		fmt.Fprintf(&b, "#%d=POSITION_TOLERANCE('BORE_POS','ASME Y14.5-2018 MMC Bore Position',#%d,#%d);\n", posTol, posMag, rootShape)

		matSpec := a.MaterialSpec
		if matSpec == "" {
			matSpec = "AL 7075-T651 AMS 4078"
		}
		matDes := alloc()
		fmt.Fprintf(&b, "#%d=MATERIAL_DESIGNATION('%s',(#%d));\n", matDes, stepString(matSpec), rootShape)
	}

	b.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")
	return b.Bytes(), nil
}
