package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	codemodemcp "github.com/NullPunktsystems/Gongjang-core/pkg/codemode/mcp"
)

type rpcRespEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type callResultEnvelope struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func makeTestRegistry(t *testing.T) *codemode.Registry {
	t.Helper()
	reg := codemode.NewRegistry()

	type SeedIn struct {
		Base int `json:"base" desc:"Starting integer"`
	}
	type SeedOut struct {
		Value int `json:"value"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "math.seed",
		Aliases:     []string{"math_seed"},
		Summary:     "Return initial integer",
		Description: "Return initial integer value.",
		ReadOnly:    true,
	}, func(_ context.Context, in SeedIn) (SeedOut, error) {
		return SeedOut{Value: in.Base}, nil
	}); err != nil {
		t.Fatalf("register math.seed: %v", err)
	}

	type ScaleIn struct {
		Value  int `json:"value"`
		Factor int `json:"factor"`
	}
	type ScaleOut struct {
		Value int `json:"value"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "math.scale",
		Aliases:     []string{"math_scale"},
		Summary:     "Multiply value by factor",
		Description: "Multiply an integer value by factor.",
		ReadOnly:    true,
	}, func(_ context.Context, in ScaleIn) (ScaleOut, error) {
		return ScaleOut{Value: in.Value * in.Factor}, nil
	}); err != nil {
		t.Fatalf("register math.scale: %v", err)
	}

	type OffsetIn struct {
		Value int `json:"value"`
		Delta int `json:"delta"`
	}
	type OffsetOut struct {
		Final int `json:"final"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "math.offset",
		Aliases:     []string{"math_offset"},
		Summary:     "Add delta to value",
		Description: "Add delta to value and return final result.",
		ReadOnly:    true,
	}, func(_ context.Context, in OffsetIn) (OffsetOut, error) {
		return OffsetOut{Final: in.Value + in.Delta}, nil
	}); err != nil {
		t.Fatalf("register math.offset: %v", err)
	}

	type WriteIn struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	type WriteOut struct {
		Saved bool `json:"saved"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "state.write",
		Aliases:     []string{"state_write"},
		Summary:     "Mutate state",
		Description: "Write a key-value pair to state.",
		ReadOnly:    false,
		GateFeature: "state.mutation",
	}, func(_ context.Context, in WriteIn) (WriteOut, error) {
		return WriteOut{Saved: in.Key != ""}, nil
	}); err != nil {
		t.Fatalf("register state.write: %v", err)
	}

	return reg
}

func rpcCall(t *testing.T, srv *codemodemcp.Server, id int, method string, params any) ([]byte, rpcRespEnvelope) {
	t.Helper()
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	rawReq, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	rawResp := srv.HandleRaw(context.Background(), rawReq)
	if len(rawResp) == 0 {
		t.Fatalf("expected non-empty response for %s", method)
	}
	var env rpcRespEnvelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%s)", err, string(rawResp))
	}
	return rawResp, env
}

func TestCodeModeToolsListSizeWith160Tools(t *testing.T) {
	reg := codemode.NewRegistry()
	for i := range 160 {
		name := fmt.Sprintf("cat%02d.tool_%03d", i%10, i)
		if err := reg.Register(codemode.ToolDef{
			Name:        name,
			Summary:     "Synthetic tool for payload size test",
			Description: "Long description explaining parameters and engineering constraints for catalog stress testing.",
			ReadOnly:    i%2 == 0,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"alpha": map[string]any{"type": "string", "description": "Primary identifier"},
					"beta":  map[string]any{"type": "number", "description": "Numeric gain"},
					"gamma": map[string]any{"type": "boolean", "description": "Enable verbose output"},
				},
				"required": []string{"alpha"},
			},
			Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			},
		}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}

	srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
		AppName:   "engine-cli",
		Version:   "1.0.0",
		Mode:      codemodemcp.ModeCodeMode,
		TierLabel: "pro",
	})

	rawResp, env := rpcCall(t, srv, 1, "tools/list", nil)
	if env.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", env.Error)
	}
	if len(rawResp) > 4500 {
		t.Fatalf("ModeCodeMode tools/list size = %d bytes, want <= 4500", len(rawResp))
	}

	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(list.Tools) != 3 {
		t.Fatalf("got %d tools, want 3", len(list.Tools))
	}
	gotNames := []string{list.Tools[0].Name, list.Tools[1].Name, list.Tools[2].Name}
	wantNames := []string{"search", "execute", "info"}
	for i := range wantNames {
		if gotNames[i] != wantNames[i] {
			t.Fatalf("tool[%d] = %q, want %q", i, gotNames[i], wantNames[i])
		}
	}
}

