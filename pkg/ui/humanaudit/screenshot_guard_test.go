package humanaudit

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestValidateViewportDimsAndSanitizeCamera(t *testing.T) {
	w, h, err := ValidateViewportDims(0, 0, 1280, 720)
	if err != nil || w != 1280 || h != 720 {
		t.Fatalf("ValidateViewportDims default = %dx%d err=%v", w, h, err)
	}
	if _, _, err := ValidateViewportDims(10, 720, 1280, 720); err == nil {
		t.Fatal("expected error for tiny width")
	}
	if _, _, err := ValidateViewportDims(9000, 720, 1280, 720); err == nil {
		t.Fatal("expected error for oversized width")
	}

	cam := SanitizeCameraSnapshot(CameraSnapshot{
		Distance: math.Inf(1),
		YawDeg:   math.NaN(),
		PitchDeg: 25,
		Target:   math3d.Vec3{X: math.NaN(), Y: 1.5, Z: math.Inf(-1)},
	})
	if cam.Distance != 0 || cam.YawDeg != 0 || cam.PitchDeg != 25 || cam.Target.X != 0 || cam.Target.Y != 1.5 || cam.Target.Z != 0 {
		t.Fatalf("unexpected sanitized camera: %+v", cam)
	}
}
