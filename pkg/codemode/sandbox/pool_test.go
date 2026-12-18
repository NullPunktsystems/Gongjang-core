package sandbox

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestPooledSearchZeroCrossCallStateLeakage(t *testing.T) {
	spec := buildBenchSpec104()
	ctx := context.Background()

	// 1. Attempt global variable, prototype, intrinsic, symbol, and global-proto pollution.
	attackScripts := []string{
		`() => { globalThis.leakedGlobal = "secret"; return 1; }`,
		`() => { implicitGlobal = 42; return 2; }`,
		`() => { Object.defineProperty(globalThis, "sticky", { value: "stuck", configurable: false }); return 3; }`,
		`() => { Object.prototype.polluted = "yes"; return ({}).polluted || "clean"; }`,
		`() => { Array.prototype.hacked = 99; return [].hacked || "clean"; }`,
		`() => { String.prototype.evil = 1; return "".evil || "clean"; }`,
		`() => { Function.prototype.evil = 1; return (function(){}).evil || "clean"; }`,
		`() => { JSON.stringify = () => "hacked"; JSON.parse = () => ({}); return JSON.stringify({ ok: true }); }`,
		`() => { delete Array; delete Math; return typeof Array + ":" + typeof Math; }`,
		`() => { globalThis[Symbol.for("secret_sym")] = "leaked_sym"; return 4; }`,
		`() => { try { Object.setPrototypeOf(globalThis, { pwn: 1 }); } catch (e) {} return 5; }`,
		`() => { console.log("secret-log-from-attacker"); return 6; }`,
	}

	for i, script := range attackScripts {
		_, _ = EvalSearch(ctx, spec, script)

		// Immediately verify the next call sees a pristine, unpolluted environment.
		verifyCode := `() => ({
			noLeakedGlobal: typeof globalThis.leakedGlobal === "undefined",
			noImplicitGlobal: typeof implicitGlobal === "undefined",
			noSticky: typeof globalThis.sticky === "undefined",
			noObjProto: !("polluted" in ({})) && !("polluted" in Object.prototype),
			noArrProto: !("hacked" in []) && !("hacked" in Array.prototype),
			noStrProto: !("evil" in String.prototype) && typeof "".evil === "undefined",
			noFnProto: !("evil" in (function(){})) && !("evil" in Function.prototype),
			jsonIntact: JSON.stringify({ a: 1 }) === '{"a":1}',
			arrayIntact: typeof Array === "function",
			mathIntact: typeof Math === "object",
			noSymLeak: typeof globalThis[Symbol.for("secret_sym")] === "undefined",
			noGlobalProtoPwn: typeof globalThis.pwn === "undefined",
			toolCount: tools.length
		})`
		res, err := EvalSearch(ctx, spec, verifyCode)
		if err != nil {
			t.Fatalf("after attack %d: verify EvalSearch failed: %v", i, err)
		}
		if len(res.Logs) != 0 {
			t.Fatalf("after attack %d: leaked logs = %v, want empty", i, res.Logs)
		}
		got, ok := res.Value.(map[string]any)
		if !ok {
			t.Fatalf("after attack %d: unexpected result type %T", i, res.Value)
		}
		for k, v := range got {
			if k == "toolCount" {
				if v != float64(104) {
					t.Fatalf("after attack %d: toolCount = %v, want 104", i, v)
				}
				continue
			}
			if v != true {
				t.Fatalf("after attack %d: invariant %q = %v, want true", i, k, v)
			}
		}
	}
}

func TestPooledSearchMultiStatementLexicalRepeat(t *testing.T) {
	spec := sampleSpec()
	ctx := context.Background()
	code := `const names = tools.map(t => t.name); let n = names.length; n;`

	for i := range 5 {
		res, err := EvalSearch(ctx, spec, code)
		if err != nil {
			t.Fatalf("iter %d: multi-statement lexical script failed: %v", i, err)
		}
		if string(res.RawJSON) != "2" {
			t.Fatalf("iter %d: got %s, want 2", i, string(res.RawJSON))
		}
	}
}

func TestPooledSearchConcurrentStressAndNoGoroutineLeaks(t *testing.T) {
	spec := buildBenchSpec104()
	ctx := context.Background()

	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	before := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for g := range 12 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 20 {
				switch (id + i) % 5 {
				case 0:
					res, err := EvalSearch(ctx, spec, `() => tools.filter(t => t.category === "aero").length`)
					if err != nil || string(res.RawJSON) != "11" {
						t.Errorf("g%d/%d clean query failed: res=%+v err=%v", id, i, res, err)
					}
				case 1:
					_, _ = EvalSearch(ctx, spec, `() => { globalThis.tmp = 1; Object.prototype.x = 1; return 1; }`)
				case 2:
					res, err := EvalSearch(ctx, spec, `() => typeof globalThis.tmp === "undefined" && !("x" in ({}))`)
					if err != nil || string(res.RawJSON) != "true" {
						t.Errorf("g%d/%d isolation check failed: res=%+v err=%v", id, i, res, err)
					}
				case 3:
					_, err := EvalSearch(ctx, spec, `() => { while (true) {} }`, Limits{Timeout: 10 * time.Millisecond})
					if !errors.Is(err, ErrTimeout) {
						t.Errorf("g%d/%d timeout check got %v, want ErrTimeout", id, i, err)
					}
				case 4:
					res, err := EvalSearch(ctx, spec, `() => { console.log("hi"); return tools[0].name; }`)
					if err != nil || len(res.Logs) != 1 || res.Logs[0] != "hi" {
						t.Errorf("g%d/%d log isolation failed: res=%+v err=%v", id, i, res, err)
					}
				}
			}
		}(g)
	}
	wg.Wait()

	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutine leak after concurrent pooled search stress: before=%d after=%d", before, after)
	}
}

