package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSandboxScriptAndCallArgSizeLimits(t *testing.T) {
	bigScript := "const x = '" + strings.Repeat("a", 128*1024) + "'; x.length;"
	if _, err := EvalSearch(context.Background(), map[string]any{"tools": []string{}}, bigScript); !errors.Is(err, ErrScriptTooLarge) {
		t.Fatalf("oversized EvalSearch script: got %v, want ErrScriptTooLarge", err)
	}

	called := false
	callFn := func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		called = true
		return map[string]any{"ok": true}, nil
	}
	bigArgScript := `app.call("demo.op", { payload: "x".repeat(128 * 1024) })`
	if _, err := EvalExecute(context.Background(), callFn, bigArgScript); err == nil {
		t.Fatal("oversized app.call arg must fail")
	}
	if called {
		t.Fatal("callFn must not be invoked when app.call arg exceeds MaxCallArgBytes")
	}
}

func FuzzSandboxEvalSearchAndExecute(f *testing.F) {
	f.Add(`spec.tools.length`)
	f.Add(`app.call("noop", { a: 1 })`)
	f.Add(`while(true){}`)

	lim := Limits{
		Timeout:         20 * time.Millisecond,
		MaxCalls:        4,
		MaxOutputBytes:  4096,
		MaxLogBytes:     1024,
		MaxLogLines:     16,
		MaxScriptBytes:  4096,
		MaxCallArgBytes: 4096,
	}
	noopCall := func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	}
	f.Fuzz(func(t *testing.T, code string) {
		_, _ = EvalSearch(context.Background(), map[string]any{"tools": []string{"noop"}}, code, lim)
		_, _ = EvalExecute(context.Background(), noopCall, code, lim)
	})
}