func TestCodeModeLifecycleSearchExecuteInfo(t *testing.T) {
	reg := makeTestRegistry(t)
	srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
		AppName:   "demo-engine",
		Version:   "2.3.4",
		TierLabel: "standard",
	})

	// initialize
	_, initEnv := rpcCall(t, srv, 1, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if initEnv.Error != nil {
		t.Fatalf("initialize error: %+v", initEnv.Error)
	}

	// notifications/initialized -> nil
	notifResp := srv.HandleRaw(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if notifResp != nil {
		t.Fatalf("expected nil response for notification, got %s", string(notifResp))
	}

	// ping
	_, pingEnv := rpcCall(t, srv, 2, "ping", nil)
	if pingEnv.Error != nil {
		t.Fatalf("ping error: %+v", pingEnv.Error)
	}

	// info
	_, infoEnv := rpcCall(t, srv, 3, "tools/call", map[string]any{
		"name":      "info",
		"arguments": map[string]any{},
	})
	if infoEnv.Error != nil {
		t.Fatalf("info RPC error: %+v", infoEnv.Error)
	}
	var infoCall callResultEnvelope
	if err := json.Unmarshal(infoEnv.Result, &infoCall); err != nil {
		t.Fatalf("unmarshal info result: %v", err)
	}
	if infoCall.IsError || len(infoCall.Content) != 1 {
		t.Fatalf("unexpected info call result: %+v", infoCall)
	}
	var infoPayload map[string]any
	if err := json.Unmarshal([]byte(infoCall.Content[0].Text), &infoPayload); err != nil {
		t.Fatalf("unmarshal info text: %v", err)
	}
	if infoPayload["app"] != "demo-engine" || infoPayload["version"] != "2.3.4" ||
		infoPayload["mode"] != "codemode" || infoPayload["tier_label"] != "standard" ||
		infoPayload["read_only"] != false || int(infoPayload["tool_count"].(float64)) != 4 {
		t.Fatalf("unexpected info payload: %+v", infoPayload)
	}

	// search
	_, searchEnv := rpcCall(t, srv, 4, "tools/call", map[string]any{
		"name": "search",
		"arguments": map[string]any{
			"code": `() => tools.filter(t => t.category === "math").map(t => t.name)`,
		},
	})
	var searchCall callResultEnvelope
	if err := json.Unmarshal(searchEnv.Result, &searchCall); err != nil {
		t.Fatalf("unmarshal search result: %v", err)
	}
	if searchCall.IsError {
		t.Fatalf("search returned error: %s", searchCall.Content[0].Text)
	}
	var searchPayload struct {
		Result []string `json:"result"`
	}
	if err := json.Unmarshal([]byte(searchCall.Content[0].Text), &searchPayload); err != nil {
		t.Fatalf("unmarshal search text: %v", err)
	}
	if len(searchPayload.Result) != 3 {
		t.Fatalf("search found %v, want 3 math tools", searchPayload.Result)
	}

	// execute: 3-step app.call() chain
	_, execEnv := rpcCall(t, srv, 5, "tools/call", map[string]any{
		"name": "execute",
		"arguments": map[string]any{
			"code": `() => {
				console.log("starting chain");
				const s1 = app.call("math.seed", { base: 4 });
				const s2 = app.call("math.scale", { value: s1.value, factor: 5 });
				const s3 = app.call("math.offset", { value: s2.value, delta: 2 });
				return s3;
			}`,
		},
	})
	var execCall callResultEnvelope
	if err := json.Unmarshal(execEnv.Result, &execCall); err != nil {
		t.Fatalf("unmarshal execute result: %v", err)
	}
	if execCall.IsError {
		t.Fatalf("execute returned error: %s", execCall.Content[0].Text)
	}
	var execPayload struct {
		Result    map[string]any `json:"result"`
		CallCount int            `json:"call_count"`
		Logs      []string       `json:"logs"`
	}
	if err := json.Unmarshal([]byte(execCall.Content[0].Text), &execPayload); err != nil {
		t.Fatalf("unmarshal execute text: %v", err)
	}
	if execPayload.CallCount != 3 {
		t.Fatalf("call_count = %d, want 3", execPayload.CallCount)
	}
	if int(execPayload.Result["final"].(float64)) != 22 {
		t.Fatalf("final = %v, want 22", execPayload.Result["final"])
	}
	if len(execPayload.Logs) != 1 || execPayload.Logs[0] != "starting chain" {
		t.Fatalf("logs = %v, want [starting chain]", execPayload.Logs)
	}
}

func TestReadOnlyAndGateCheckerParity(t *testing.T) {
	reg := makeTestRegistry(t)
	deniedErr := errors.New("license tier insufficient")

	for _, mode := range []codemodemcp.Mode{codemodemcp.ModeCodeMode, codemodemcp.ModeClassic} {
		t.Run(string(mode)+"_readonly", func(t *testing.T) {
			srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
				Mode:     mode,
				ReadOnly: true,
			})
			var params map[string]any
			if mode == codemodemcp.ModeCodeMode {
				params = map[string]any{
					"name":      "execute",
					"arguments": map[string]any{"code": `app.call("state.write", { key: "k", value: "v" })`},
				}
			} else {
				params = map[string]any{
					"name":      "state.write",
					"arguments": map[string]any{"key": "k", "value": "v"},
				}
			}
			_, env := rpcCall(t, srv, 1, "tools/call", params)
			if env.Error != nil {
				t.Fatalf("unexpected RPC error: %+v", env.Error)
			}
			var call callResultEnvelope
			if err := json.Unmarshal(env.Result, &call); err != nil {
				t.Fatalf("unmarshal result: %v", err)
			}
			if !call.IsError || !strings.Contains(call.Content[0].Text, "read-only") {
				t.Fatalf("expected read-only error, got %+v", call)
			}
		})

		t.Run(string(mode)+"_gate", func(t *testing.T) {
			srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
				Mode: mode,
				GateChecker: func(_ context.Context, feature string) error {
					if feature == "state.mutation" {
						return deniedErr
					}
					return nil
				},
			})
			var params map[string]any
			if mode == codemodemcp.ModeCodeMode {
				params = map[string]any{
					"name":      "execute",
					"arguments": map[string]any{"code": `app.call("state.write", { key: "k", value: "v" })`},
				}
			} else {
				params = map[string]any{
					"name":      "state.write",
					"arguments": map[string]any{"key": "k", "value": "v"},
				}
			}
			_, env := rpcCall(t, srv, 2, "tools/call", params)
			if env.Error != nil {
				t.Fatalf("unexpected RPC error: %+v", env.Error)
			}
			var call callResultEnvelope
			if err := json.Unmarshal(env.Result, &call); err != nil {
				t.Fatalf("unmarshal result: %v", err)
			}
			if !call.IsError || !strings.Contains(call.Content[0].Text, "license tier insufficient") {
				t.Fatalf("expected gate denial error, got %+v", call)
			}
		})
	}
}

