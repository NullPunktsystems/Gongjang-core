package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
)

// CallFunc invokes a registered host tool from inside EvalExecute.
type CallFunc func(ctx context.Context, name string, args json.RawMessage) (any, error)

// Result captures the JSON-normalized return value and execution telemetry.
type Result struct {
	Value      any             `json:"value"`
	RawJSON    json.RawMessage `json:"-"`
	Logs       []string        `json:"logs,omitempty"`
	CallCount  int             `json:"call_count"`
	DurationMs int64           `json:"duration_ms"`
}

type vmIntrinsics struct {
	jsonParse     goja.Callable
	jsonStringify goja.Callable
	objectFreeze  goja.Callable
}

// PreparedSpec is an immutable, pre-marshaled search specification bound directly
// to its pooled VM entry so repeated EvalSearch calls skip JSON marshaling,
// SHA-256 hashing, and pool map lookups.
type PreparedSpec struct {
	entry *specPoolEntry
}

// NewPreparedSpec marshals spec once and binds it to an isolated search VM pool.
func NewPreparedSpec(spec any) (*PreparedSpec, error) {
	var rawSpec []byte
	var err error
	if rm, ok := spec.(json.RawMessage); ok && len(rm) > 0 && json.Valid(rm) {
		rawSpec = rm
	} else {
		rawSpec, err = json.Marshal(spec)
		if err != nil {
			return nil, fmt.Errorf("%w: marshal spec: %v", ErrScriptError, err)
		}
	}
	return &PreparedSpec{entry: getOrCreateSpecPool(rawSpec)}, nil
}

