package sandbox

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

const (
	maxCompiledPrograms = 256
	maxSpecPools        = 4
	maxPooledVMsPerSpec = 4
)

type compiledScript struct {
	prog   *goja.Program
	isExpr bool
}

var (
	progCacheMu sync.RWMutex
	progCache   = make(map[string]compiledScript, 64)

	freezeSpecProg       *goja.Program
	freezeIntrinsicsProg *goja.Program
	scrubGlobalsProg     *goja.Program
)

const scrubGlobalsScript = `(function() {
  var global = this;
  var getOwnNames = Object.getOwnPropertyNames;
  var getOwnSyms = typeof Object.getOwnPropertySymbols === "function" ? Object.getOwnPropertySymbols : null;
  var hasOwn = Object.prototype.hasOwnProperty;
  var baseNames = getOwnNames(global);
  var baseMap = Object.create(null);
  for (var i = 0; i < baseNames.length; i++) {
    baseMap[baseNames[i]] = true;
  }
  var baseCount = baseNames.length;
  var baseSymCount = getOwnSyms ? getOwnSyms(global).length : 0;
  return function() {
    if (global.globalThis !== global) {
      return false;
    }
    var names = getOwnNames(global);
    var removed = false;
    for (var i = 0; i < names.length; i++) {
      var k = names[i];
      if (!baseMap[k]) {
        if (!delete global[k] || hasOwn.call(global, k)) {
          return false;
        }
        removed = true;
      }
    }
    if (removed) {
      if (getOwnNames(global).length !== baseCount) {
        return false;
      }
    } else if (names.length !== baseCount) {
      return false;
    }
    if (getOwnSyms && getOwnSyms(global).length !== baseSymCount) {
      return false;
    }
    return true;
  };
})()`

const freezeIntrinsicsScript = `(function() {
  var visited = typeof WeakSet === "function" ? new WeakSet() : null;
  function deepFreeze(obj) {
    if (obj === null || (typeof obj !== "object" && typeof obj !== "function")) {
      return;
    }
    if (visited !== null) {
      if (visited.has(obj)) return;
      visited.add(obj);
    }
    try {
      Object.freeze(obj);
    } catch (_) {}
    var keys;
    try {
      keys = Object.getOwnPropertyNames(obj);
    } catch (_) {
      return;
    }
    for (var i = 0; i < keys.length; i++) {
      var k = keys[i];
      if (k === "caller" || k === "callee" || k === "arguments") continue;
      var desc;
      try {
        desc = Object.getOwnPropertyDescriptor(obj, k);
      } catch (_) {
        continue;
      }
      if (!desc) continue;
      if ("value" in desc) {
        deepFreeze(desc.value);
      }
      if (desc.get) deepFreeze(desc.get);
      if (desc.set) deepFreeze(desc.set);
    }
    if (typeof Object.getOwnPropertySymbols === "function") {
      var syms;
      try {
        syms = Object.getOwnPropertySymbols(obj);
      } catch (_) {
        syms = [];
      }
      for (var j = 0; j < syms.length; j++) {
        var sdesc;
        try {
          sdesc = Object.getOwnPropertyDescriptor(obj, syms[j]);
        } catch (_) {
          continue;
        }
        if (!sdesc) continue;
        if ("value" in sdesc) deepFreeze(sdesc.value);
        if (sdesc.get) deepFreeze(sdesc.get);
        if (sdesc.set) deepFreeze(sdesc.set);
      }
    }
    try {
      var proto = Object.getPrototypeOf(obj);
      if (proto) deepFreeze(proto);
    } catch (_) {}
  }

  var global = this;
  var globalNames = Object.getOwnPropertyNames(global);
  for (var i = 0; i < globalNames.length; i++) {
    var name = globalNames[i];
    var desc;
    try {
      desc = Object.getOwnPropertyDescriptor(global, name);
    } catch (_) {
      continue;
    }
    if (!desc) continue;
    if ("value" in desc && desc.value !== global) {
      deepFreeze(desc.value);
    }
    if (desc.configurable) {
      try {
        if ("value" in desc) {
          Object.defineProperty(global, name, {
            value: desc.value,
            writable: false,
            enumerable: desc.enumerable,
            configurable: false
          });
        } else {
          Object.defineProperty(global, name, {
            get: desc.get,
            set: desc.set,
            enumerable: desc.enumerable,
            configurable: false
          });
        }
      } catch (_) {}
    } else if ("value" in desc && desc.writable) {
      try {
        Object.defineProperty(global, name, {
          value: desc.value,
          writable: false
        });
      } catch (_) {}
    }
  }
  try { deepFreeze(Object.getPrototypeOf(async function(){})); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf(function*(){})); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf((function*(){})())); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf([][Symbol.iterator]())); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf(""[Symbol.iterator]())); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf((new Map())[Symbol.iterator]())); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf((new Set())[Symbol.iterator]())); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf("a".matchAll(/a/g))); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf(Int8Array)); } catch (_) {}
  try { deepFreeze(Object.getPrototypeOf(Int8Array.prototype)); } catch (_) {}
  try {
    var gProto = Object.getPrototypeOf(global);
    if (gProto) deepFreeze(gProto);
  } catch (_) {}
})();`

func init() {
	var err error
	freezeSpecProg, err = goja.Compile("freeze_spec.js", freezeSpecScript, false)
	if err != nil {
		panic("sandbox: compile freezeSpecScript: " + err.Error())
	}
	freezeIntrinsicsProg, err = goja.Compile("freeze_intrinsics.js", freezeIntrinsicsScript, false)
	if err != nil {
		panic("sandbox: compile freezeIntrinsicsScript: " + err.Error())
	}
	scrubGlobalsProg, err = goja.Compile("scrub_globals.js", scrubGlobalsScript, false)
	if err != nil {
		panic("sandbox: compile scrubGlobalsScript: " + err.Error())
	}
}