func TestModeClassicParityAndAliases(t *testing.T) {
	reg := makeTestRegistry(t)
	srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
		Mode:              codemodemcp.ModeClassic,
		ClassicUseAliases: true,
	})

	_, listEnv := rpcCall(t, srv, 1, "tools/list", nil)
	if listEnv.Error != nil {
		t.Fatalf("tools/list error: %+v", listEnv.Error)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
			Annotations map[string]any `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listEnv.Result, &list); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(list.Tools) != 4 {
		t.Fatalf("got %d tools, want 4", len(list.Tools))
	}
	foundAlias := false
	for _, tool := range list.Tools {
		if tool.Name == "math_seed" {
			foundAlias = true
			if tool.Annotations["readOnlyHint"] != true {
				t.Fatalf("expected readOnlyHint=true for math_seed, got %+v", tool.Annotations)
			}
			if tool.InputSchema["type"] != "object" {
				t.Fatalf("unexpected inputSchema: %+v", tool.InputSchema)
			}
		}
	}
	if !foundAlias {
		t.Fatalf("expected ClassicUseAliases to expose math_seed, got %+v", list.Tools)
	}

	// Invoke by alias
	_, callEnv := rpcCall(t, srv, 2, "tools/call", map[string]any{
		"name":      "math_seed",
		"arguments": map[string]any{"base": 9},
	})
	var call callResultEnvelope
	if err := json.Unmarshal(callEnv.Result, &call); err != nil {
		t.Fatalf("unmarshal call: %v", err)
	}
	if call.IsError || !strings.Contains(call.Content[0].Text, `"value":9`) {
		t.Fatalf("unexpected classic call result: %+v", call)
	}
}

func TestServeStdioAndHTTPHandler(t *testing.T) {
	reg := makeTestRegistry(t)
	srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{AppName: "stdio-test"})

	// Stdio transport
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		``,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"info","arguments":{}}}`,
	}, "\n") + "\n")
	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), in, &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d stdio response lines, want 2: %q", len(lines), out.String())
	}

	// HTTP transport
	ts := httptest.NewServer(srv.HTTPHandler())
	defer ts.Close()

	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", resp.StatusCode)
	}

	postResp, err := http.Post(ts.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	body, _ := io.ReadAll(postResp.Body)
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"result":{}`) {
		t.Fatalf("POST status=%d body=%s", postResp.StatusCode, string(body))
	}

	notifResp, err := http.Post(ts.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil {
		t.Fatalf("POST notif: %v", err)
	}
	_ = notifResp.Body.Close()
	if notifResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST notif status = %d, want 202", notifResp.StatusCode)
	}
}

func TestCodeModeEnablePlanTool(t *testing.T) {
	reg := makeTestRegistry(t)
	srv := codemodemcp.NewServer(reg, codemodemcp.ServerConfig{
		AppName:        "plan-engine",
		Version:        "1.0.0",
		Mode:           codemodemcp.ModeCodeMode,
		EnablePlanTool: true,
	})

	_, listEnv := rpcCall(t, srv, 1, "tools/list", nil)
	if listEnv.Error != nil {
		t.Fatalf("tools/list error: %+v", listEnv.Error)
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listEnv.Result, &list); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(list.Tools) != 4 || list.Tools[3].Name != "plan" {
		t.Fatalf("expected 4 tools ending with plan, got %+v", list.Tools)
	}

	_, planEnv := rpcCall(t, srv, 2, "tools/call", map[string]any{
		"name": "plan",
		"arguments": map[string]any{
			"stop_on_error": true,
			"steps": []map[string]any{
				{"id": "s1", "tool": "math.seed", "args": map[string]any{"base": 4}},
				{"id": "s2", "tool": "math.scale", "args": map[string]any{"factor": 5}, "bindings": map[string]string{"value": "$s1.value"}},
				{"id": "s3", "tool": "math.offset", "args": map[string]any{"delta": 2}, "bindings": map[string]string{"value": "$s2.value"}},
			},
		},
	})
	if planEnv.Error != nil {
		t.Fatalf("plan RPC error: %+v", planEnv.Error)
	}
	var call callResultEnvelope
	if err := json.Unmarshal(planEnv.Result, &call); err != nil {
		t.Fatalf("unmarshal plan result: %v", err)
	}
	if call.IsError || !strings.Contains(call.Content[0].Text, `"final":22`) {
		t.Fatalf("unexpected plan call result: %+v", call)
	}
}
