package mcpcore

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"
)

func TestHandlerPanicsRecoveredAcrossResourcesPromptsAndMethods(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})

	if err := s.RegisterResource(ResourceSpec{URI: "app://panic"}, func(context.Context, string) ([]ResourceContents, error) {
		panic("resource boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterResourceTemplate(ResourceTemplate{URITemplate: "app://tmpl/{id}"}, func(context.Context, string, map[string]string) ([]ResourceContents, error) {
		panic("template boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterPrompt(PromptSpec{Name: "panic_prompt"}, func(context.Context, map[string]string) (*PromptResult, error) {
		panic("prompt boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterMethod("app/panic", func(context.Context, json.RawMessage) (any, error) {
		panic("method boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterMethod("notifications/panic", func(context.Context, json.RawMessage) (any, error) {
		panic("notif boom")
	}); err != nil {
		t.Fatal(err)
	}

	if w := rpc(t, s, "resources/read", map[string]string{"uri": "app://panic"}); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("expected CodeInternalError on resource panic, got %+v", w)
	}
	if w := rpc(t, s, "resources/read", map[string]string{"uri": "app://tmpl/42"}); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("expected CodeInternalError on template panic, got %+v", w)
	}
	if w := rpc(t, s, "prompts/get", map[string]any{"name": "panic_prompt"}); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("expected CodeInternalError on prompt panic, got %+v", w)
	}
	if w := rpc(t, s, "app/panic", nil); w.Error == nil || w.Error.Code != CodeInternalError {
		t.Fatalf("expected CodeInternalError on method panic, got %+v", w)
	}
	// Notification panic must not crash caller.
	notify(s, context.Background(), "notifications/panic", nil)
}

func TestCheckFiniteDetectsNonFiniteInTypedStructsAndCycles(t *testing.T) {
	t.Parallel()
	type aeroOut struct {
		CL      float64   `json:"cl"`
		Moments [2]float64 `json:"moments"`
		hidden  float64
	}
	type cyclicNode struct {
		Val  float64
		Next *cyclicNode
	}

	s := NewServer(ServerConfig{})
	if err := s.RegisterTool(ToolSpec{Name: "struct_nan"}, func(context.Context, json.RawMessage) (any, error) {
		return aeroOut{CL: math.NaN(), Moments: [2]float64{1, 2}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterTool(ToolSpec{Name: "array_inf"}, func(context.Context, json.RawMessage) (any, error) {
		return &aeroOut{CL: 0.5, Moments: [2]float64{0, math.Inf(1)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterTool(ToolSpec{Name: "unexported_nan_ok"}, func(context.Context, json.RawMessage) (any, error) {
		return aeroOut{CL: 0.8, Moments: [2]float64{0.1, 0.2}, hidden: math.NaN()}, nil
	}); err != nil {
		t.Fatal(err)
	}

	if got := errorCode(t, callTool(t, s, "struct_nan", nil)); got != ErrSolverNonFinite {
		t.Fatalf("struct_nan error code = %q, want %q", got, ErrSolverNonFinite)
	}
	if got := errorCode(t, callTool(t, s, "array_inf", nil)); got != ErrSolverNonFinite {
		t.Fatalf("array_inf error code = %q, want %q", got, ErrSolverNonFinite)
	}
	if res := callTool(t, s, "unexported_nan_ok", nil); res.IsError {
		t.Fatalf("unexported NaN should be ignored like json.Marshal: %+v", res)
	}

	// Cyclic pointer graph must terminate without infinite recursion.
	n1 := &cyclicNode{Val: 1.0}
	n2 := &cyclicNode{Val: 2.0, Next: n1}
	n1.Next = n2
	if err := CheckFinite(n1); err != nil {
		t.Fatalf("expected finite cycle to pass CheckFinite, got %v", err)
	}
	n2.Val = math.Inf(-1)
	if err := CheckFinite(n1); err == nil {
		t.Fatal("expected non-finite value in cyclic pointer graph to fail CheckFinite")
	}
}

func TestCacheableToolIsolatesReturnedContentSlice(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	if err := s.RegisterTool(ToolSpec{Name: "cached"}, func(context.Context, json.RawMessage) (any, error) {
		return map[string]string{"v": "clean"}, nil
	}, Cacheable()); err != nil {
		t.Fatal(err)
	}
	resp1 := s.Dispatch(context.Background(), &Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"cached"}`),
	})
	res1 := resp1.Result.(*CallToolResult)
	res1.Content[0].Text = "corrupted"

	res2 := callTool(t, s, "cached", nil)
	if res2.Content[0].Text != `{"v":"clean"}` {
		t.Fatalf("cached result was mutated by caller: got %q", res2.Content[0].Text)
	}
}

func TestHTTPSessionTTLEnforcedWithoutNewInitialize(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{SessionTTL: 10 * time.Millisecond})
	sess := f.initialize(nil)
	time.Sleep(25 * time.Millisecond)

	// Without sending any new initialize request, an expired session must be rejected on POST and GET.
	hdr := map[string]string{"Mcp-Session-Id": sess}
	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"ping"}`, hdr); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on expired session POST, got %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodGet, ``, hdr); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on expired session GET SSE, got %d", resp.StatusCode)
	}
}

func TestJobManagerListPreservesSubmissionOrderPastSixDigits(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{MaxRetainedJobs: 8})
	jm.seq.Store(999_998)

	var submitted []string
	for range 3 {
		rec, err := jm.Submit(context.Background(), "t", 0, func(context.Context) (*CallToolResult, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		waitJob(t, jm, rec.JobID)
		submitted = append(submitted, rec.JobID)
	}
	listed := jm.List()
	if len(listed) != 3 {
		t.Fatalf("len(List) = %d, want 3", len(listed))
	}
	for i := range submitted {
		if listed[i].JobID != submitted[i] {
			t.Fatalf("List[%d] = %q, want submission order %q (all=%v)", i, listed[i].JobID, submitted[i], submitted)
		}
	}
}
