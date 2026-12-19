package packs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwvcs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

type negCase struct {
	label string
	raw   json.RawMessage
}

var negativeInputCases = []negCase{
	{label: "nil", raw: nil},
	{label: "empty_object", raw: json.RawMessage(`{}`)},
	{label: "bad_field", raw: json.RawMessage(`{"bad":true}`)},
	{label: "malformed_json", raw: json.RawMessage(`{not-json`)},
	{label: "null", raw: json.RawMessage(`null`)},
	{label: "array", raw: json.RawMessage(`[]`)},
	{label: "scalar_int", raw: json.RawMessage(`123`)},
	{label: "scalar_str", raw: json.RawMessage(`"invalid"`)},
}

// ignoresArgsTools are zero-argument or arg-ignoring handlers that intentionally
// do not parse raw JSON arguments.
var ignoresArgsTools = map[string]bool{
	"appmesh_status":      true,
	"cycles_presets_list": true,
	"hwvcs_status":        true,
	"lidar_coatings_list": true,
	"plugins_list":        true,
	"plugins_reload":      true,
	"server_health":       true,
}

// optionalArgsTools succeed with defaults on nil / {} / {"bad":true} when
// their runtime backends are attached.
var optionalArgsTools = map[string]bool{
	"cycles_validate_options":      true,
	"hwvcs_branch":                 true,
	"hwvcs_log":                    true,
	"materials_list":               true,
	"mechatronics_bolt_circle":     true,
	"mechatronics_fastener_lookup": true,
	"runtime_diagnostics":          true,
	"topology_simp_optimize":       true,
}

// backendRequiredTools must return BACKEND_UNAVAILABLE when registered with a
// zero-value PackConfig{}.
var backendRequiredTools = map[string]bool{
	"appmesh_publish_state": true,
	"appmesh_status":        true,
	"hwvcs_branch":          true,
	"hwvcs_commit":          true,
	"hwvcs_log":             true,
	"hwvcs_status":          true,
	"plugins_disable":       true,
	"plugins_dispatch_hook": true,
	"plugins_enable":        true,
	"plugins_inspect":       true,
	"plugins_list":          true,
	"plugins_reload":        true,
	"plugins_run_command":   true,
	"plugins_scaffold":      true,
	"plugins_set_param":     true,
	"server_health":         true,
}

func newFullPackServer(tb testing.TB, withBackends bool) *mcpcore.Server {
	tb.Helper()
	var cfg PackConfig
	if withBackends {
		root := tb.TempDir()
		mgr := userplugin.NewManager(userplugin.ManagerConfig{
			AppID:     "aperture",
			Roots:     []string{root},
			StateFile: "-",
		})
		repo, err := hwvcs.Init(json.RawMessage(`{"rev":1}`), "fuzz-tester", "init", hwvcs.Options[json.RawMessage]{})
		if err != nil {
			tb.Fatalf("hwvcs.Init: %v", err)
		}
		cfg = PackConfig{
			PluginManager: mgr,
			VCSRepo:       repo,
		}
	}
	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "fuzz-core", Version: "1.0.0"})
	if err := RegisterAll(srv, cfg); err != nil {
		tb.Fatalf("RegisterAll: %v", err)
	}
	return srv
}

func invokeDirectSafely(ctx context.Context, srv *mcpcore.Server, name string, raw json.RawMessage) (res any, err error, panicVal any, stack string) {
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
			stack = string(debug.Stack())
		}
	}()
	res, err = srv.Registry().Call(ctx, name, raw)
	return res, err, nil, ""
}

func handleRawSafely(ctx context.Context, srv *mcpcore.Server, frame []byte) (resp *mcpcore.Response, panicVal any, stack string) {
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
			stack = string(debug.Stack())
		}
	}()
	resp = srv.HandleRaw(ctx, frame)
	return resp, nil, ""
}

func checkDomainError(err error) error {
	if err == nil {
		return errors.New("expected *mcpcore.DomainError, got nil")
	}
	var de *mcpcore.DomainError
	if !errors.As(err, &de) {
		return fmt.Errorf("expected *mcpcore.DomainError, got %T: %v", err, err)
	}
	if de.Code == "" || de.Message == "" {
		return fmt.Errorf("DomainError missing code or message: %+v", de)
	}
	return nil
}

