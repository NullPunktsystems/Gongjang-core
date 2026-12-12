package mcpcore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type wireResp struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

func decodeResp(t *testing.T, resp *Response) wireResp {
	t.Helper()
	if resp == nil {
		t.Fatal("nil response")
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var w wireResp
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

func rpcCtx(t *testing.T, ctx context.Context, s *Server, method string, params any) wireResp {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		raw = b
	}
	return decodeResp(t, s.Dispatch(ctx, &Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: raw}))
}

func rpc(t *testing.T, s *Server, method string, params any) wireResp {
	t.Helper()
	return rpcCtx(t, context.Background(), s, method, params)
}

func notify(s *Server, ctx context.Context, method string, params any) {
	raw, _ := json.Marshal(params)
	s.Dispatch(ctx, &Request{JSONRPC: "2.0", Method: method, Params: raw})
}

func callTool(t *testing.T, s *Server, name string, args any) CallToolResult {
	t.Helper()
	w := rpc(t, s, "tools/call", map[string]any{"name": name, "arguments": args})
	if w.Error != nil {
		t.Fatalf("tools/call %s: protocol error %+v", name, w.Error)
	}
	var res CallToolResult
	if err := json.Unmarshal(w.Result, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func payload(t *testing.T, res CallToolResult, out any) {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("empty content")
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), out); err != nil {
		t.Fatalf("decode %q: %v", res.Content[0].Text, err)
	}
}

func errorCode(t *testing.T, res CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected error result, got %+v", res)
	}
	var body struct {
		Error DomainError `json:"error"`
	}
	payload(t, res, &body)
	return body.Error.Code
}

func TestInitializeAndPing(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{
		Name:         "trace-mcp",
		Version:      "1.2.3",
		Instructions: "use tools",
		ServerInfo:   map[string]any{"mode": "headless", "name": "ignored"},
	})
	var init struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      map[string]any `json:"serverInfo"`
		Instructions    string         `json:"instructions"`
	}
	w := rpc(t, s, "initialize", map[string]any{"protocolVersion": ProtocolVersionCompat})
	if err := json.Unmarshal(w.Result, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != ProtocolVersionCompat || init.ServerInfo["name"] != "trace-mcp" ||
		init.ServerInfo["version"] != "1.2.3" || init.ServerInfo["mode"] != "headless" || init.Instructions != "use tools" {
		t.Fatalf("initialize = %+v", init)
	}
	for _, c := range []string{"tools", "resources", "prompts"} {
		if _, ok := init.Capabilities[c]; !ok {
			t.Errorf("capability %q missing", c)
		}
	}
	w = rpc(t, s, "initialize", map[string]any{"protocolVersion": "1999-01-01"})
	_ = json.Unmarshal(w.Result, &init)
	if init.ProtocolVersion != ProtocolVersionLatest {
		t.Fatalf("fallback version = %s", init.ProtocolVersion)
	}

	if w := rpc(t, s, "ping", nil); w.Error != nil || string(w.Result) != "{}" {
		t.Fatalf("ping = %+v", w)
	}
	if s.Initialized() {
		t.Fatal("initialized before notification")
	}
	notify(s, context.Background(), "notifications/initialized", nil)
	if !s.Initialized() {
		t.Fatal("notifications/initialized ignored")
	}
	if d := NewServer(ServerConfig{}); d.Name() != "gongjang-mcp" {
		t.Fatalf("default name = %q", d.Name())
	}
}