// EvalSearch runs JS code in an isolated VM with deep-cloned, recursively
// frozen `spec` and `tools` globals and no `app` global. VMs with frozen
// intrinsics and spec are pooled per spec digest and strictly scrubbed/verified
// between calls with zero cross-call state leakage.
func EvalSearch(ctx context.Context, spec any, code string, limits ...Limits) (res *Result, retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
	}

	lim := resolveLimits(limits...)
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty script", ErrScriptError)
	}
	if lim.MaxScriptBytes > 0 && len(trimmed) > lim.MaxScriptBytes {
		return nil, fmt.Errorf("%w: %d > %d bytes", ErrScriptTooLarge, len(trimmed), lim.MaxScriptBytes)
	}

	cs, err := compileScriptCached(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}

	var entry *specPoolEntry
	if ps, ok := spec.(*PreparedSpec); ok && ps != nil && ps.entry != nil {
		entry = ps.entry
	} else {
		var rawSpec []byte
		if rm, ok := spec.(json.RawMessage); ok && len(rm) > 0 && json.Valid(rm) {
			rawSpec = rm
		} else {
			rawSpec, err = json.Marshal(spec)
			if err != nil {
				return nil, fmt.Errorf("%w: marshal spec: %v", ErrScriptError, err)
			}
		}
		entry = getOrCreateSpecPool(rawSpec)
	}

	start := time.Now()
	pvm, err := entry.acquire()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}

	logs := newLogBuffer(lim.MaxLogBytes, lim.MaxLogLines)
	pvm.curLogs = logs

	evalCtx, cancel := context.WithTimeout(ctx, lim.Timeout)
	done := make(chan struct{})
	var interrupted atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-done:
			return
		case <-evalCtx.Done():
			interrupted.Store(true)
			pvm.vm.Interrupt(ErrTimeout)
		}
	}()

	panicked := false
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			res = nil
			retErr = fmt.Errorf("%w: panic: %v", ErrScriptError, r)
		}
		// Always stop and join the timeout watchdog before inspecting or
		// returning the VM to the pool so no concurrent Interrupt can race.
		close(done)
		cancel()
		wg.Wait()

		reusable := cs.isExpr && !panicked && retErr == nil && !interrupted.Load()
		entry.release(pvm, reusable)
	}()

	val, err := pvm.vm.RunProgram(cs.prog)
	if err != nil {
		return nil, classifyEvalError(err, evalCtx, false)
	}

	if fn, ok := goja.AssertFunction(val); ok {
		val, err = fn(goja.Undefined())
		if err != nil {
			return nil, classifyEvalError(err, evalCtx, false)
		}
	}

	val, err = unwrapPromise(val)
	if err != nil {
		return nil, classifyEvalError(err, evalCtx, false)
	}

	rawJSON, goVal, err := serializeResult(pvm.vm, pvm.intr, val, lim.MaxOutputBytes)
	if err != nil {
		return nil, err
	}

	return &Result{
		Value:      goVal,
		RawJSON:    rawJSON,
		Logs:       logs.snapshot(),
		CallCount:  0,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// EvalExecute runs JS code in a fresh, isolated VM with a frozen `app.call`
// binding and strict call-count, timeout, log, and output-size enforcement.
func EvalExecute(ctx context.Context, callFn CallFunc, code string, limits ...Limits) (*Result, error) {
	lim := resolveLimits(limits...)
	return evalInVM(ctx, code, lim, func(vm *goja.Runtime, intr vmIntrinsics, evalCtx context.Context, callCount *int, callLimitHit *bool) error {
		return injectFrozenApp(vm, intr, evalCtx, lim, callFn, callCount, callLimitHit)
	})
}

type vmSetupFunc func(vm *goja.Runtime, intr vmIntrinsics, evalCtx context.Context, callCount *int, callLimitHit *bool) error

func evalInVM(ctx context.Context, code string, lim Limits, setup vmSetupFunc) (res *Result, retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
	}

	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty script", ErrScriptError)
	}
	if lim.MaxScriptBytes > 0 && len(trimmed) > lim.MaxScriptBytes {
		return nil, fmt.Errorf("%w: %d > %d bytes", ErrScriptTooLarge, len(trimmed), lim.MaxScriptBytes)
	}

	cs, err := compileScriptCached(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}
	prog := cs.prog

	start := time.Now()
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStackSize)

	intr, err := captureIntrinsics(vm)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}

	logs := newLogBuffer(lim.MaxLogBytes, lim.MaxLogLines)
	if err := injectConsole(vm, intr, logs); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}

	evalCtx, cancel := context.WithTimeout(ctx, lim.Timeout)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-done:
			return
		case <-evalCtx.Done():
			vm.Interrupt(ErrTimeout)
		}
	}()
	defer func() {
		close(done)
		cancel()
		wg.Wait()
	}()

	var callCount int
	var callLimitHit bool

	defer func() {
		if r := recover(); r != nil {
			res = nil
			retErr = fmt.Errorf("%w: panic: %v", ErrScriptError, r)
		}
	}()

	if err := setup(vm, intr, evalCtx, &callCount, &callLimitHit); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScriptError, err)
	}

	val, err := vm.RunProgram(prog)
	if err != nil {
		return nil, classifyEvalError(err, evalCtx, callLimitHit)
	}

	if fn, ok := goja.AssertFunction(val); ok {
		val, err = fn(goja.Undefined())
		if err != nil {
			return nil, classifyEvalError(err, evalCtx, callLimitHit)
		}
	}

	val, err = unwrapPromise(val)
	if err != nil {
		return nil, classifyEvalError(err, evalCtx, callLimitHit)
	}

	rawJSON, goVal, err := serializeResult(vm, intr, val, lim.MaxOutputBytes)
	if err != nil {
		return nil, err
	}

	return &Result{
		Value:      goVal,
		RawJSON:    rawJSON,
		Logs:       logs.snapshot(),
		CallCount:  callCount,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func captureIntrinsics(vm *goja.Runtime) (vmIntrinsics, error) {
	jsonObj := vm.Get("JSON").ToObject(vm)
	parseFn, ok := goja.AssertFunction(jsonObj.Get("parse"))
	if !ok {
		return vmIntrinsics{}, errors.New("missing JSON.parse")
	}
	stringifyFn, ok := goja.AssertFunction(jsonObj.Get("stringify"))
	if !ok {
		return vmIntrinsics{}, errors.New("missing JSON.stringify")
	}
	objectObj := vm.Get("Object").ToObject(vm)
	freezeFn, ok := goja.AssertFunction(objectObj.Get("freeze"))
	if !ok {
		return vmIntrinsics{}, errors.New("missing Object.freeze")
	}
	return vmIntrinsics{
		jsonParse:     parseFn,
		jsonStringify: stringifyFn,
		objectFreeze:  freezeFn,
	}, nil
}

func defineFrozenGlobal(vm *goja.Runtime, name string, val goja.Value) error {
	return vm.GlobalObject().DefineDataProperty(name, val, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE)
}

func injectConsole(vm *goja.Runtime, intr vmIntrinsics, logs *logBuffer) error {
	consoleObj := vm.NewObject()
	logFn := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, len(call.Arguments))
		for i, arg := range call.Arguments {
			parts[i] = formatLogArg(vm, intr, arg)
		}
		logs.append(strings.Join(parts, " "))
		return goja.Undefined()
	}
	for _, method := range []string{"log", "info", "warn", "error"} {
		if err := consoleObj.Set(method, logFn); err != nil {
			return err
		}
	}
	if _, err := intr.objectFreeze(goja.Undefined(), consoleObj); err != nil {
		return err
	}
	return defineFrozenGlobal(vm, "console", consoleObj)
}

