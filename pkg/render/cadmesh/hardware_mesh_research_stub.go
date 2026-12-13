//go:build !internal_research

package cadmesh

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func appendResearchHardwareMesh(mb *scene.MeshBuffer, catID, cat string, center math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) bool {
	return false
}