func TestToolsCallOutcomes(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	reg := func(name string, fn ToolHandler) {
		t.Helper()
		if err := s.RegisterTool(ToolSpec{Name: name, Description: name}, fn); err != nil {
			t.Fatal(err)
		}
	}
	reg("payload", func(_ context.Context, args json.RawMessage) (any, error) {
		return map[string]any{"args": json.RawMessage(args)}, nil
	})
	reg("result", func(context.Context, json.RawMessage) (any, error) {
		return &CallToolResult{Content: []ContentBlock{{Type: "image", Data: "AA==", MimeType: "image/png"}}}, nil
	})
	reg("value", func(context.Context, json.RawMessage) (any, error) {
		return CallToolResult{Content: []ContentBlock{{Type: "text", Text: "v"}}}, nil
	})
	reg("nilres", func(context.Context, json.RawMessage) (any, error) { return (*CallToolResult)(nil), nil })
	reg("domain", func(context.Context, json.RawMessage) (any, error) {
		return nil, &DomainError{Code: "INVALID_GEOMETRY", Message: "bad wing"}
	})
	reg("rpc", func(context.Context, json.RawMessage) (any, error) {
		return nil, &RPCError{Code: -32099, Message: "custom protocol"}
	})
	reg("plain", func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("plain") })
	reg("panic", func(context.Context, json.RawMessage) (any, error) { panic("boom") })
	reg("nan", func(context.Context, json.RawMessage) (any, error) { return map[string]any{"x": math.NaN()}, nil })
	reg("canceled", func(context.Context, json.RawMessage) (any, error) { return nil, context.Canceled })
	reg("deadline", func(context.Context, json.RawMessage) (any, error) { return nil, context.DeadlineExceeded })

	type argsEcho struct {
		Args map[string]any `json:"args"`
	}
	var got argsEcho
	payload(t, callTool(t, s, "payload", map[string]any{"k": "v"}), &got)
	if got.Args["k"] != "v" {
		t.Fatalf("payload args = %v", got.Args)
	}
	var empty argsEcho
	payload(t, callTool(t, s, "payload", nil), &empty)
	if empty.Args == nil || len(empty.Args) != 0 {
		t.Fatalf("null arguments not normalized to {}: %v", empty.Args)
	}
	if res := callTool(t, s, "result", nil); res.IsError || res.Content[0].MimeType != "image/png" {
		t.Fatalf("result = %+v", res)
	}
	if res := callTool(t, s, "value", nil); res.Content[0].Text != "v" {
		t.Fatalf("value = %+v", res)
	}
	if res := callTool(t, s, "nilres", nil); res.IsError || res.Content == nil {
		t.Fatalf("nilres = %+v", res)
	}

	codes := map[string]string{
		"domain":   "INVALID_GEOMETRY",
		"plain":    ErrInternal,
		"panic":    ErrInternal,
		"nan":      ErrSolverNonFinite,
		"canceled": ErrJobCancelled,
		"deadline": ErrBudgetExceeded,
	}
	for name, want := range codes {
		if got := errorCode(t, callTool(t, s, name, nil)); got != want {
			t.Errorf("%s: code %q, want %q", name, got, want)
		}
	}

	if w := rpc(t, s, "tools/call", map[string]any{"name": "rpc"}); w.Error == nil || w.Error.Code != -32099 {
		t.Fatalf("rpc error = %+v", w)
	}
	if w := rpc(t, s, "tools/call", map[string]any{"name": "missing"}); w.Error == nil || w.Error.Code != CodeInvalidParams {
		t.Fatalf("unknown tool = %+v", w)
	}
	if w := rpc(t, s, "tools/call", map[string]any{}); w.Error == nil || w.Error.Code != CodeInvalidParams {
		t.Fatalf("missing name = %+v", w)
	}
	if w := rpc(t, s, "tools/call", []int{1}); w.Error == nil || w.Error.Code != CodeInvalidParams {
		t.Fatalf("bad params = %+v", w)
	}

	var list struct {
		Tools []ToolSpec `json:"tools"`
	}
	if err := json.Unmarshal(rpc(t, s, "tools/list", nil).Result, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 11 || list.Tools[0].Name != "canceled" {
		t.Fatalf("tools/list = %+v", list.Tools)
	}
}

const testToolsJSON = `{"tools":[
  {"name":"inspect","description":"Inspect model","inputSchema":{"type":"object","properties":{"id":{"type":"string"}}}},
  {"name":"touch","description":"Human click","x-options":{"human":true}},
  {"name":"solve","description":"Long solve","x-options":{"async":true,"cacheable":true}}
]}`