func formatLogArg(vm *goja.Runtime, intr vmIntrinsics, v goja.Value) string {
	if v == nil || goja.IsUndefined(v) {
		return "undefined"
	}
	if goja.IsNull(v) {
		return "null"
	}
	if _, ok := v.(*goja.Object); ok {
		if strVal, err := intr.jsonStringify(goja.Undefined(), v); err == nil && !goja.IsUndefined(strVal) {
			return strVal.String()
		}
	}
	return v.String()
}

const freezeSpecScript = `(function(raw) {
  function deepFreeze(v) {
    if (v === null || typeof v !== "object") {
      return v;
    }
    Object.freeze(v);
    var keys = Object.getOwnPropertyNames(v);
    for (var i = 0; i < keys.length; i++) {
      var child = v[keys[i]];
      if (child !== null && typeof child === "object" && !Object.isFrozen(child)) {
        deepFreeze(child);
      }
    }
    return v;
  }
  var parsed = deepFreeze(JSON.parse(raw));
  var toolsVal = (parsed !== null && typeof parsed === "object" && Object.prototype.hasOwnProperty.call(parsed, "tools"))
    ? parsed.tools
    : deepFreeze([]);
  return { spec: parsed, tools: toolsVal };
})`

func injectFrozenApp(
	vm *goja.Runtime,
	intr vmIntrinsics,
	evalCtx context.Context,
	lim Limits,
	callFn CallFunc,
	callCount *int,
	callLimitHit *bool,
) error {
	appObj := vm.NewObject()
	err := appObj.Set("call", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 || goja.IsUndefined(call.Arguments[0]) || goja.IsNull(call.Arguments[0]) {
			panic(vm.NewTypeError("app.call requires a tool name string"))
		}
		nameVal := call.Arguments[0]
		if _, ok := nameVal.Export().(string); !ok {
			panic(vm.NewTypeError("app.call tool name must be a string"))
		}
		name := strings.TrimSpace(nameVal.String())
		if name == "" {
			panic(vm.NewTypeError("app.call tool name must be non-empty"))
		}

		if *callCount >= lim.MaxCalls {
			*callLimitHit = true
			vm.Interrupt(ErrCallLimit)
			return goja.Undefined()
		}
		*callCount++

		if callFn == nil {
			panic(vm.NewGoError(errors.New("no tool call handler configured")))
		}

		rawArgs := json.RawMessage("{}")
		if len(call.Arguments) >= 2 && !goja.IsUndefined(call.Arguments[1]) && !goja.IsNull(call.Arguments[1]) {
			strVal, err := intr.jsonStringify(goja.Undefined(), call.Arguments[1])
			if err != nil {
				panic(vm.NewTypeError("app.call args must be JSON-serializable: %v", err))
			}
			if !goja.IsUndefined(strVal) {
				s := strVal.String()
				if lim.MaxCallArgBytes > 0 && len(s) > lim.MaxCallArgBytes {
					panic(vm.NewGoError(fmt.Errorf("%w: %d > %d bytes", ErrCallArgTooLarge, len(s), lim.MaxCallArgBytes)))
				}
				rawArgs = json.RawMessage(s)
			}
		}

		out, err := callFn(evalCtx, name, rawArgs)
		if evalCtx.Err() != nil {
			vm.Interrupt(ErrTimeout)
			return goja.Undefined()
		}
		if err != nil {
			panic(vm.NewGoError(err))
		}

		rawOut, err := json.Marshal(out)
		if err != nil {
			panic(vm.NewGoError(fmt.Errorf("marshal tool result: %w", err)))
		}
		jsVal, err := intr.jsonParse(goja.Undefined(), vm.ToValue(string(rawOut)))
		if err != nil {
			panic(vm.NewGoError(fmt.Errorf("parse tool result: %w", err)))
		}
		return jsVal
	})
	if err != nil {
		return err
	}
	if _, err := intr.objectFreeze(goja.Undefined(), appObj); err != nil {
		return err
	}
	return defineFrozenGlobal(vm, "app", appObj)
}

