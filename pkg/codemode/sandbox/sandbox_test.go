package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func sampleSpec() map[string]any {
	return map[string]any{
		"binary":     "demo-cli",
		"tool_count": 2,
		"categories": []string{"math", "mesh"},
		"tools": []map[string]any{
			{
				"name":      "math.add",
				"category":  "math",
				"read_only": true,
				"input_schema": map[string]any{
					"type": "object",
				},
			},
			{
				"name":      "mesh.export",
				"category":  "mesh",
				"read_only": false,
				"input_schema": map[string]any{
					"type": "object",
				},
			},
		},
	}
}

func TestDefaultLimits(t *testing.T) {
	lim := DefaultLimits()
	if lim.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %v, want 5s", lim.Timeout)
	}
	if lim.MaxCalls != 32 {
		t.Fatalf("MaxCalls = %d, want 32", lim.MaxCalls)
	}
	if lim.MaxOutputBytes != 64*1024 {
		t.Fatalf("MaxOutputBytes = %d, want 65536", lim.MaxOutputBytes)
	}
	if lim.MaxLogBytes != 16*1024 {
		t.Fatalf("MaxLogBytes = %d, want 16384", lim.MaxLogBytes)
	}
	if lim.MaxLogLines != 128 {
		t.Fatalf("MaxLogLines = %d, want 128", lim.MaxLogLines)
	}
}

func TestEvalSearchCodeForms(t *testing.T) {
	spec := sampleSpec()
	cases := []struct {
		name string
		code string
		want string
	}{
		{
			name: "arrow_function",
			code: `() => tools.map(t => t.name)`,
			want: `["math.add","mesh.export"]`,
		},
		{
			name: "anonymous_function",
			code: `function() { return spec.binary + ":" + tools.length; }`,
			want: `"demo-cli:2"`,
		},
		{
			name: "expression",
			code: `tools.filter(t => t.read_only).length`,
			want: `1`,
		},
		{
			name: "object_literal",
			code: `{ count: tools.length, first: tools[0].name }`,
			want: `{"count":2,"first":"math.add"}`,
		},
		{
			name: "iife",
			code: `(() => tools[1].category)()`,
			want: `"mesh"`,
		},
		{
			name: "multi_statement",
			code: `const names = tools.map(t => t.name); names.reverse(); names;`,
			want: `["mesh.export","math.add"]`,
		},
		{
			name: "async_arrow",
			code: `async () => tools.length + 10`,
			want: `12`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := EvalSearch(context.Background(), spec, tc.code)
			if err != nil {
				t.Fatalf("EvalSearch failed: %v", err)
			}
			if string(res.RawJSON) != tc.want {
				t.Fatalf("RawJSON = %s, want %s", string(res.RawJSON), tc.want)
			}
		})
	}
}

func TestEvalSearchIsolationAndImmutability(t *testing.T) {
	spec := sampleSpec()

	// Verify host globals are absent and mutation attempts fail silently in sloppy mode.
	code := `() => {
		spec.binary = "mutated";
		spec.tools[0].name = "hacked";
		spec.tools[0].input_schema.type = "array";
		let pushFailed = false;
		try { tools.push({ name: "injected" }); } catch (e) { pushFailed = true; }
		return {
			binary: spec.binary,
			first: tools[0].name,
			schemaType: tools[0].input_schema.type,
			pushFailed: pushFailed,
			noApp: typeof app === "undefined",
			noProcess: typeof process === "undefined",
			noRequire: typeof require === "undefined",
			noFetch: typeof fetch === "undefined",
			noFS: typeof fs === "undefined",
			noEnv: typeof env === "undefined",
			noGlobal: typeof global === "undefined"
		};
	}`

	res, err := EvalSearch(context.Background(), spec, code)
	if err != nil {
		t.Fatalf("EvalSearch failed: %v", err)
	}
	got, ok := res.Value.(map[string]any)
	if !ok {
		t.Fatalf("Value type = %T, want map[string]any", res.Value)
	}
	if got["binary"] != "demo-cli" || got["first"] != "math.add" || got["schemaType"] != "object" {
		t.Fatalf("frozen spec was mutated in VM: %+v", got)
	}
	for _, k := range []string{"pushFailed", "noApp", "noProcess", "noRequire", "noFetch", "noFS", "noEnv", "noGlobal"} {
		if got[k] != true {
			t.Fatalf("isolation check %q = %v, want true", k, got[k])
		}
	}

	// Host Go data must remain untouched.
	if spec["binary"] != "demo-cli" {
		t.Fatalf("host spec mutated: %v", spec["binary"])
	}
	toolsSlice := spec["tools"].([]map[string]any)
	if len(toolsSlice) != 2 || toolsSlice[0]["name"] != "math.add" {
		t.Fatalf("host tools slice mutated: %+v", toolsSlice)
	}

	// Strict mode mutation must throw ErrScriptError.
	_, err = EvalSearch(context.Background(), spec, `() => { "use strict"; tools[0].name = "bad"; }`)
	if !errors.Is(err, ErrScriptError) {
		t.Fatalf("strict mutation err = %v, want ErrScriptError", err)
	}
}

