package scene

import (
	"image/color"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestBuildGizmosAndOriginTriad(t *testing.T) {
	origin := math3d.Vec3{X: 2, Y: -1, Z: 0.5}

	tr := BuildGizmo(GizmoState{Visible: true, Origin: origin, Scale: 2.0, ActiveAxis: 0, Mode: GizmoTranslate})
	if len(tr.Meshes) != 3 || len(tr.Lines) != 3 {
		t.Fatalf("Translate gizmo expected 3 meshes & 3 lines, got %d / %d", len(tr.Meshes), len(tr.Lines))
	}
	if tr.Meshes[0].Color != AxisColorActive || !tr.Meshes[0].Deflected {
		t.Fatalf("expected active X axis highlighted in Signal Orange")
	}
	for i, m := range tr.Meshes {
		if m.Mesh.TriangleCount() == 0 || m.Mesh.BBox.IsEmpty() {
			t.Fatalf("translate axis %d produced empty mesh", i)
		}
	}

	sc := BuildGizmo(GizmoState{Visible: true, Origin: origin, Scale: 1.5, ActiveAxis: 2, Mode: GizmoScale})
	if len(sc.Meshes) != 6 || len(sc.Lines) != 6 {
		t.Fatalf("Scale gizmo expected 6 handles, got %d meshes / %d lines", len(sc.Meshes), len(sc.Lines))
	}
	if sc.Meshes[4].Color != AxisColorActive || sc.Meshes[5].Color != AxisColorActive {
		t.Fatalf("expected +Z and -Z scale handles active")
	}

	rot := BuildGizmo(GizmoState{Visible: true, Origin: origin, Scale: 1.2, ActiveAxis: 1, Mode: GizmoRotate})
	if len(rot.Meshes) != 3 || len(rot.Lines) != 3*48 {
		t.Fatalf("Rotate gizmo expected 3 rings & 144 lines, got %d / %d", len(rot.Meshes), len(rot.Lines))
	}

	triad := BuildOriginTriad(math3d.Vec3{}, 1.0)
	if len(triad.Meshes) != 3 {
		t.Fatalf("OriginTriad expected 3 axes, got %d", len(triad.Meshes))
	}
}

func TestBuildGridBBoxAndSectionPlaneWireframes(t *testing.T) {
	grid := BuildCalibratedGrid(DefaultGridConfig())
	// HalfExtent=20, MinorStep=1 -> 41 X-lines + 41 Y-lines = 82 segments.
	if len(grid) != 82 {
		t.Fatalf("DefaultGridConfig produced %d segments, want 82", len(grid))
	}

	bb := math3d.BBox3{Min: math3d.Vec3{X: -1, Y: -2, Z: -3}, Max: math3d.Vec3{X: 1, Y: 2, Z: 3}}
	boxLines := BuildBBoxWireframe(bb, color.RGBA{R: 232, G: 111, B: 58, A: 255})
	if len(boxLines) != 12 {
		t.Fatalf("BBox wireframe expected 12 edges, got %d", len(boxLines))
	}

	secLines := BuildSectionPlaneWireframe(math3d.Vec3{X: 3}, math3d.Vec3{X: 1}, 2.0, 4, color.RGBA{R: 180, G: 190, B: 200, A: 255})
	if len(secLines) != 10 {
		t.Fatalf("SectionPlane wireframe (4 div) expected 10 segments, got %d", len(secLines))
	}
}