func TestCVE_SWARM_2026_001_GlobalThisAndIteratorPrototypeIsolation(t *testing.T) {
	spec := buildBenchSpec104()
	ctx := context.Background()

	attacks := []struct {
		name string
		code string
	}{
		{
			name: "globalThis_reassignment",
			code: `() => { globalThis = { leaked: "from-call-1" }; return 1; }`,
		},
		{
			name: "array_iterator_proto",
			code: `() => { Object.getPrototypeOf([][Symbol.iterator]()).leaked = "arr-iter"; return 2; }`,
		},
		{
			name: "base_iterator_proto",
			code: `() => {
				const arrIterProto = Object.getPrototypeOf([][Symbol.iterator]());
				Object.getPrototypeOf(arrIterProto).leakedBase = "base-iter";
				return 3;
			}`,
		},
		{
			name: "string_iterator_proto",
			code: `() => { Object.getPrototypeOf(""[Symbol.iterator]()).leaked = "str-iter"; return 4; }`,
		},
		{
			name: "map_iterator_proto",
			code: `() => { Object.getPrototypeOf((new Map())[Symbol.iterator]()).leaked = "map-iter"; return 5; }`,
		},
		{
			name: "set_iterator_proto",
			code: `() => { Object.getPrototypeOf((new Set())[Symbol.iterator]()).leaked = "set-iter"; return 6; }`,
		},
		{
			name: "regexp_string_iterator_proto",
			code: `() => { Object.getPrototypeOf("a".matchAll(/a/g)).leaked = "re-iter"; return 7; }`,
		},
		{
			name: "generator_proto",
			code: `() => { Object.getPrototypeOf((function*(){})()).leaked = "gen-iter"; return 8; }`,
		},
		{
			name: "typed_array_proto",
			code: `() => { Object.getPrototypeOf(Int8Array).leaked = "ta-ctor"; Object.getPrototypeOf(Int8Array.prototype).leaked = "ta-proto"; return 9; }`,
		},
	}

	verifyCode := `() => {
		const arrIterProto = Object.getPrototypeOf([][Symbol.iterator]());
		const baseIterProto = Object.getPrototypeOf(arrIterProto);
		const strIterProto = Object.getPrototypeOf(""[Symbol.iterator]());
		const mapIterProto = Object.getPrototypeOf((new Map())[Symbol.iterator]());
		const setIterProto = Object.getPrototypeOf((new Set())[Symbol.iterator]());
		const reIterProto = Object.getPrototypeOf("a".matchAll(/a/g));
		const genProto = Object.getPrototypeOf((function*(){})());
		return {
			globalThisIntact: typeof globalThis === "object" && globalThis !== null && typeof globalThis.leaked === "undefined" && Array.isArray(globalThis.tools),
			noArrIterLeak: !("leaked" in arrIterProto),
			noBaseIterLeak: !("leakedBase" in baseIterProto),
			noStrIterLeak: !("leaked" in strIterProto),
			noMapIterLeak: !("leaked" in mapIterProto),
			noSetIterLeak: !("leaked" in setIterProto),
			noReIterLeak: !("leaked" in reIterProto),
			noGenLeak: !("leaked" in genProto),
			noTypedArrLeak: !("leaked" in Object.getPrototypeOf(Int8Array)) && !("leaked" in Object.getPrototypeOf(Int8Array.prototype)),
			toolCount: tools.length
		};
	}`

	for _, atk := range attacks {
		_, _ = EvalSearch(ctx, spec, atk.code)
		res, err := EvalSearch(ctx, spec, verifyCode)
		if err != nil {
			t.Fatalf("after %s: verify failed: %v", atk.name, err)
		}
		got, ok := res.Value.(map[string]any)
		if !ok {
			t.Fatalf("after %s: unexpected result type %T", atk.name, res.Value)
		}
		for k, v := range got {
			if k == "toolCount" {
				if v != float64(104) {
					t.Fatalf("after %s: toolCount = %v, want 104", atk.name, v)
				}
				continue
			}
			if v != true {
				t.Fatalf("after %s: invariant %q = %v, want true", atk.name, k, v)
			}
		}
	}
}