func TestEvalExecuteChainedCallsAndIsolation(t *testing.T) {
	hostPayload := map[string]any{"sum": 5, "nested": map[string]any{"tag": "orig"}}
	var seenArgs []string

	callFn := func(_ context.Context, name string, args json.RawMessage) (any, error) {
		seenArgs = append(seenArgs, name+":"+string(args))
		switch name {
		case "math.add":
			return hostPayload, nil
		case "math.double":
			var in struct {
				Val int `json:"val"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, err
			}
			return map[string]any{"result": in.Val * 2}, nil
		default:
			return nil, fmt.Errorf("unknown tool %s", name)
		}
	}

	code := `() => {
		const a = app.call("math.add");
		a.nested.tag = "mutated_in_js";
		const b = app.call("math.double", { val: a.sum });
		app.extra = "nope";
		return {
			result: b.result,
			appFrozen: Object.isFrozen(app),
			extraUndef: typeof app.extra === "undefined",
			noSpec: typeof spec === "undefined",
			noTools: typeof tools === "undefined"
		};
	}`

	res, err := EvalExecute(context.Background(), callFn, code)
	if err != nil {
		t.Fatalf("EvalExecute failed: %v", err)
	}
	if res.CallCount != 2 {
		t.Fatalf("CallCount = %d, want 2", res.CallCount)
	}
	if len(seenArgs) != 2 || seenArgs[0] != "math.add:{}" {
		t.Fatalf("seenArgs = %v, want default {} on first call", seenArgs)
	}
	// Host map must not be mutated by JS changes to returned object.
	if hostPayload["nested"].(map[string]any)["tag"] != "orig" {
		t.Fatalf("host return payload was mutated: %+v", hostPayload)
	}
	got := res.Value.(map[string]any)
	if got["result"] != float64(10) || got["appFrozen"] != true || got["extraUndef"] != true || got["noSpec"] != true || got["noTools"] != true {
		t.Fatalf("unexpected execute result: %+v", got)
	}
}

func TestEvalExecuteCallFnErrorThrowsJSError(t *testing.T) {
	callFn := func(_ context.Context, name string, _ json.RawMessage) (any, error) {
		return nil, errors.New("permission denied")
	}

	// Catchable inside JS.
	res, err := EvalExecute(context.Background(), callFn, `() => {
		try {
			app.call("tool.fail", {});
			return "unreachable";
		} catch (e) {
			return String(e);
		}
	}`)
	if err != nil {
		t.Fatalf("expected JS catch to succeed, got err: %v", err)
	}
	if !strings.Contains(fmt.Sprint(res.Value), "permission denied") {
		t.Fatalf("caught error = %v, want permission denied", res.Value)
	}

	// Uncaught returns ErrScriptError.
	_, err = EvalExecute(context.Background(), callFn, `() => app.call("tool.fail", {})`)
	if !errors.Is(err, ErrScriptError) {
		t.Fatalf("uncaught error = %v, want ErrScriptError", err)
	}
}

func TestEvalExecuteCallLimitStrict(t *testing.T) {
	var hostCalls atomic.Int32
	callFn := func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		n := hostCalls.Add(1)
		return map[string]any{"n": n}, nil
	}

	// Even wrapped in try/catch, exceeding MaxCalls must abort and not invoke callFn again.
	code := `() => {
		for (let i = 0; i < 10; i++) {
			try {
				app.call("ping.one", { i });
			} catch (e) {
				return "bypassed";
			}
		}
		return "done";
	}`

	_, err := EvalExecute(context.Background(), callFn, code, Limits{MaxCalls: 3})
	if !errors.Is(err, ErrCallLimit) {
		t.Fatalf("err = %v, want ErrCallLimit", err)
	}
	if got := hostCalls.Load(); got != 3 {
		t.Fatalf("hostCalls = %d, want 3 (must reject BEFORE 4th callFn)", got)
	}
}

func TestEvalTimeoutAndZeroGoroutineLeaks(t *testing.T) {
	// Stabilize baseline goroutine count.
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	before := runtime.NumGoroutine()

	for i := 0; i < 12; i++ {
		_, err := EvalSearch(context.Background(), sampleSpec(), `() => { while (true) {} }`, Limits{
			Timeout: 25 * time.Millisecond,
		})
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("iter %d: err = %v, want ErrTimeout", i, err)
		}
	}

	// Verify context cancellation inside a slow callFn also yields ErrTimeout.
	slowCall := func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, err := EvalExecute(context.Background(), slowCall, `() => {
		try { app.call("slow.op", {}); } catch (e) { return "swallowed"; }
	}`, Limits{Timeout: 25 * time.Millisecond})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("slow callFn err = %v, want ErrTimeout", err)
	}

	// Pre-canceled context must fail immediately with ErrTimeout.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = EvalSearch(canceledCtx, sampleSpec(), `() => 1`)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("canceled ctx err = %v, want ErrTimeout", err)
	}

	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutine leak detected: before=%d after=%d", before, after)
	}
}

func TestEvalOutputSizeLimit(t *testing.T) {
	// Default 64 KiB cap.
	_, err := EvalSearch(context.Background(), sampleSpec(), `() => "a".repeat(70000)`)
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("default 64KiB cap err = %v, want ErrOutputTooLarge", err)
	}

	// Custom smaller cap.
	_, err = EvalSearch(context.Background(), sampleSpec(), `() => ({ data: "x".repeat(200) })`, Limits{
		MaxOutputBytes: 64,
	})
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("custom cap err = %v, want ErrOutputTooLarge", err)
	}
}

func TestConsoleLogBounds(t *testing.T) {
	code := `() => {
		for (let i = 0; i < 20; i++) {
			console.log("line", i, { ok: true });
		}
		console.warn("ignored_after_cap");
		return "ok";
	}`

	res, err := EvalSearch(context.Background(), sampleSpec(), code, Limits{
		MaxLogLines: 5,
		MaxLogBytes: 1024,
	})
	if err != nil {
		t.Fatalf("EvalSearch failed: %v", err)
	}
	if len(res.Logs) != 5 {
		t.Fatalf("len(Logs) = %d, want 5", len(res.Logs))
	}

	// Byte cap with multi-byte UTF-8 characters must stay valid UTF-8.
	res2, err := EvalSearch(context.Background(), sampleSpec(), `() => {
		console.log("éééééééééé");
		return 1;
	}`, Limits{
		MaxLogLines: 10,
		MaxLogBytes: 7,
	})
	if err != nil {
		t.Fatalf("EvalSearch UTF-8 log test failed: %v", err)
	}
	if len(res2.Logs) != 1 || len(res2.Logs[0]) > 7 || !utf8.ValidString(res2.Logs[0]) {
		t.Fatalf("invalid truncated log: %q (len=%d)", res2.Logs[0], len(res2.Logs[0]))
	}
}

func TestPanicRecoveryAndIntrinsicTampering(t *testing.T) {
	// Empty script.
	if _, err := EvalSearch(context.Background(), sampleSpec(), "   "); !errors.Is(err, ErrScriptError) {
		t.Fatalf("empty script err = %v, want ErrScriptError", err)
	}

	// Infinite recursion must not crash Go runtime.
	if _, err := EvalSearch(context.Background(), sampleSpec(), `() => { function f() { return f(); } return f(); }`); !errors.Is(err, ErrScriptError) {
		t.Fatalf("stack overflow err = %v, want ErrScriptError", err)
	}

	// Host panic inside callFn is recovered as ErrScriptError.
	panicCall := func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		panic("boom")
	}
	if _, err := EvalExecute(context.Background(), panicCall, `() => app.call("x.y", {})`); !errors.Is(err, ErrScriptError) {
		t.Fatalf("panic recovery err = %v, want ErrScriptError", err)
	}

	// Overwriting JSON.stringify/JSON.parse in user code cannot break sandbox internals.
	echoCall := func(_ context.Context, _ string, args json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(args, &m)
		return m, nil
	}
	res, err := EvalExecute(context.Background(), echoCall, `() => {
		JSON.stringify = () => "hacked";
		JSON.parse = () => ({ hacked: true });
		return app.call("echo.test", { v: 42 });
	}`)
	if err != nil {
		t.Fatalf("intrinsic tamper test failed: %v", err)
	}
	if string(res.RawJSON) != `{"v":42}` {
		t.Fatalf("RawJSON = %s, want {\"v\":42}", string(res.RawJSON))
	}
}

func TestConcurrentSandboxEvaluations(t *testing.T) {
	spec := sampleSpec()
	callFn := func(_ context.Context, name string, args json.RawMessage) (any, error) {
		return map[string]any{"tool": name, "len": len(args)}, nil
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			res, err := EvalSearch(context.Background(), spec, `() => tools.length`)
			if err != nil || string(res.RawJSON) != "2" {
				t.Errorf("search goroutine %d failed: res=%+v err=%v", id, res, err)
			}
		}(i)
		go func(id int) {
			defer wg.Done()
			res, err := EvalExecute(context.Background(), callFn, `() => app.call("a.b", { x: 1 })`)
			if err != nil || res.CallCount != 1 {
				t.Errorf("execute goroutine %d failed: res=%+v err=%v", id, res, err)
			}
		}(i)
	}
	wg.Wait()
}