func TestAllPacksRegisteredCoverage(t *testing.T) {
	t.Parallel()
	srv := newFullPackServer(t, true)
	tools := srv.Registry().List()
	if len(tools) < 43 {
		t.Fatalf("expected >= 43 registered tools across all packs, got %d", len(tools))
	}
	present := make(map[string]bool, len(tools))
	for _, spec := range tools {
		present[spec.Name] = true
	}
	mustHave := []string{
		"lidar_coatings_list",
		"lidar_lcs",
		"lidar_link_budget",
		"lidar_stealth_envelope",
		"plugins_list",
		"plugins_inspect",
		"plugins_enable",
		"plugins_disable",
		"plugins_reload",
		"plugins_run_command",
		"plugins_scaffold",
		"plugins_dispatch_hook",
		"plugins_set_param",
		"mechatronics_fastener_lookup",
		"mechatronics_bolt_circle",
		"runtime_diagnostics",
	}
	for _, name := range mustHave {
		if !present[name] {
			t.Errorf("expected tool %q to be registered by RegisterAll", name)
		}
	}
}

func TestAllPacksNegativeInputsDirect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("with_backends", func(t *testing.T) {
		t.Parallel()
		srv := newFullPackServer(t, true)
		tools := srv.Registry().List()
		for _, spec := range tools {
			for _, tc := range negativeInputCases {
				_, err, pval, stack := invokeDirectSafely(ctx, srv, spec.Name, tc.raw)
				if pval != nil {
					t.Fatalf("PANIC in tool %q with %s: %v\n%s", spec.Name, tc.label, pval, stack)
				}
				if err != nil {
					if cerr := checkDomainError(err); cerr != nil {
						t.Errorf("tool %q with %s: %v", spec.Name, tc.label, cerr)
					}
					continue
				}
				if tc.label == "malformed_json" && !ignoresArgsTools[spec.Name] {
					t.Errorf("tool %q accepted malformed JSON %q without error", spec.Name, string(tc.raw))
				}
				if (tc.label == "nil" || tc.label == "empty_object" || tc.label == "bad_field") &&
					!ignoresArgsTools[spec.Name] && !optionalArgsTools[spec.Name] {
					t.Errorf("tool %q accepted invalid input %s (%q) without error", spec.Name, tc.label, string(tc.raw))
				}
			}
		}
	})

	t.Run("unattached_backends", func(t *testing.T) {
		t.Parallel()
		srv := newFullPackServer(t, false)
		for name := range backendRequiredTools {
			_, err, pval, stack := invokeDirectSafely(ctx, srv, name, json.RawMessage(`{}`))
			if pval != nil {
				t.Fatalf("PANIC in unattached tool %q: %v\n%s", name, pval, stack)
			}
			if cerr := checkDomainError(err); cerr != nil {
				t.Errorf("unattached tool %q: %v", name, cerr)
				continue
			}
			var de *mcpcore.DomainError
			errors.As(err, &de)
			if de.Code != mcpcore.ErrBackendUnavailable {
				t.Errorf("unattached tool %q: want code %q, got %q", name, mcpcore.ErrBackendUnavailable, de.Code)
			}
		}
	})
}

func TestAllPacksNegativeInputsJSONRPC(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newFullPackServer(t, true)
	tools := srv.Registry().List()

	// Malformed JSON-RPC frame must never panic and must return a structured RPC error.
	malResp, pval, stack := handleRawSafely(ctx, srv, []byte(`{not-json`))
	if pval != nil {
		t.Fatalf("PANIC on malformed JSON-RPC frame: %v\n%s", pval, stack)
	}
	if malResp == nil || malResp.Error == nil {
		t.Fatalf("expected structured RPC error for malformed frame, got %+v", malResp)
	}

	rpcCases := []struct {
		label string
		args  any
	}{
		{label: "nil", args: nil},
		{label: "empty_object", args: map[string]any{}},
		{label: "bad_field", args: map[string]any{"bad": true}},
	}
	for _, spec := range tools {
		for _, tc := range rpcCases {
			frame, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      spec.Name,
					"arguments": tc.args,
				},
			})
			if err != nil {
				t.Fatalf("marshal frame %s/%s: %v", spec.Name, tc.label, err)
			}
			resp, pval, stack := handleRawSafely(ctx, srv, frame)
			if pval != nil {
				t.Fatalf("PANIC in HandleRaw %q with %s: %v\n%s", spec.Name, tc.label, pval, stack)
			}
			if resp == nil {
				t.Fatalf("nil response for %q with %s", spec.Name, tc.label)
			}
			if resp.Error != nil {
				t.Fatalf("unexpected RPC error for %q with %s: %+v", spec.Name, tc.label, resp.Error)
			}
			resBytes, err := json.Marshal(resp.Result)
			if err != nil {
				t.Fatalf("marshal result %q: %v", spec.Name, err)
			}
			var ctr mcpcore.CallToolResult
			if err := json.Unmarshal(resBytes, &ctr); err != nil {
				t.Fatalf("unmarshal CallToolResult %q: %v", spec.Name, err)
			}
			if len(ctr.Content) == 0 {
				t.Fatalf("empty content for %q with %s", spec.Name, tc.label)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(ctr.Content[0].Text), &payload); err != nil {
				t.Fatalf("non-JSON content for %q with %s: %v (text=%q)", spec.Name, tc.label, err, ctr.Content[0].Text)
			}
			if ctr.IsError {
				if payload["code"] == nil && payload["error"] == nil && payload["message"] == nil {
					t.Errorf("unstructured error payload for %q with %s: %v", spec.Name, tc.label, payload)
				}
			}
		}
	}
}

