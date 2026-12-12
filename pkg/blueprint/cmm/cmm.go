// Package cmm generates nominal Coordinate Measuring Machine (CMM) and
// laser-tracker QA inspection point clouds (X, Y, Z, Nx, Ny, Nz, +/- tol)
// exported to QIF 3.0 XML (ISO 23952), DMIS 5.3, and CSV.
package cmm

import (
	"bytes"
	"encoding/csv"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// InspectionPoint is a single nominal CMM / laser-tracker target point in mm.
type InspectionPoint struct {
	PointID    string      `json:"point_id"`
	FeatureID  string      `json:"feature_id"`
	DatumFrame string      `json:"datum_frame"`
	PosMM      math3d.Vec3 `json:"pos_mm"`
	Normal     math3d.Vec3 `json:"normal"` // Unit outward normal
	TolPlusMM  float64     `json:"tol_plus_mm"`
	TolMinusMM float64     `json:"tol_minus_mm"`
	Method     string      `json:"method"` // "CMM_TOUCH" | "LASER_TRACKER"
}

// InspectionSpec configures nominal CMM point generation for any assembly.
type InspectionSpec struct {
	AssemblyID          string            `json:"assembly_id"`
	RevisionID          string            `json:"revision_id"`
	DefaultProfileTolMM float64           `json:"default_profile_tol_mm"`
	DatumTargets        []InspectionPoint `json:"datum_targets,omitempty"`
	Features            []InspectionPoint `json:"features,omitempty"`
}

// InspectionPackage holds the complete QA inspection point cloud for an assembly.
type InspectionPackage struct {
	AssemblyID string            `json:"assembly_id"`
	RevisionID string            `json:"revision_id"`
	Points     []InspectionPoint `json:"points"`
}

// Generate normalizes datum targets and feature points into a numbered InspectionPackage.
func Generate(spec InspectionSpec) InspectionPackage {
	tol := spec.DefaultProfileTolMM
	if tol <= 0 {
		tol = 0.25
	}

	var pts []InspectionPoint
	seq := 1
	add := func(in InspectionPoint, defaultTol float64) {
		if in.PointID == "" {
			in.PointID = fmt.Sprintf("CMM-%04d", seq)
		}
		if in.DatumFrame == "" {
			in.DatumFrame = "A|B|C"
		}
		if in.Normal.Norm() < 1e-12 {
			in.Normal = math3d.Vec3{Z: 1}
		} else {
			in.Normal = in.Normal.Normalized()
		}
		if in.TolPlusMM == 0 && in.TolMinusMM == 0 {
			in.TolPlusMM = defaultTol
			in.TolMinusMM = -defaultTol
		}
		if in.Method == "" {
			in.Method = "CMM_TOUCH"
		}
		pts = append(pts, in)
		seq++
	}

	if len(spec.DatumTargets) == 0 {
		// Default 3-2-1 datum target triad
		add(InspectionPoint{FeatureID: "DATUM_A1", PosMM: math3d.Vec3{X: 1000, Y: 500, Z: 0}, Normal: math3d.Vec3{Z: 1}, Method: "LASER_TRACKER"}, 0.05)
		add(InspectionPoint{FeatureID: "DATUM_A2", PosMM: math3d.Vec3{X: 1000, Y: -500, Z: 0}, Normal: math3d.Vec3{Z: 1}, Method: "LASER_TRACKER"}, 0.05)
		add(InspectionPoint{FeatureID: "DATUM_A3", PosMM: math3d.Vec3{X: 4000, Y: 0, Z: 0}, Normal: math3d.Vec3{Z: 1}, Method: "LASER_TRACKER"}, 0.05)
	} else {
		for _, dt := range spec.DatumTargets {
			add(dt, 0.05)
		}
	}

	for _, f := range spec.Features {
		add(f, tol)
	}

	return InspectionPackage{
		AssemblyID: spec.AssemblyID,
		RevisionID: spec.RevisionID,
		Points:     pts,
	}
}

// ExportCSV writes the CMM point cloud as deterministic CSV.
func (p InspectionPackage) ExportCSV() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"PointID", "FeatureID", "DatumFrame", "X_mm", "Y_mm", "Z_mm", "Nx", "Ny", "Nz", "TolPlus_mm", "TolMinus_mm", "Method"})
	for _, pt := range p.Points {
		_ = w.Write([]string{
			pt.PointID, pt.FeatureID, pt.DatumFrame,
			fmt.Sprintf("%.4f", pt.PosMM.X), fmt.Sprintf("%.4f", pt.PosMM.Y), fmt.Sprintf("%.4f", pt.PosMM.Z),
			fmt.Sprintf("%.6f", pt.Normal.X), fmt.Sprintf("%.6f", pt.Normal.Y), fmt.Sprintf("%.6f", pt.Normal.Z),
			fmt.Sprintf("%.4f", pt.TolPlusMM), fmt.Sprintf("%.4f", pt.TolMinusMM), pt.Method,
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// ExportQIF writes an ISO 23952 QIF 3.0 XML inspection plan.
func (p InspectionPackage) ExportQIF() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<QIFDocument xmlns="http://qifstandards.org/xsd/qif3" versionQIF="3.0.0">` + "\n")
	fmt.Fprintf(&b, `  <Header><Application><Name>Gongjang-core pkg/blueprint/cmm</Name></Application><Description>%s (%s)</Description></Header>`+"\n", p.AssemblyID, p.RevisionID)
	fmt.Fprintf(&b, `  <Features><FeatureNominals n="%d">`+"\n", len(p.Points))
	for i, pt := range p.Points {
		fmt.Fprintf(&b, `    <PointFeatureNominal id="%d"><FeatureName>%s</FeatureName><Location>%.4f %.4f %.4f</Location><Normal>%.6f %.6f %.6f</Normal></PointFeatureNominal>`+"\n",
			i+1, pt.PointID, pt.PosMM.X, pt.PosMM.Y, pt.PosMM.Z, pt.Normal.X, pt.Normal.Y, pt.Normal.Z)
	}
	b.WriteString("  </FeatureNominals></Features>\n</QIFDocument>\n")
	return b.Bytes(), nil
}

// ExportDMIS writes a DMIS 5.3 CMM inspection program ready for PC-DMIS / Calypso.
func (p InspectionPackage) ExportDMIS() ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "DMISMN/'%s_QA_INSPECTION',05.3\nUNITS/MM,ANGDEC\nMODE/AUTO,PROG,MAN\n", p.AssemblyID)
	for _, pt := range p.Points {
		fmt.Fprintf(&b, "F(%s)=FEAT/POINT,CART,%.4f,%.4f,%.4f,%.6f,%.6f,%.6f\n",
			pt.PointID, pt.PosMM.X, pt.PosMM.Y, pt.PosMM.Z, pt.Normal.X, pt.Normal.Y, pt.Normal.Z)
		fmt.Fprintf(&b, "T(%s_TOL)=TOL/PROFS,%.4f,%.4f\n", pt.PointID, pt.TolMinusMM, pt.TolPlusMM)
	}
	b.WriteString("ENDFIL\n")
	return b.Bytes(), nil
}