func unwrapPromise(val goja.Value) (goja.Value, error) {
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return val, nil
	}
	p, ok := val.Export().(*goja.Promise)
	if !ok {
		return val, nil
	}
	switch p.State() {
	case goja.PromiseStateFulfilled:
		return p.Result(), nil
	case goja.PromiseStateRejected:
		return nil, fmt.Errorf("unhandled promise rejection: %v", p.Result())
	default:
		return nil, errors.New("unresolved promise returned from sandbox")
	}
}

func classifyEvalError(err error, evalCtx context.Context, callLimitHit bool) error {
	if callLimitHit {
		return ErrCallLimit
	}
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		if v, ok := interrupted.Value().(error); ok {
			if errors.Is(v, ErrCallLimit) {
				return ErrCallLimit
			}
			if errors.Is(v, ErrTimeout) {
				return ErrTimeout
			}
		}
		return ErrTimeout
	}
	if evalCtx.Err() != nil {
		return fmt.Errorf("%w: %v", ErrTimeout, evalCtx.Err())
	}
	return fmt.Errorf("%w: %v", ErrScriptError, err)
}

func serializeResult(vm *goja.Runtime, intr vmIntrinsics, val goja.Value, maxOutputBytes int) (json.RawMessage, any, error) {
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		raw := json.RawMessage("null")
		if len(raw) > maxOutputBytes {
			return nil, nil, fmt.Errorf("%w: %d bytes > %d", ErrOutputTooLarge, len(raw), maxOutputBytes)
		}
		return raw, nil, nil
	}

	strVal, err := intr.jsonStringify(goja.Undefined(), val)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: serialize result: %v", ErrScriptError, err)
	}
	if goja.IsUndefined(strVal) {
		raw := json.RawMessage("null")
		if len(raw) > maxOutputBytes {
			return nil, nil, fmt.Errorf("%w: %d bytes > %d", ErrOutputTooLarge, len(raw), maxOutputBytes)
		}
		return raw, nil, nil
	}

	rawStr := strVal.String()
	if len(rawStr) > maxOutputBytes {
		return nil, nil, fmt.Errorf("%w: %d bytes > %d", ErrOutputTooLarge, len(rawStr), maxOutputBytes)
	}

	raw := json.RawMessage(rawStr)
	var goVal any
	if err := json.Unmarshal(raw, &goVal); err != nil {
		return nil, nil, fmt.Errorf("%w: decode result: %v", ErrScriptError, err)
	}
	return raw, goVal, nil
}
