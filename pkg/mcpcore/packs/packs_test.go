package packs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwvcs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

func callToolJSON(t *testing.T, srv *mcpcore.Server, name string, args any) (map[string]any, bool) {
	t.Helper()
	reqBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatalf("marshal request %s: %v", name, err)
	}
	resp := srv.HandleRaw(context.Background(), reqBytes)
	if resp == nil {
		t.Fatalf("nil response for %s", name)
	}
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error for %s: %v", name, resp.Error)
	}
	resBytes, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal result %s: %v", name, err)
	}
	var ctr mcpcore.CallToolResult
	if err := json.Unmarshal(resBytes, &ctr); err != nil {
		t.Fatalf("unmarshal CallToolResult %s: %v", name, err)
	}
	if len(ctr.Content) == 0 {
		t.Fatalf("empty content for %s", name)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(ctr.Content[0].Text), &payload); err != nil {
		t.Fatalf("unmarshal tool text JSON %s: %v (text=%s)", name, err, ctr.Content[0].Text)
	}
	return payload, ctr.IsError
}

func TestRegisterAllAndToolCount(t *testing.T) {
	t.Parallel()

	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-core", Version: "1.0.0"})
	if err := RegisterAll(srv, PackConfig{Prefix: "core_"}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	tools := srv.Registry().List()
	if len(tools) < 25 {
		t.Fatalf("expected >= 25 registered tools, got %d", len(tools))
	}
	for _, spec := range tools {
		if !strings.HasPrefix(spec.Name, "core_") {
			t.Errorf("tool %q missing core_ prefix", spec.Name)
		}
		var schemaObj map[string]any
		if err := json.Unmarshal(spec.InputSchema, &schemaObj); err != nil || schemaObj["type"] != "object" {
			t.Errorf("tool %q has invalid inputSchema: %s", spec.Name, string(spec.InputSchema))
		}
	}
}

func TestMaterialsAndLiDARPacks(t *testing.T) {
	t.Parallel()

	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-mat-lidar"})
	if err := RegisterMaterials(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterMaterials: %v", err)
	}
	if err := RegisterLiDAR(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterLiDAR: %v", err)
	}

	matList, isErr := callToolJSON(t, srv, "materials_list", map[string]any{"category": "structural_metal"})
	if isErr || matList["count"].(float64) < 1 {
		t.Fatalf("materials_list failed: isErr=%v payload=%v", isErr, matList)
	}

	matOne, isErr := callToolJSON(t, srv, "materials_lookup", map[string]any{"id": "cfrp_im7_8552"})
	if isErr || matOne["id"] != "cfrp_im7_8552" {
		t.Fatalf("materials_lookup failed: isErr=%v payload=%v", isErr, matOne)
	}

	_, isErr = callToolJSON(t, srv, "materials_lookup", map[string]any{"id": "does_not_exist"})
	if !isErr {
		t.Fatal("expected NOT_FOUND error for unknown material")
	}

	coatings, isErr := callToolJSON(t, srv, "lidar_coatings_list", map[string]any{})
	if isErr || coatings["count"].(float64) < 9 {
		t.Fatalf("lidar_coatings_list failed: isErr=%v payload=%v", isErr, coatings)
	}

	plateMesh := map[string]any{
		"name":               "Plate",
		"default_coating_id": "lo_dark_matte",
		"facets": []map[string]any{
			{"id": "F0", "v0": map[string]any{"X": 0, "Y": -1, "Z": -1}, "v1": map[string]any{"X": 0, "Y": 1, "Z": -1}, "v2": map[string]any{"X": 0, "Y": 1, "Z": 1}},
			{"id": "F1", "v0": map[string]any{"X": 0, "Y": -1, "Z": -1}, "v1": map[string]any{"X": 0, "Y": 1, "Z": 1}, "v2": map[string]any{"X": 0, "Y": -1, "Z": 1}},
		},
	}

	lcsRes, isErr := callToolJSON(t, srv, "lidar_lcs", map[string]any{
		"mesh":          plateMesh,
		"azimuth_deg":   0,
		"elevation_deg": 0,
		"wavelength_nm": 1550,
	})
	if isErr || lcsRes["total_lcs_m2"].(float64) <= 0 {
		t.Fatalf("lidar_lcs failed: isErr=%v payload=%v", isErr, lcsRes)
	}

	lbRes, isErr := callToolJSON(t, srv, "lidar_link_budget", map[string]any{
		"sensor_preset": "1550",
		"weather":       "clear",
		"lcs_m2":        1.0,
		"range_m":       500.0,
	})
	if isErr || lbRes["max_range_pd90_m"].(float64) <= 0 {
		t.Fatalf("lidar_link_budget failed: isErr=%v payload=%v", isErr, lbRes)
	}

	envRes, isErr := callToolJSON(t, srv, "lidar_stealth_envelope", map[string]any{
		"mesh":             plateMesh,
		"sensor_preset":    "1550",
		"weather":          "clear",
		"azimuth_step_deg": 90,
	})
	if isErr || envRes["peak_lcs_m2"].(float64) <= 0 {
		t.Fatalf("lidar_stealth_envelope failed: isErr=%v payload=%v", isErr, envRes)
	}
}

func TestThermalReliabilityBenchPacks(t *testing.T) {
	t.Parallel()

	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-trb"})
	if err := RegisterThermal(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterThermal: %v", err)
	}
	if err := RegisterReliability(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterReliability: %v", err)
	}
	if err := RegisterBench(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterBench: %v", err)
	}

	thRes, isErr := callToolJSON(t, srv, "thermal_solve", map[string]any{
		"spec": map[string]any{
			"id":           "P1",
			"length_mm":    80,
			"width_mm":     60,
			"thickness_mm": 1.6,
			"layers":       2,
			"outer_copper_oz": 1.0,
			"heat_sources": []map[string]any{
				{"id": "U1", "x_mm": 0, "y_mm": 0, "width_mm": 10, "height_mm": 10, "power_w": 2.5},
			},
		},
		"options": map[string]any{"grid_step_mm": 5.0},
	})
	if isErr || thRes["converged"] != true {
		t.Fatalf("thermal_solve failed: isErr=%v payload=%v", isErr, thRes)
	}

	weibRes, isErr := callToolJSON(t, srv, "reliability_weibull", map[string]any{
		"hours":     1000,
		"beta":      1.5,
		"eta_hours": 10000,
	})
	if isErr || weibRes["survival_prob"].(float64) <= 0.5 {
		t.Fatalf("reliability_weibull failed: isErr=%v payload=%v", isErr, weibRes)
	}

	costRes, isErr := callToolJSON(t, srv, "reliability_cost", map[string]any{
		"spec": map[string]any{
			"id":        "B1",
			"length_mm": 80,
			"width_mm":  60,
			"layers":    4,
			"parts": []map[string]any{
				{"id": "U1", "part_number": "STM32H7", "footprint": "LQFP-100"},
			},
		},
		"quantity": 10,
	})
	if isErr || costRes["total_unit_usd"].(float64) <= 0 {
		t.Fatalf("reliability_cost failed: isErr=%v payload=%v", isErr, costRes)
	}

	ibomRes, isErr := callToolJSON(t, srv, "bench_ibom_html", map[string]any{
		"board": map[string]any{
			"id":        "B1",
			"name":      "Test Board",
			"length_mm": 80,
			"width_mm":  60,
			"parts": []map[string]any{
				{"refdes": "R1", "mpn": "RC0603", "footprint": "0603", "x_mm": 5, "y_mm": 5},
			},
		},
	})
	if isErr || ibomRes["bytes"].(float64) < 500 {
		t.Fatalf("bench_ibom_html failed: isErr=%v payload=%v", isErr, ibomRes)
	}
}

func TestMDAOTopologyCyclesExportVaultHWVCSPacks(t *testing.T) {
	t.Parallel()

	repo, err := hwvcs.Init(json.RawMessage(`{"rev":1}`), "tester", "init", hwvcs.Options[json.RawMessage]{})
	if err != nil {
		t.Fatalf("hwvcs.Init: %v", err)
	}

	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-ext"})
	cfg := PackConfig{VCSRepo: repo}
	for _, fn := range []func(*mcpcore.Server, PackConfig) error{
		RegisterMDAOTopology,
		RegisterVaultServer,
		RegisterCyclesExport,
		RegisterAppMeshHWVCS,
	} {
		if err := fn(srv, cfg); err != nil {
			t.Fatalf("register pack: %v", err)
		}
	}

	doeRes, isErr := callToolJSON(t, srv, "mdao_doe_sample", map[string]any{
		"method":  "sobol",
		"samples": 8,
		"dim":     3,
	})
	if isErr || doeRes["samples"].(float64) != 8 {
		t.Fatalf("mdao_doe_sample failed: isErr=%v payload=%v", isErr, doeRes)
	}

	rbfRes, isErr := callToolJSON(t, srv, "mdao_rbf_fit_predict", map[string]any{
		"train_x": [][]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}},
		"train_y": []float64{0, 1, 1, 2},
		"query_x": [][]float64{{0.5, 0.5}},
		"kernel":  "cubic",
	})
	if isErr || len(rbfRes["predictions"].([]any)) != 1 {
		t.Fatalf("mdao_rbf_fit_predict failed: isErr=%v payload=%v", isErr, rbfRes)
	}

	simpRes, isErr := callToolJSON(t, srv, "topology_simp_optimize", map[string]any{
		"config": map[string]any{
			"nx":          12,
			"ny":          6,
			"volume_frac": 0.5,
			"max_iter":    5,
			"load_case":   "cantilever",
		},
	})
	if isErr || simpRes["iterations"].(float64) < 1 {
		t.Fatalf("topology_simp_optimize failed: isErr=%v payload=%v", isErr, simpRes)
	}

	presetsRes, isErr := callToolJSON(t, srv, "cycles_presets_list", map[string]any{})
	if isErr || presetsRes["count"].(float64) < 1 {
		t.Fatalf("cycles_presets_list failed: isErr=%v payload=%v", isErr, presetsRes)
	}

	objRes, isErr := callToolJSON(t, srv, "export3d_mesh_obj", map[string]any{
		"name":      "tri",
		"positions": []float64{0, 0, 0, 1, 0, 0, 0, 1, 0},
		"indices":   []int{0, 1, 2},
	})
	if isErr || objRes["triangles"].(float64) != 1 {
		t.Fatalf("export3d_mesh_obj failed: isErr=%v payload=%v", isErr, objRes)
	}

	stlRes, isErr := callToolJSON(t, srv, "export3d_mesh_stl", map[string]any{
		"name":      "tri",
		"positions": []float64{0, 0, 0, 1, 0, 0, 0, 1, 0},
		"indices":   []int{0, 1, 2},
	})
	if isErr || !strings.Contains(stlRes["stl"].(string), "solid tri") {
		t.Fatalf("export3d_mesh_stl failed: isErr=%v payload=%v", isErr, stlRes)
	}

	inspRes, isErr := callToolJSON(t, srv, "vault_inspect", map[string]any{
		"data_base64": base64.StdEncoding.EncodeToString([]byte("plain-data")),
	})
	if isErr || inspRes["encrypted"] != false {
		t.Fatalf("vault_inspect failed: isErr=%v payload=%v", isErr, inspRes)
	}

	// Unattached server/appmesh must return structured BACKEND_UNAVAILABLE domain error.
	_, isErr = callToolJSON(t, srv, "server_health", map[string]any{})
	if !isErr {
		t.Fatal("expected error for unattached server_health")
	}
	_, isErr = callToolJSON(t, srv, "appmesh_status", map[string]any{})
	if !isErr {
		t.Fatal("expected error for unattached appmesh_status")
	}

	// HWVCS commit, branch, log round-trip.
	commitRes, isErr := callToolJSON(t, srv, "hwvcs_commit", map[string]any{
		"snapshot": map[string]any{"rev": 2},
		"author":   "tester",
		"message":  "rev 2",
	})
	if isErr || commitRes["id"] == "" {
		t.Fatalf("hwvcs_commit failed: isErr=%v payload=%v", isErr, commitRes)
	}
	logRes, isErr := callToolJSON(t, srv, "hwvcs_log", map[string]any{"limit": 10})
	if isErr || logRes["count"].(float64) != 2 {
		t.Fatalf("hwvcs_log failed: isErr=%v payload=%v", isErr, logRes)
	}
}