func TestAllPacksConcurrentRaceStress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newFullPackServer(t, true)
	tools := srv.Registry().List()

	concCases := []negCase{
		{label: "nil", raw: nil},
		{label: "empty_object", raw: json.RawMessage(`{}`)},
		{label: "bad_field", raw: json.RawMessage(`{"bad":true}`)},
		{label: "malformed_json", raw: json.RawMessage(`{not-json`)},
	}

	const workers = 8
	errCh := make(chan string, workers*len(tools)*len(concCases))
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := range workers {
		go func(workerID int) {
			defer wg.Done()
			for _, spec := range tools {
				for _, tc := range concCases {
					_, err, pval, stack := invokeDirectSafely(ctx, srv, spec.Name, tc.raw)
					if pval != nil {
						errCh <- fmt.Sprintf("worker %d PANIC %s/%s: %v\n%s", workerID, spec.Name, tc.label, pval, stack)
						return
					}
					if err != nil {
						if cerr := checkDomainError(err); cerr != nil {
							errCh <- fmt.Sprintf("worker %d %s/%s: %v", workerID, spec.Name, tc.label, cerr)
						}
					}
				}
			}
			if resp, pval, stack := handleRawSafely(ctx, srv, []byte(`{not-json`)); pval != nil {
				errCh <- fmt.Sprintf("worker %d PANIC HandleRaw malformed: %v\n%s", workerID, pval, stack)
			} else if resp == nil || resp.Error == nil {
				errCh <- fmt.Sprintf("worker %d HandleRaw malformed returned unexpected response: %+v", workerID, resp)
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Error(msg)
	}
}

func TestPackHandlerBoundsAndTypeMismatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newFullPackServer(t, true)

	cases := []struct {
		tool    string
		raw     string
		wantErr bool
	}{
		{tool: "topology_simp_optimize", raw: `{"config":{"nx":500,"ny":10}}`, wantErr: true},
		{tool: "topology_simp_optimize", raw: `{"config":{"nx":-5,"ny":-2,"max_iter":2}}`, wantErr: false},
		{tool: "mdao_doe_sample", raw: `{"samples":-1,"dim":2}`, wantErr: true},
		{tool: "mdao_doe_sample", raw: `{"samples":999999,"dim":2}`, wantErr: true},
		{tool: "mdao_doe_sample", raw: `{"samples":4,"dim":0}`, wantErr: true},
		{tool: "mdao_doe_sample", raw: `{"method":"bogus","samples":4,"dim":2}`, wantErr: true},
		{tool: "mdao_rbf_fit_predict", raw: `{"train_x":[[0]],"train_y":[1,2],"query_x":[[0]]}`, wantErr: true},
		{tool: "mdao_rbf_fit_predict", raw: `{"train_x":[[]],"train_y":[1],"query_x":[[]]}`, wantErr: true},
		{tool: "mdao_rbf_fit_predict", raw: `{"train_x":[[0,0]],"train_y":[1],"query_x":[[0]]}`, wantErr: true},
		{tool: "export3d_mesh_obj", raw: `{"positions":[0,0,0,1,0,0,0,1,0],"indices":[0,1,99]}`, wantErr: true},
		{tool: "export3d_mesh_stl", raw: `{"positions":[0,1],"indices":[0,1,2]}`, wantErr: true},
		{tool: "reliability_weibull", raw: `{"hours":-1,"beta":1.5,"eta_hours":100}`, wantErr: true},
		{tool: "reliability_weibull", raw: `{"hours":10,"beta":0,"eta_hours":100}`, wantErr: true},
		{tool: "reliability_weibull", raw: `{"hours":10,"beta":1.5,"eta_hours":-5}`, wantErr: true},
		{tool: "vault_seal", raw: `{"plaintext_base64":"AA==","password":"pw","iterations":-1}`, wantErr: true},
		{tool: "vault_seal", raw: `{"plaintext_base64":"!!!bad!!!","password":"pw"}`, wantErr: true},
		{tool: "vault_open", raw: `{"blob_base64":"!!!bad!!!","password":"pw"}`, wantErr: true},
		{tool: "vault_inspect", raw: `{"data_base64":"!!!bad!!!"}`, wantErr: true},
		{tool: "bench_sigrok_decode", raw: `{"archive_base64":"!!!bad!!!"}`, wantErr: true},
		{tool: "lidar_lcs", raw: `{"mesh":{"facets":[]}}`, wantErr: true},
		{tool: "lidar_stealth_envelope", raw: `{"mesh":{"facets":[]}}`, wantErr: true},
		{tool: "lidar_link_budget", raw: `{"sensor_preset":"bad","lcs_m2":1,"range_m":10}`, wantErr: true},
		{tool: "lidar_link_budget", raw: `{"weather":"blizzard","lcs_m2":1,"range_m":10}`, wantErr: true},
		{tool: "lidar_link_budget", raw: `{"lcs_m2":"not-a-num","range_m":10}`, wantErr: true},
		{tool: "plugins_set_param", raw: `{"id":"demo","reset":false}`, wantErr: true},
		{tool: "hwvcs_branch", raw: `{"action":"rebase"}`, wantErr: true},
		{tool: "hwvcs_branch", raw: `{"action":"create"}`, wantErr: true},
		{tool: "hwvcs_branch", raw: `{"action":"checkout"}`, wantErr: true},
		{tool: "hwvcs_log", raw: `{"limit":-1}`, wantErr: true},
		{tool: "hwvcs_log", raw: `{"limit":9999}`, wantErr: true},
	}

	for _, tc := range cases {
		_, err, pval, stack := invokeDirectSafely(ctx, srv, tc.tool, json.RawMessage(tc.raw))
		if pval != nil {
			t.Fatalf("PANIC in %q with %s: %v\n%s", tc.tool, tc.raw, pval, stack)
		}
		if tc.wantErr {
			if cerr := checkDomainError(err); cerr != nil {
				t.Errorf("%q with %s: %v", tc.tool, tc.raw, cerr)
			}
		} else if err != nil {
			if cerr := checkDomainError(err); cerr != nil {
				t.Errorf("%q with %s returned non-domain error: %v", tc.tool, tc.raw, cerr)
			}
		}
	}
}

func FuzzMCPToolArgs(f *testing.F) {
	seeds := []string{
		``,
		`{}`,
		`{"bad":true}`,
		`{not-json`,
		`null`,
		`[]`,
		`123`,
		`{"id":"missing"}`,
		`{"mesh":{"facets":[]}}`,
		`{"config":{"nx":1000}}`,
		`{"positions":[0],"indices":[99]}`,
	}
	for i, s := range seeds {
		f.Add(uint8(i), []byte(s))
	}

	srv := newFullPackServer(f, true)
	tools := srv.Registry().List()
	ctx := context.Background()

	f.Fuzz(func(t *testing.T, toolIdx uint8, raw []byte) {
		if len(tools) == 0 {
			return
		}
		name := tools[int(toolIdx)%len(tools)].Name
		_, err, pval, stack := invokeDirectSafely(ctx, srv, name, json.RawMessage(raw))
		if pval != nil {
			t.Fatalf("PANIC in tool %q with %q: %v\n%s", name, string(raw), pval, stack)
		}
		if err != nil {
			if cerr := checkDomainError(err); cerr != nil {
				t.Fatalf("tool %q with %q: %v", name, string(raw), cerr)
			}
		}
	})
}
