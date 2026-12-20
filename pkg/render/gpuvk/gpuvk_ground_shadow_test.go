package gpuvk

import (
	"os"
	"strings"
	"testing"
)

// TestMeshFragGroundShadowCulledBelowGround ensures the ground contact-shadow
// quad fades and discards when the camera orbits below the ground plane so no
// circular shadow disc slices across the aircraft belly or wings.
func TestMeshFragGroundShadowCulledBelowGround(t *testing.T) {
	src, err := os.ReadFile("shaders/mesh.frag")
	if err != nil {
		t.Fatalf("read shaders/mesh.frag: %v", err)
	}
	text := string(src)
	if !strings.Contains(text, "pc.eyePos.z - vWorldPos.z") {
		t.Fatal("expected mesh.frag ground contact-shadow branch to guard against camera below ground plane (pc.eyePos.z - vWorldPos.z)")
	}
	if !strings.Contains(text, "falloff * vColor.a * above") {
		t.Fatal("expected mesh.frag ground contact-shadow alpha to be modulated by above elevation fade")
	}
	if !strings.Contains(text, "exp(-4.5 * r2)") {
		t.Fatal("expected mesh.frag ground contact-shadow to use smooth Gaussian radial falloff reaching 0 before r=1")
	}
}