func TestPluginsPack(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mgr := userplugin.NewManager(userplugin.ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})
	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-plugins"})
	if err := RegisterPlugins(srv, PackConfig{PluginManager: mgr}); err != nil {
		t.Fatalf("RegisterPlugins: %v", err)
	}

	scaf, isErr := callToolJSON(t, srv, "plugins_scaffold", map[string]any{
		"dir":     root,
		"id":      "mcp-demo",
		"name":    "MCP Demo",
		"runtime": "script",
	})
	if isErr || scaf["ok"] != true {
		t.Fatalf("plugins_scaffold failed: isErr=%v payload=%v", isErr, scaf)
	}

	listRes, isErr := callToolJSON(t, srv, "plugins_list", map[string]any{})
	if isErr || listRes["count"].(float64) != 1 {
		t.Fatalf("plugins_list failed: isErr=%v payload=%v", isErr, listRes)
	}

	inspRes, isErr := callToolJSON(t, srv, "plugins_inspect", map[string]any{"id": "mcp-demo"})
	if isErr || inspRes["plugin"] == nil {
		t.Fatalf("plugins_inspect failed: isErr=%v payload=%v", isErr, inspRes)
	}

	runRes, isErr := callToolJSON(t, srv, "plugins_run_command", map[string]any{
		"plugin_id":  "mcp-demo",
		"command_id": "run_check",
	})
	if isErr || runRes["ok"] != true {
		t.Fatalf("plugins_run_command failed: isErr=%v payload=%v", isErr, runRes)
	}

	if _, isErr := callToolJSON(t, srv, "plugins_disable", map[string]any{"id": "mcp-demo"}); isErr {
		t.Fatal("plugins_disable failed")
	}
	if _, isErr := callToolJSON(t, srv, "plugins_enable", map[string]any{"id": "mcp-demo"}); isErr {
		t.Fatal("plugins_enable failed")
	}
	if _, isErr := callToolJSON(t, srv, "plugins_reload", map[string]any{}); isErr {
		t.Fatal("plugins_reload failed")
	}

	// Preset scaffold + set_param + dispatch_hook.
	if _, isErr := callToolJSON(t, srv, "plugins_scaffold", map[string]any{
		"dir":    root,
		"id":     "aero-mcp",
		"preset": "aero-check",
	}); isErr {
		t.Fatal("plugins_scaffold preset failed")
	}
	if _, isErr := callToolJSON(t, srv, "plugins_set_param", map[string]any{
		"id":    "aero-mcp",
		"key":   "min_static_margin",
		"value": 10.0,
	}); isErr {
		t.Fatal("plugins_set_param failed")
	}
	disp, isErr := callToolJSON(t, srv, "plugins_dispatch_hook", map[string]any{
		"event":        "on_solve",
		"payload_json": map[string]any{"static_margin_pct": 6.0},
	})
	if isErr || disp["count"].(float64) != 1 {
		t.Fatalf("plugins_dispatch_hook failed: isErr=%v payload=%v", isErr, disp)
	}
}