func TestLoadToolsJSON(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	if err := s.LoadToolsJSON([]byte(testToolsJSON)); err != nil {
		t.Fatal(err)
	}
	if s.Registry().Len() != 3 {
		t.Fatalf("Len = %d", s.Registry().Len())
	}
	spec, _ := s.Registry().Spec("inspect")
	if !strings.Contains(string(spec.InputSchema), `"id"`) {
		t.Fatalf("schema lost: %s", spec.InputSchema)
	}
	if code := errorCode(t, callTool(t, s, "inspect", nil)); code != ErrNotImplemented {
		t.Fatalf("unbound tool code = %s", code)
	}
	if !s.HumanMode().IsHumanTool("touch") {
		t.Fatal("x-options.human not applied")
	}
	if o := s.toolOptions("solve"); !o.async || !o.cacheable {
		t.Fatalf("x-options for solve = %+v", o)
	}

	if err := s.HandleTool("inspect", func(context.Context, json.RawMessage) (any, error) {
		return map[string]string{"ok": "yes"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := callTool(t, s, "inspect", nil); res.IsError {
		t.Fatalf("bound tool failed: %+v", res)
	}
	if err := s.HandleTool("undeclared", func(context.Context, json.RawMessage) (any, error) { return nil, nil }); err == nil {
		t.Fatal("HandleTool on undeclared tool succeeded")
	}
	if err := s.HandleTool("inspect", nil); err == nil {
		t.Fatal("HandleTool accepted nil handler")
	}

	// Reloading keeps bound handlers and merges options.
	if err := s.LoadToolsJSON([]byte(`[{"name":"inspect","description":"v2"}]`)); err != nil {
		t.Fatal(err)
	}
	if res := callTool(t, s, "inspect", nil); res.IsError {
		t.Fatal("reload dropped handler")
	}
	if spec, _ := s.Registry().Spec("inspect"); spec.Description != "v2" {
		t.Fatalf("reload kept old spec: %+v", spec)
	}
	if o := s.toolOptions("solve"); !o.async {
		t.Fatal("reload of another tool reset options")
	}
}

func TestLoadToolsJSONErrors(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"bad json":       `[{`,
		"empty array":    `[]`,
		"wrong wrapper":  `{"tool":[{"name":"x"}]}`,
		"no name":        `[{"description":"x"}]`,
		"duplicate":      `[{"name":"a"},{"name":"a"}]`,
		"schema array":   `[{"name":"a","inputSchema":[1]}]`,
		"schema null":    `[{"name":"a","inputSchema":null}]`,
		"partial reject": `[{"name":"good"},{"name":""}]`,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			s := NewServer(ServerConfig{})
			if err := s.LoadToolsJSON([]byte(raw)); err == nil {
				t.Fatalf("LoadToolsJSON(%s) succeeded", raw)
			}
			if s.Registry().Len() != 0 {
				t.Fatal("tools registered despite validation failure")
			}
		})
	}
}

func TestServerHumanModeGating(t *testing.T) {
	t.Parallel()
	touch := func(context.Context, json.RawMessage) (any, error) { return map[string]bool{"clicked": true}, nil }
	s := NewServer(ServerConfig{Name: "aperture-mcp"})
	if err := s.RegisterTool(ToolSpec{Name: "ide_human_interact"}, touch, HumanOnly()); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, s, "ide_human_interact", map[string]any{"x": 1})
	if errorCode(t, res) != ErrInvalidParameter || !strings.Contains(res.Content[0].Text, "aperture-mcp") {
		t.Fatalf("disabled call = %+v", res)
	}
	if res := callTool(t, s, "ide_human_interact", map[string]any{"human_mode": true}); res.IsError {
		t.Fatalf("override rejected: %+v", res)
	}

	on := NewServer(ServerConfig{HumanMode: true})
	if err := on.RegisterTool(ToolSpec{Name: "ide_human_interact"}, touch, HumanOnly()); err != nil {
		t.Fatal(err)
	}
	if res := callTool(t, on, "ide_human_interact", nil); res.IsError {
		t.Fatalf("enabled server rejected call: %+v", res)
	}

	s.HumanMode().SetHideWhenDisabled(true)
	var list struct {
		Tools []ToolSpec `json:"tools"`
	}
	_ = json.Unmarshal(rpc(t, s, "tools/list", nil).Result, &list)
	if len(list.Tools) != 0 {
		t.Fatalf("hidden human tool listed: %+v", list.Tools)
	}
}