func compileScriptCached(trimmed string) (compiledScript, error) {
	progCacheMu.RLock()
	if cs, ok := progCache[trimmed]; ok {
		progCacheMu.RUnlock()
		return cs, nil
	}
	progCacheMu.RUnlock()

	var cs compiledScript
	if prog, err := goja.Compile("sandbox.js", "("+trimmed+")", false); err == nil {
		cs = compiledScript{prog: prog, isExpr: true}
	} else {
		prog, err = goja.Compile("sandbox.js", trimmed, false)
		if err != nil {
			return compiledScript{}, err
		}
		cs = compiledScript{prog: prog, isExpr: false}
	}

	progCacheMu.Lock()
	if len(progCache) >= maxCompiledPrograms {
		clear(progCache)
	}
	progCache[trimmed] = cs
	progCacheMu.Unlock()
	return cs, nil
}

type pooledSearchVM struct {
	vm                  *goja.Runtime
	intr                vmIntrinsics
	scrubFn             goja.Callable
	curLogs             *logBuffer
	baselineGlobalProto *goja.Object
}

type specPoolEntry struct {
	rawSpec  string
	rawBytes []byte
	vms      chan *pooledSearchVM
}

var (
	searchPoolsMu sync.RWMutex
	searchPools   = make(map[[32]byte]*specPoolEntry, maxSpecPools)
)

func getOrCreateSpecPool(rawSpec []byte) *specPoolEntry {
	sum := sha256.Sum256(rawSpec)
	searchPoolsMu.RLock()
	entry, ok := searchPools[sum]
	searchPoolsMu.RUnlock()
	if ok && len(entry.rawBytes) == len(rawSpec) && string(entry.rawBytes) == string(rawSpec) {
		return entry
	}

	rawStr := string(rawSpec)
	rawCopy := append([]byte(nil), rawSpec...)
	searchPoolsMu.Lock()
	defer searchPoolsMu.Unlock()
	if existing, exists := searchPools[sum]; exists && existing.rawSpec == rawStr {
		return existing
	}
	if len(searchPools) >= maxSpecPools {
		for k := range searchPools {
			delete(searchPools, k)
			break
		}
	}
	entry = &specPoolEntry{
		rawSpec:  rawStr,
		rawBytes: rawCopy,
		vms:      make(chan *pooledSearchVM, maxPooledVMsPerSpec),
	}
	searchPools[sum] = entry
	return entry
}

func (e *specPoolEntry) acquire() (*pooledSearchVM, error) {
	select {
	case pvm := <-e.vms:
		return pvm, nil
	default:
		return newPooledSearchVM(e.rawSpec)
	}
}

func (e *specPoolEntry) release(pvm *pooledSearchVM, reusable bool) {
	if pvm == nil {
		return
	}
	pvm.curLogs = nil
	if !reusable {
		return
	}
	if !pvm.resetAndVerifyClean() {
		return
	}
	select {
	case e.vms <- pvm:
	default:
		// Pool full; allow GC to reclaim excess VM.
	}
}

func newPooledSearchVM(rawSpec string) (*pooledSearchVM, error) {
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStackSize)

	intr, err := captureIntrinsics(vm)
	if err != nil {
		return nil, err
	}

	pvm := &pooledSearchVM{
		vm:   vm,
		intr: intr,
	}

	if err := injectPooledConsole(vm, intr, pvm); err != nil {
		return nil, err
	}
	if err := injectFrozenSpecCompiled(vm, rawSpec); err != nil {
		return nil, err
	}
	if _, err := vm.RunProgram(freezeIntrinsicsProg); err != nil {
		return nil, err
	}

	scrubVal, err := vm.RunProgram(scrubGlobalsProg)
	if err != nil {
		return nil, err
	}
	scrubFn, ok := goja.AssertFunction(scrubVal)
	if !ok {
		return nil, errors.New("scrub globals helper is not callable")
	}
	pvm.scrubFn = scrubFn
	pvm.baselineGlobalProto = vm.GlobalObject().Prototype()
	return pvm, nil
}

func injectPooledConsole(vm *goja.Runtime, intr vmIntrinsics, pvm *pooledSearchVM) error {
	consoleObj := vm.NewObject()
	logFn := func(call goja.FunctionCall) goja.Value {
		logs := pvm.curLogs
		if logs == nil {
			return goja.Undefined()
		}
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

func (pvm *pooledSearchVM) resetAndVerifyClean() bool {
	g := pvm.vm.GlobalObject()
	if g.Prototype() != pvm.baselineGlobalProto {
		return false
	}
	okVal, err := pvm.scrubFn(goja.Undefined())
	if err != nil || okVal == nil {
		return false
	}
	return okVal.ToBoolean()
}

func injectFrozenSpecCompiled(vm *goja.Runtime, rawSpec string) error {
	fnVal, err := vm.RunProgram(freezeSpecProg)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(fnVal)
	if !ok {
		return errors.New("freeze spec helper is not callable")
	}
	pairVal, err := fn(goja.Undefined(), vm.ToValue(rawSpec))
	if err != nil {
		return err
	}
	pairObj := pairVal.ToObject(vm)
	if err := defineFrozenGlobal(vm, "spec", pairObj.Get("spec")); err != nil {
		return err
	}
	return defineFrozenGlobal(vm, "tools", pairObj.Get("tools"))
}
