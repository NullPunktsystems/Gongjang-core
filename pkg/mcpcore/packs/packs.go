// Package packs provides reusable, batteries-included MCP tool packs wired
// directly to Gongjang-core's domain-agnostic engineering engines (materials,
// thermal, reliability, bench, optics/lidar, mdao/topology, vault/server,
// cycles/export3d, appmesh, and hwvcs).
package packs

import (
	"encoding/json"
	"errors"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwvcs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

// PackConfig supplies optional runtime dependencies and naming prefix for
// stateful MCP tool packs (server, appmesh, hwvcs, plugins). Stateless packs work with
// the zero value of PackConfig.
type PackConfig struct {
	Prefix        string
	ServerClient  *server.Client
	AppMeshNode   *appmesh.Node
	VCSRepo       *hwvcs.Repo[json.RawMessage]
	PluginManager *userplugin.Manager
}

// ToolName prefixes name with prefix if prefix is non-empty.
func ToolName(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + name
}

// RegisterAll registers every Gongjang-core MCP tool pack onto srv.
func RegisterAll(srv *mcpcore.Server, cfg PackConfig) error {
	if srv == nil {
		return errors.New("packs: nil mcpcore server")
	}
	registrars := []func(*mcpcore.Server, PackConfig) error{
		RegisterMaterials,
		RegisterThermal,
		RegisterReliability,
		RegisterBench,
		RegisterLiDAR,
		RegisterMDAOTopology,
		RegisterVaultServer,
		RegisterCyclesExport,
		RegisterAppMeshHWVCS,
		RegisterPlugins,
		RegisterMechatronics,
		RegisterDiagnostics,
	}
	for _, reg := range registrars {
		if err := reg(srv, cfg); err != nil {
			return err
		}
	}
	return nil
}