func TestAsyncToolAndJobTools(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	if err := s.RegisterJobTools(); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	if err := s.RegisterTool(ToolSpec{Name: "solve"}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		calls.Add(1)
		ReportProgress(ctx, 1, 1, "done")
		return map[string]int{"answer": 42}, nil
	}, Async()); err != nil {
		t.Fatal(err)
	}

	var started struct {
		Status JobState `json:"status"`
		JobID  string   `json:"job_id"`
		RunID  string   `json:"run_id"`
	}
	payload(t, callTool(t, s, "solve", map[string]any{"execution": map[string]any{"mode": "async"}}), &started)
	if started.Status != JobRunning || started.JobID == "" || started.RunID == "" {
		t.Fatalf("async start = %+v", started)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Jobs().Wait(ctx, started.JobID); err != nil {
		t.Fatal(err)
	}

	var status JobRecord
	payload(t, callTool(t, s, "job_status", map[string]any{"job_id": started.JobID}), &status)
	if status.Status != JobCompleted || status.Result == nil || !strings.Contains(status.Result.Content[0].Text, "42") {
		t.Fatalf("job_status = %+v", status)
	}
	if code := errorCode(t, callTool(t, s, "job_status", map[string]any{"job_id": "nope"})); code != ErrJobNotFound {
		t.Fatalf("job_status unknown = %s", code)
	}
	if code := errorCode(t, callTool(t, s, "job_status", nil)); code != ErrInvalidParameter {
		t.Fatalf("job_status missing id = %s", code)
	}
	if code := errorCode(t, callTool(t, s, "job_cancel", map[string]any{"job_id": "nope"})); code != ErrJobNotFound {
		t.Fatalf("job_cancel unknown = %s", code)
	}
	var cancelled map[string]any
	payload(t, callTool(t, s, "job_cancel", map[string]any{"job_id": started.JobID}), &cancelled)
	if cancelled["cancelled"] != true {
		t.Fatalf("job_cancel = %v", cancelled)
	}

	// Without execution.mode=async the tool runs synchronously.
	var syncRes map[string]int
	payload(t, callTool(t, s, "solve", nil), &syncRes)
	if syncRes["answer"] != 42 || calls.Load() != 2 {
		t.Fatalf("sync call = %v (calls %d)", syncRes, calls.Load())
	}
}

func TestAsyncBudgetExceeded(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{Budget: BudgetConfig{MaxConcurrentJobs: 1}})
	release := make(chan struct{})
	defer close(release)
	if err := s.RegisterTool(ToolSpec{Name: "block"}, func(context.Context, json.RawMessage) (any, error) {
		<-release
		return nil, nil
	}, Async()); err != nil {
		t.Fatal(err)
	}
	async := map[string]any{"execution": map[string]any{"mode": "async"}}
	if res := callTool(t, s, "block", async); res.IsError {
		t.Fatalf("first submit failed: %+v", res)
	}
	if code := errorCode(t, callTool(t, s, "block", async)); code != ErrBudgetExceeded {
		t.Fatalf("second submit code = %s", code)
	}
}

func TestCacheableTool(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	var calls atomic.Int32
	if err := s.RegisterTool(ToolSpec{Name: "polar"}, func(_ context.Context, args json.RawMessage) (any, error) {
		calls.Add(1)
		var p struct{ Alpha float64 }
		_ = json.Unmarshal(args, &p)
		if p.Alpha < 0 {
			return nil, &DomainError{Code: ErrInvalidParameter, Message: "negative alpha"}
		}
		return map[string]float64{"cl": p.Alpha * 0.1}, nil
	}, Cacheable()); err != nil {
		t.Fatal(err)
	}
	callTool(t, s, "polar", json.RawMessage(`{"Alpha":2,"Re":1e6}`))
	callTool(t, s, "polar", json.RawMessage(`{"Re":1e6,"Alpha":2}`))
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (cache hit)", calls.Load())
	}
	callTool(t, s, "polar", map[string]any{"Alpha": 3})
	callTool(t, s, "polar", map[string]any{"Alpha": -1})
	callTool(t, s, "polar", map[string]any{"Alpha": -1})
	if calls.Load() != 4 {
		t.Fatalf("calls = %d, want 4 (errors not cached)", calls.Load())
	}
	if s.Cache().Len() != 2 {
		t.Fatalf("cache len = %d", s.Cache().Len())
	}
}

type notifSink struct {
	mu    sync.Mutex
	notes []Notification
}

func (n *notifSink) add(x Notification) {
	n.mu.Lock()
	n.notes = append(n.notes, x)
	n.mu.Unlock()
}

func (n *notifSink) snapshot() []Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]Notification(nil), n.notes...)
}

func TestProgressNotifications(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	var sink notifSink
	s.SetNotifier(sink.add)
	if err := s.RegisterTool(ToolSpec{Name: "work"}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		ReportProgress(ctx, 1, 4, "quarter")
		return "ok", nil
	}); err != nil {
		t.Fatal(err)
	}
	callTool(t, s, "work", nil)
	if len(sink.snapshot()) != 0 {
		t.Fatal("progress emitted without token")
	}
	w := rpc(t, s, "tools/call", map[string]any{"name": "work", "_meta": map[string]any{"progressToken": "tok"}})
	if w.Error != nil {
		t.Fatal(w.Error)
	}
	notes := sink.snapshot()
	if len(notes) != 1 || notes[0].Method != "notifications/progress" || notes[0].JSONRPC != "2.0" {
		t.Fatalf("notes = %+v", notes)
	}
	params := notes[0].Params.(map[string]any)
	if params["progressToken"] != "tok" || params["progress"] != 1.0 || params["total"] != 4.0 || params["message"] != "quarter" {
		t.Fatalf("progress params = %v", params)
	}
}

func waitInFlight(t *testing.T, s *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		n := len(s.inFlight)
		s.mu.RUnlock()
		if n >= want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("in-flight requests never reached %d", want)
}

func blockingServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(ServerConfig{})
	if err := s.RegisterTool(ToolSpec{Name: "block"}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCancellationIsSessionScoped(t *testing.T) {
	t.Parallel()
	s := blockingServer(t)
	ctxA := WithSessionID(context.Background(), "A")
	ctxB := WithSessionID(context.Background(), "B")

	done := make(chan *Response, 1)
	go func() {
		params, _ := json.Marshal(map[string]any{"name": "block"})
		done <- s.Dispatch(ctxA, &Request{JSONRPC: "2.0", ID: json.RawMessage("9"), Method: "tools/call", Params: params})
	}()
	waitInFlight(t, s, 1)

	notify(s, ctxB, "notifications/cancelled", map[string]any{"requestId": 9})
	select {
	case <-done:
		t.Fatal("cancel from another session took effect")
	case <-time.After(30 * time.Millisecond):
	}

	notify(s, ctxA, "notifications/cancelled", map[string]any{"requestId": 9})
	select {
	case resp := <-done:
		var res CallToolResult
		_ = json.Unmarshal(decodeResp(t, resp).Result, &res)
		if errorCode(t, res) != ErrJobCancelled {
			t.Fatalf("cancelled result = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request not cancelled")
	}
}

func TestShutdownCancelsInFlight(t *testing.T) {
	t.Parallel()
	s := blockingServer(t)
	done := make(chan struct{})
	go func() {
		s.Dispatch(context.Background(), &Request{
			JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call",
			Params: json.RawMessage(`{"name":"block"}`),
		})
		close(done)
	}()
	waitInFlight(t, s, 1)
	s.Shutdown()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not cancel in-flight request")
	}
}

func TestPrompts(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	err := s.RegisterPrompt(PromptSpec{
		Name:        "review",
		Description: "Design review",
		Arguments:   []PromptArgument{{Name: "focus", Required: true}},
	}, func(_ context.Context, args map[string]string) (*PromptResult, error) {
		if args["focus"] == "fail" {
			return nil, &DomainError{Code: ErrInvalidParameter, Message: "bad focus"}
		}
		return &PromptResult{Messages: []PromptMessage{{Role: "user", Content: ContentBlock{Type: "text", Text: "Review " + args["focus"]}}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.RegisterPrompt(PromptSpec{Name: "empty"}, func(context.Context, map[string]string) (*PromptResult, error) { return nil, nil })

	var list struct {
		Prompts []PromptSpec `json:"prompts"`
	}
	_ = json.Unmarshal(rpc(t, s, "prompts/list", nil).Result, &list)
	if len(list.Prompts) != 2 || list.Prompts[0].Name != "empty" {
		t.Fatalf("prompts/list = %+v", list)
	}

	var got PromptResult
	w := rpc(t, s, "prompts/get", map[string]any{"name": "review", "arguments": map[string]string{"focus": "wing"}})
	if err := json.Unmarshal(w.Result, &got); err != nil {
		t.Fatal(err)
	}
	if got.Description != "Design review" || got.Messages[0].Content.Text != "Review wing" {
		t.Fatalf("prompts/get = %+v", got)
	}
	w = rpc(t, s, "prompts/get", map[string]any{"name": "empty"})
	if !strings.Contains(string(w.Result), `"messages":[]`) {
		t.Fatalf("empty prompt = %s", w.Result)
	}

	errCases := []map[string]any{
		{"name": "review"},
		{"name": "review", "arguments": map[string]string{"focus": "  "}},
		{"name": "nope"},
		{},
		{"name": "review", "arguments": map[string]string{"focus": "fail"}},
	}
	for _, p := range errCases {
		if w := rpc(t, s, "prompts/get", p); w.Error == nil || w.Error.Code != CodeInvalidParams {
			t.Errorf("prompts/get %v = %+v", p, w)
		}
	}
	if err := s.RegisterPrompt(PromptSpec{}, nil); err == nil {
		t.Fatal("empty prompt accepted")
	}
	if err := s.RegisterPrompt(PromptSpec{Name: "x"}, nil); err == nil {
		t.Fatal("nil prompt handler accepted")
	}
}

func TestResources(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	var sink notifSink
	s.SetNotifier(sink.add)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.RegisterResource(ResourceSpec{URI: "app://project/model", MimeType: "application/json"},
		func(_ context.Context, uri string) ([]ResourceContents, error) {
			return []ResourceContents{{Text: `{"rev":1}`, MimeType: "application/json"}}, nil
		}))
	must(s.RegisterResource(ResourceSpec{URI: "app://a/first", Name: "First"},
		func(context.Context, string) ([]ResourceContents, error) { return nil, errors.New("disk gone") }))
	must(s.RegisterResourceTemplate(ResourceTemplate{URITemplate: "app://runs/{run_id}/{artifact}.json"},
		func(_ context.Context, uri string, vars map[string]string) ([]ResourceContents, error) {
			return []ResourceContents{{URI: uri, Text: vars["run_id"] + ":" + vars["artifact"]}}, nil
		}))

	var list struct {
		Resources []ResourceSpec `json:"resources"`
	}
	_ = json.Unmarshal(rpc(t, s, "resources/list", nil).Result, &list)
	if len(list.Resources) != 2 || list.Resources[0].URI != "app://a/first" || list.Resources[1].Name != "app://project/model" {
		t.Fatalf("resources/list = %+v", list)
	}
	var tl struct {
		ResourceTemplates []ResourceTemplate `json:"resourceTemplates"`
	}
	_ = json.Unmarshal(rpc(t, s, "resources/templates/list", nil).Result, &tl)
	if len(tl.ResourceTemplates) != 1 || tl.ResourceTemplates[0].Name != "app://runs/{run_id}/{artifact}.json" {
		t.Fatalf("templates = %+v", tl)
	}

	read := func(uri string) (wireResp, []ResourceContents) {
		w := rpc(t, s, "resources/read", map[string]string{"uri": uri})
		var body struct {
			Contents []ResourceContents `json:"contents"`
		}
		_ = json.Unmarshal(w.Result, &body)
		return w, body.Contents
	}
	if _, c := read("app://project/model"); len(c) != 1 || c[0].URI != "app://project/model" || c[0].Text != `{"rev":1}` {
		t.Fatalf("exact read = %+v", c)
	}
	if _, c := read("app://runs/run_000007/summary.json"); len(c) != 1 || c[0].Text != "run_000007:summary" {
		t.Fatalf("template read = %+v", c)
	}
	if w, _ := read("app://runs/a/b/c.json"); w.Error == nil || w.Error.Code != CodeResourceNotFound {
		t.Fatalf("multi-segment var matched: %+v", w)
	}
	if w, _ := read("app://nothing"); w.Error == nil || w.Error.Code != CodeResourceNotFound {
		t.Fatalf("missing resource = %+v", w)
	}
	if w, _ := read("app://a/first"); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("handler error = %+v", w)
	}
	if w := rpc(t, s, "resources/read", map[string]string{}); w.Error == nil || w.Error.Code != CodeInvalidParams {
		t.Fatalf("missing uri = %+v", w)
	}

	s.NotifyResourceUpdated("app://project/model")
	if len(sink.snapshot()) != 0 {
		t.Fatal("notified without subscription")
	}
	if w := rpc(t, s, "resources/subscribe", map[string]string{"uri": "app://project/model"}); w.Error != nil {
		t.Fatal(w.Error)
	}
	s.NotifyResourceUpdated("app://project/model")
	notes := sink.snapshot()
	if len(notes) != 1 || notes[0].Method != "notifications/resources/updated" {
		t.Fatalf("notes = %+v", notes)
	}
	rpc(t, s, "resources/unsubscribe", map[string]string{"uri": "app://project/model"})
	s.NotifyResourceUpdated("app://project/model")
	if len(sink.snapshot()) != 1 {
		t.Fatal("notified after unsubscribe")
	}
	if w := rpc(t, s, "resources/subscribe", map[string]string{}); w.Error == nil {
		t.Fatal("subscribe without uri accepted")
	}

	if err := s.RegisterResource(ResourceSpec{}, nil); err == nil {
		t.Fatal("empty resource accepted")
	}
	if err := s.RegisterResourceTemplate(ResourceTemplate{URITemplate: "app://{a}{b}"}, func(context.Context, string, map[string]string) ([]ResourceContents, error) { return nil, nil }); err == nil {
		t.Fatal("adjacent variables accepted")
	}
}

func TestURITemplate(t *testing.T) {
	t.Parallel()
	bad := []string{"", "app://{", "app://}", "app://{}", "app://{a/b}", "app://{a}{b}", "x}{a}"}
	for _, raw := range bad {
		if _, err := compileTemplate(raw); err == nil {
			t.Errorf("compileTemplate(%q) succeeded", raw)
		}
	}
	tests := []struct {
		tmpl, uri string
		want      map[string]string
	}{
		{"app://runs/{id}", "app://runs/42", map[string]string{"id": "42"}},
		{"app://runs/{id}", "app://runs/", nil},
		{"app://runs/{id}", "app://runs/4/2", nil},
		{"app://runs/{id}/summary", "app://runs/7/summary", map[string]string{"id": "7"}},
		{"app://runs/{id}/summary", "app://runs/7/summaryX", nil},
		{"app://static", "app://static", map[string]string{}},
		{"app://static", "app://other", nil},
		{"{scheme}://x", "file://x", map[string]string{"scheme": "file"}},
	}
	for _, tt := range tests {
		tmpl, err := compileTemplate(tt.tmpl)
		if err != nil {
			t.Fatalf("compile %q: %v", tt.tmpl, err)
		}
		got, ok := tmpl.match(tt.uri)
		if ok != (tt.want != nil) {
			t.Errorf("match(%q, %q) ok = %v", tt.tmpl, tt.uri, ok)
			continue
		}
		for k, v := range tt.want {
			if got[k] != v {
				t.Errorf("match(%q, %q)[%s] = %q, want %q", tt.tmpl, tt.uri, k, got[k], v)
			}
		}
	}
}

func TestCustomMethods(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	var noted atomic.Bool
	if err := s.RegisterMethod("app/echo", func(_ context.Context, p json.RawMessage) (any, error) {
		return json.RawMessage(p), nil
	}); err != nil {
		t.Fatal(err)
	}
	_ = s.RegisterMethod("app/nil", func(context.Context, json.RawMessage) (any, error) { return nil, nil })
	_ = s.RegisterMethod("app/fail", func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("nope") })
	_ = s.RegisterMethod("notifications/app", func(context.Context, json.RawMessage) (any, error) {
		noted.Store(true)
		return nil, nil
	})
	if err := s.RegisterMethod("tools/call", func(context.Context, json.RawMessage) (any, error) { return nil, nil }); err == nil {
		t.Fatal("built-in override accepted")
	}
	if err := s.RegisterMethod("", nil); err == nil {
		t.Fatal("empty method accepted")
	}

	if w := rpc(t, s, "app/echo", map[string]int{"n": 1}); string(w.Result) != `{"n":1}` {
		t.Fatalf("echo = %s", w.Result)
	}
	if w := rpc(t, s, "app/nil", nil); string(w.Result) != "{}" {
		t.Fatalf("nil = %s", w.Result)
	}
	if w := rpc(t, s, "app/fail", nil); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("fail = %+v", w)
	}
	if w := rpc(t, s, "app/missing", nil); w.Error == nil || w.Error.Code != CodeMethodNotFound {
		t.Fatalf("missing = %+v", w)
	}
	notify(s, context.Background(), "notifications/app", nil)
	if !noted.Load() {
		t.Fatal("custom notification handler not invoked")
	}
}

func TestHandleRaw(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	if w := decodeResp(t, s.HandleRaw(context.Background(), []byte(`{nope`))); w.Error == nil || w.Error.Code != CodeParseError {
		t.Fatalf("parse error = %+v", w)
	}
	if w := decodeResp(t, s.HandleRaw(context.Background(), []byte(`{"jsonrpc":"2.0","id":"x","method":"ping"}`))); w.Error != nil || string(w.ID) != `"x"` {
		t.Fatalf("ping = %+v", w)
	}
	if resp := s.HandleRaw(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); resp != nil {
		t.Fatalf("notification produced response %+v", resp)
	}
}

func TestConcurrentDispatch(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	if err := s.RegisterTool(ToolSpec{Name: "inc"}, func(context.Context, json.RawMessage) (any, error) {
		return 1, nil
	}, Cacheable()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := WithSessionID(context.Background(), "s")
			params, _ := json.Marshal(map[string]any{"name": "inc", "arguments": map[string]int{"i": i % 4}})
			s.Dispatch(ctx, &Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
			s.Dispatch(ctx, &Request{JSONRPC: "2.0", ID: json.RawMessage("2"), Method: "tools/list"})
		}()
	}
	wg.Wait()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.inFlight) != 0 {
		t.Fatalf("in-flight entries leaked: %d", len(s.inFlight))
	}
}
