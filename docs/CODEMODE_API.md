# Unified Tool Registry, Auto-Generated CLI & Code-Mode MCP API Reference

Package family: `github.com/NullPunktsystems/Gongjang-core/pkg/codemode/...` and `pkg/mcpcore/codemode.go`
Build target: 100% pure Go (`CGO_ENABLED=0`, zero Gio imports, zero Node.js/V8 dependencies)

This document specifies the complete Go API, JSON-RPC 2.0 wire contract, JavaScript sandbox runtime, auto-generated CLI interface, and `pkg/mcpcore` bridge for the unified Tool Registry.

---

## 1. Architecture & Package DAG

A single declarative `codemode.Registry` drives three surfaces from one source of truth:

1. **Host-enforced Go dispatch (`pkg/codemode`)**: typed registration, reflection-based `$ref`-free JSON Schema generation, strict input validation, `ReadOnly` enforcement, and injected `GateChecker` policy checks.
2. **Cloudflare-style Code-Mode & Classic MCP (`pkg/codemode/mcp`)**: JSON-RPC 2.0 over stdio or Streamable HTTP POST. `ModeCodeMode` collapses arbitrary catalogs (150+ tools) into 3 compact tools (`search`, `execute`, `info`) occupying `1,040 B` (~260 tokens), while `ModeClassic` exposes every tool 1:1 with full schema and alias parity.
3. **Auto-generated CLI & static codegen (`pkg/codemode/cli`)**: maps dot-separated tool names to subcommands, derives `--kebab-case` flags from JSON Schema properties, provides universal `--input-json` / `--json` / `--help` flags, embeds `<app> mcp`, and emits deterministic `bash`/`zsh`/`fish` completions and Markdown docs.

```
pkg/codemode/sandbox  (pure-Go goja runtime; zero pkg/codemode import)
       ^
       |
pkg/codemode          (Registry, Schema, Spec; stdlib only)
       ^
       +---- pkg/codemode/mcp   (stdio + HTTP JSON-RPC 2.0)
       +---- pkg/codemode/cli   (dynamic runner + completion/docs codegen)
       +---- pkg/mcpcore        (ToCodeModeRegistry / NewCodeModeMCPServer bridge)
```

---

## 2. Declarative Registry & Schema Reflection (`pkg/codemode`)

Import path: `github.com/NullPunktsystems/Gongjang-core/pkg/codemode`

### 2.1 Sentinel Errors

| Sentinel | Meaning | MCP Error Code | CLI Exit Code |
| :--- | :--- | :--- | :---: |
| `ErrNotFound` | Tool name or alias does not exist | `not_found` | `2` (`ExitUsage`) |
| `ErrValidation` | Malformed JSON, missing required field, unknown field, enum/type mismatch | `invalid_input` | `2` (`ExitUsage`) |
| `ErrReadOnly` | Mutating tool (`ReadOnly == false`) called with `CallOptions.ReadOnly == true` | `read_only` | `3` (`ExitDenied`) |
| `ErrGateDenied` | Injected `GateChecker` returned a non-nil error | `gate_denied` | `3` (`ExitDenied`) |

### 2.2 Core Types

```go
type GateChecker func(ctx context.Context, feature string) error

type CallOptions struct {
    ReadOnly    bool
    GateChecker GateChecker
}

type ToolMeta struct {
    Name        string   // Required: ^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$
    Aliases     []string // Optional legacy/alternate lookup names
    Category    string   // Defaults to first dot-segment of Name
    Summary     string
    Description string
    Examples    []string
    ReadOnly    bool
    GateFeature string   // Opaque key passed to GateChecker (optional)
}

type ToolDef struct {
    Name         string
    Aliases      []string
    Category     string
    Summary      string
    Description  string
    InputSchema  map[string]any
    OutputSchema map[string]any
    Examples     []string
    ReadOnly     bool
    GateFeature  string
    Handler      func(ctx context.Context, input json.RawMessage) (any, error)
}
```

### 2.3 Registry Methods & Helpers

- `NewRegistry() *Registry`
  Creates an empty concurrency-safe (`sync.RWMutex`) registry.
- `(r *Registry) Register(def ToolDef) error`
  Validates `def.Name` against `^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`, rejects nil `Handler` and duplicate names or colliding aliases, defaults `Category` to the first dot-segment, flattens any `$ref`/`$defs` via `ResolveRefs`, defaults nil `InputSchema` to `{"type":"object","properties":{}}`, and deep-clones all schemas.
- `RegisterTyped[In, Out any](r *Registry, meta ToolMeta, fn func(context.Context, In) (Out, error)) error`
  Derives `InputSchema = SchemaFor[In]()` and `OutputSchema = SchemaFor[Out]()`. Wraps `fn` so incoming `json.RawMessage` is validated against `InputSchema` and decoded with `DisallowUnknownFields()` (for struct inputs without `additionalProperties: true`) before invoking `fn`.
- `(r *Registry) Get(name string) (ToolDef, bool)`
  Looks up a cloned `ToolDef` by canonical `Name` or any registered `Alias`.
- `(r *Registry) List() []ToolDef`
  Returns all tools sorted deterministically by canonical `Name`.
- `(r *Registry) Categories() []string`
  Returns sorted unique categories.
- `(r *Registry) Len() int`
  Returns the number of registered tools.
- `(r *Registry) Call(ctx context.Context, opts CallOptions, name string, rawArgs json.RawMessage) (any, error)`
  Executes the strict 5-stage dispatch pipeline:
  1. Lookup `def` by canonical name or alias (`ErrNotFound`).
  2. Enforce `opts.ReadOnly && !def.ReadOnly` (`ErrReadOnly`).
  3. If `opts.GateChecker != nil`, invoke `opts.GateChecker(ctx, def.GateFeature)` **before** running the handler (`ErrGateDenied`).
  4. Normalize empty/whitespace `rawArgs` to `{}` and run `ValidateAgainstSchema(def.InputSchema, rawArgs)` (`ErrValidation`).
  5. Invoke `def.Handler(ctx, normalizedArgs)`.
- `NormalizeLegacyName(name string) string`
  Converts legacy underscore names (for example `project_inspect` or `thermal_heatmap_solve`) into canonical dot-separated names (`project.inspect`, `thermal.heatmap_solve`) matching the strict name regex.

### 2.4 Schema Reflection & Validation (`schema.go`)

- `SchemaFor[T any]() map[string]any` / `SchemaFromType(t reflect.Type) map[string]any`
  Generates `$ref`-free JSON Schema objects with cycle protection for recursive types. Supports Go primitives, pointers, slices, arrays, maps, embedded structs, and nested structs.
- **Supported struct tags:**
  - `json:"field_name,omitempty"` (use `json:"-"` to omit)
  - `desc:"Human-readable description"`
  - `enum:"fast,accurate,ultra"` (coerced to the field's Go type)
  - `default:"fast"` (coerced to the field's Go type)
  - `required:"true"` (non-pointer fields without `omitempty` are required automatically; `required:"true"` forces pointer/omitempty fields to be required)
- `ResolveRefs(schema map[string]any) map[string]any`
  Inlines local JSON Pointer `#/$defs/...` and `#/definitions/...` references and strips definition tables so exported specs are always `$ref`-free.
- `ValidateAgainstSchema(schema map[string]any, raw json.RawMessage) error`
  Validates JSON syntax, root and nested types (`object`, `array`, `string`, `integer`, `number`, `boolean`, `null`), `required` keys, `additionalProperties: false`, `enum`, `minLength`/`maxLength`, `minimum`/`maximum`, and `items`.

### 2.5 Pre-Resolved Catalog Snapshot (`spec.go`)

```go
type ToolSpec struct {
    Name         string         `json:"name"`
    Aliases      []string       `json:"aliases,omitempty"`
    Category     string         `json:"category"`
    Summary      string         `json:"summary,omitempty"`
    Description  string         `json:"description,omitempty"`
    ReadOnly     bool           `json:"read_only"`
    GateFeature  string         `json:"gate_feature,omitempty"`
    InputSchema  map[string]any `json:"input_schema"`
    OutputSchema map[string]any `json:"output_schema,omitempty"`
    Examples     []string       `json:"examples,omitempty"`
    CLI          string         `json:"cli"`
}

type Spec struct {
    Binary     string     `json:"binary,omitempty"`
    ToolCount  int        `json:"tool_count"`
    Categories []string   `json:"categories"`
    Tools      []ToolSpec `json:"tools"`
}
```

- `(r *Registry) Spec(binaryName ...string) Spec`
  Produces a deterministic, sorted, `$ref`-free snapshot with precomputed `CLI` usage strings (e.g. `<bin> project inspect --path <string> [--verbose]`).
- `(s Spec) ToMap() map[string]any`
  Converts `Spec` into plain JSON-compatible maps/slices suitable for frozen JS sandbox injection.

---

## 3. Pure-Go JavaScript Sandbox (`pkg/codemode/sandbox`)

Import path: `github.com/NullPunktsystems/Gongjang-core/pkg/codemode/sandbox`
Runtime: `github.com/dop251/goja` (pure Go, zero CGO, zero imports of `pkg/codemode` root).

### 3.1 Sentinel Errors & Limits

```go
var (
    ErrTimeout        = errors.New("sandbox: execution timeout")
    ErrCallLimit      = errors.New("sandbox: call limit exceeded")
    ErrOutputTooLarge = errors.New("sandbox: output payload exceeds limit")
    ErrScriptError    = errors.New("sandbox: script execution failed")
)

type Limits struct {
    Timeout        time.Duration // Default: 5s
    MaxCalls       int           // Default: 32
    MaxOutputBytes int           // Default: 64 * 1024 (64 KiB)
    MaxLogBytes    int           // Default: 16 * 1024 (16 KiB)
    MaxLogLines    int           // Default: 128
}

func DefaultLimits() Limits
```

Zero-valued fields in a caller-supplied `Limits` struct inherit the defaults from `DefaultLimits()`.

### 3.2 Evaluation Entrypoints

```go
type CallFunc func(ctx context.Context, name string, args json.RawMessage) (any, error)

type Result struct {
    Value      any             `json:"value"`
    RawJSON    json.RawMessage `json:"-"`
    Logs       []string        `json:"logs,omitempty"`
    CallCount  int             `json:"call_count"`
    DurationMs int64           `json:"duration_ms"`
}

func EvalSearch(ctx context.Context, spec any, code string, limits ...Limits) (*Result, error)
func EvalExecute(ctx context.Context, callFn CallFunc, code string, limits ...Limits) (*Result, error)
```

### 3.3 Script Forms Accepted

Both `EvalSearch` and `EvalExecute` accept:
- Arrow functions: `() => tools.filter(t => t.read_only).map(t => t.name)`
- Function expressions: `function() { return app.call("project.inspect", {}); }`
- Expressions or IIFEs: `tools.length` or `(() => { ... })()`
- Resolved Promises (rejected Promises convert to `ErrScriptError`).

If evaluating `code` yields a JS function, the runtime invokes it automatically with zero arguments.

### 3.4 Isolation & Security Guarantees

1. **Fresh disposable VM per call**: Every invocation constructs a new `goja.New()` instance with `MaxCallStackSize = 1024`. No state persists across calls.
2. **Zero host capabilities**: No filesystem, network, `process`, `env`, `require`, `setTimeout`, or raw Go struct exposure. Only standard ECMAScript intrinsics, safe `JSON`/`Math`, and bounded `console.log` capture.
3. **Deep-frozen read-only `EvalSearch`**: `spec` is JSON round-tripped into pure JS objects and recursively `Object.freeze`d along with the `tools` helper array (`spec.tools`). `app` is **not** defined; mutation attempts cannot affect host memory.
4. **Capability-scoped `EvalExecute`**: Exposes only frozen `app = Object.freeze({ call })`. No `spec`, secrets, tokens, or filesystem paths enter the VM.
   - `app.call(name, args)` increments the call counter **before** calling `callFn`. Exceeding `MaxCalls` triggers an uncatchable VM interrupt returning `ErrCallLimit`.
   - `args` defaults to `{}` when omitted/null and is marshaled to `json.RawMessage`.
   - Return values from `callFn` are JSON round-tripped into plain JS objects so host Go pointers/methods are never exposed.
   - Go errors from `callFn` are thrown as JS `Error` exceptions (preserving sentinel classification for `ErrReadOnly`, `ErrGateDenied`, `ErrValidation`, `ErrNotFound` when uncaught).
5. **Leak-free watchdog & panic recovery**: A dedicated watchdog goroutine calls `vm.Interrupt(ErrTimeout)` on `Timeout` or `ctx.Done()` and exits synchronously on completion (`0` leaked goroutines). Any VM panic is recovered into `ErrScriptError`.
6. **Output payload cap**: Return values are serialized using captured `JSON.stringify` intrinsics (immune to script monkey-patching of `JSON.stringify`); payloads exceeding `MaxOutputBytes` fail closed with `ErrOutputTooLarge`.

---

## 4. Code-Mode & Classic MCP Server (`pkg/codemode/mcp`)

Import path: `github.com/NullPunktsystems/Gongjang-core/pkg/codemode/mcp`

### 4.1 Server Configuration & Lifecycle

```go
type Mode string

const (
    ModeCodeMode Mode = "codemode" // Default: 3 compact tools (search, execute, info)
    ModeClassic  Mode = "classic"  // 1:1 full catalog exposure
)

type ServerConfig struct {
    AppName           string
    Version           string
    Mode              Mode
    ReadOnly          bool
    TierLabel         string               // Opaque label for `info` (never keys/paths)
    GateChecker       codemode.GateChecker // Enforced identically in Code-Mode & Classic
    Limits            sandbox.Limits
    ClassicUseAliases bool                 // Expose first legacy alias in ModeClassic
}

func NewServer(reg *codemode.Registry, cfg ServerConfig) *Server
func (s *Server) HandleRaw(ctx context.Context, raw []byte) []byte
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error
func (s *Server) HTTPHandler() http.Handler
```

### 4.2 Transports & Frame Limits

- **Stdio (`ServeStdio`)**: Newline-delimited JSON-RPC 2.0. Enforces an `8 MiB` per-frame limit (`maxFrameBytes`). Notifications (no `id`) emit no response line.
- **Streamable HTTP (`HTTPHandler`)**: Accepts `POST` only (returns `405 Method Not Allowed` with `Allow: POST` otherwise), caps request bodies at `8 MiB`, returns `200 OK` with `Content-Type: application/json` for requests and `202 Accepted` for notifications.

### 4.3 Supported JSON-RPC 2.0 Methods

- `initialize`: Negotiates protocol version (`2025-03-26`, backwards-compatible with `2024-11-05`), returns `serverInfo` and `capabilities.tools`.
- `notifications/initialized`: Notification (no response).
- `ping`: Returns `{}`.
- `tools/list`:
  - In `ModeCodeMode`: returns exactly 3 tools (`search`, `execute`, `info`), `1,040 B` total serialized JSON regardless of catalog size.
  - In `ModeClassic`: returns every registered tool with its full `inputSchema` and `annotations.readOnlyHint`. When `ClassicUseAliases` is true and a tool has aliases, exposes `Aliases[0]` for backwards compatibility.
- `tools/call`: Invokes either a Code-Mode meta-tool or a Classic tool via `Registry.Call`.

### 4.4 Code-Mode Wire Contracts (`search`, `execute`, `info`)

#### `search`
- **Input schema**: `{ "code": "<JS expression or () => ...>" }` (`required: ["code"]`, `additionalProperties: false`, `readOnlyHint: true`).
- **Globals available**: frozen `spec` (`{ binary, tool_count, categories, tools }`) and frozen `tools` array (`spec.tools`).
- **Success payload** (`content[0].text` JSON):
  ```json
  { "result": [...], "logs": ["optional console.log lines"] }
  ```

#### `execute`
- **Input schema**: `{ "code": "<JS expression or () => ...>" }` (`required: ["code"]`, `additionalProperties: false`, `readOnlyHint: cfg.ReadOnly`).
- **Globals available**: frozen `app` exposing `app.call(toolName, argsObject)`.
- **Success payload** (`content[0].text` JSON):
  ```json
  { "result": { ... }, "call_count": 3, "logs": ["optional console.log lines"] }
  ```

#### `info`
- **Input schema**: `{}` (`additionalProperties: false`, `readOnlyHint: true`).
- **Success payload** (`content[0].text` JSON):
  ```json
  {
    "app": "my-app",
    "version": "1.0.0",
    "mode": "codemode",
    "read_only": false,
    "tier_label": "standard",
    "tool_count": 43,
    "categories": ["appmesh", "bench", "cycles", "hwvcs", "materials", "thermal", "vault"]
  }
  ```
  Strictly opaque: never includes tokens, keys, environment variables, or local filesystem paths.

#### Tool Error Envelope (`isError: true`)
When validation, gating, read-only, sandbox limits, or handlers fail during `tools/call`, the server returns `isError: true` with JSON text:
```json
{ "error": { "code": "<error_code>", "message": "<reason>" } }
```
Standard `error.code` values: `not_found`, `invalid_input`, `read_only`, `gate_denied`, `timeout`, `call_limit`, `output_too_large`, `script_error`, `tool_error`.

---

## 5. Auto-Generated CLI & Static Codegen (`pkg/codemode/cli`)

Import path: `github.com/NullPunktsystems/Gongjang-core/pkg/codemode/cli`

### 5.1 Configuration & Exit Codes

```go
const (
    ExitOK     = 0 // Command succeeded
    ExitError  = 1 // Handler or runtime error
    ExitUsage  = 2 // Unknown command/flag, bad JSON, or schema validation failure
    ExitDenied = 3 // ReadOnly or GateChecker policy denial
)

type Config struct {
    AppName     string
    Version     string
    Description string
    TierLabel   string
    ReadOnly    bool
    GateChecker codemode.GateChecker
    Limits      sandbox.Limits
    Stdin       io.Reader // Defaults to os.Stdin
    Stdout      io.Writer // Defaults to os.Stdout
    Stderr      io.Writer // Defaults to os.Stderr
}

func New(reg *codemode.Registry, cfg Config) *Runner
func (r *Runner) Run(ctx context.Context, args []string) int
```

### 5.2 Command Routing & Auto-Generated Flags

- **Dynamic subcommands**: Every dot-separated tool `a.b` or `a.b.c` maps directly to `<app> a b [c] [flags]`. Category prefixes print scoped help when invoked alone or with `--help`.
- **Property flags**: Every property in `InputSchema.properties` generates `--kebab-case` flags (mapping both `snake_case` and `camelCase` keys; original key spelling is also accepted):
  - `string` / `enum`: `--key value` or `--key=value`
  - `integer` / `number`: parsed strictly as `int64` / `float64`
  - `boolean`: `--flag` (true) or `--flag=true|false`
  - `array` / `object`: JSON literal (`--items '["a","b"]'`), or repeated flags for arrays
- **Universal flags on every tool command**:
  - `--input-json <file|->`: read full JSON payload from a file path or `-` (stdin). Explicit `--flag` overrides keys loaded from `--input-json`.
  - `--json`: emit deterministic compact single-line JSON to stdout (default prints indented JSON).
  - `--help` / `-h`: print command-specific usage, flags, types, enums, and examples.

### 5.3 Built-In Subcommands

| Command | Description |
| :--- | :--- |
| `<app> --help` / `help` | Auto-generated root help listing categories and built-in commands |
| `<app> mcp [--mode=codemode\|classic] [--read-only]` | Starts `pkg/codemode/mcp` over stdio wired to the same `Registry`, `GateChecker`, and `Limits` |
| `<app> completion [bash\|zsh\|fish]` | Prints shell completion script generated from `Registry` |
| `<app> docs-md` | Prints Markdown CLI and Tool Reference generated from `Registry` |

### 5.4 Static Codegen API (`codegen.go`)

```go
type Artifacts struct {
    Bash     string
    Zsh      string
    Fish     string
    Markdown string
}

func GenerateArtifacts(reg *codemode.Registry, cfg Config) Artifacts
func GenerateCompletion(reg *codemode.Registry, cfg Config, shell string) (string, error)
func GenerateMarkdown(reg *codemode.Registry, cfg Config) string
```

All outputs are deterministic (sorted categories, tools, and flags), making them safe for `go generate` and golden snapshot checks.

---

## 6. `pkg/mcpcore` Bridge (`pkg/mcpcore/codemode.go`)

Import path: `github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore`

Allows any existing `mcpcore.Server` (including all `pkg/mcpcore/packs` tool packs) to expose Code-Mode MCP and auto-generated CLI without rewriting handlers:

```go
type CodeModeOption func(*codeModeOptions)

func WithCodeModeNameMapper(fn func(string) string) CodeModeOption
func WithCodeModeReadOnly(fn func(ToolSpec) bool) CodeModeOption
func WithCodeModeGateFeature(fn func(ToolSpec) string) CodeModeOption

func (s *Server) ToCodeModeRegistry(opts ...CodeModeOption) (*codemode.Registry, error)
func (s *Server) NewCodeModeMCPServer(cfg codemodemcp.ServerConfig, opts ...CodeModeOption) (*codemodemcp.Server, error)
```

### Bridge Guarantees
- **Canonical + Legacy Names**: Converts legacy underscore tool names via `codemode.NormalizeLegacyName` (or `WithCodeModeNameMapper`) while registering the exact original `ToolSpec.Name` in `Aliases`.
- **ReadOnly Inference**: Reads `ToolSpec.Annotations["readOnlyHint"]` by default (overridable via `WithCodeModeReadOnly`).
- **Policy Parity (CLI + MCP)**: The handler wrapper created by `ToCodeModeRegistry` enforces `s.beforeToolCall(ctx, origName, input)` (passing the real legacy tool name and raw JSON arguments, wrapping denials with `codemode.ErrGateDenied`) and `s.human.Allowed(origName, HumanModeRequested(input))`. This ensures neither `cli.New` nor `codemodemcp.NewServer` can bypass server-level authorization or human-mode checks.

---

## 7. Quickstart Example

```go
package main

import (
    "context"
    "os"

    "github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
    "github.com/NullPunktsystems/Gongjang-core/pkg/codemode/cli"
)

type InspectIn struct {
    Path    string `json:"path" desc:"Project directory" required:"true"`
    Format  string `json:"format,omitempty" enum:"summary,full" default:"summary"`
    Verbose bool   `json:"verbose,omitempty" desc:"Include diagnostics"`
}

type InspectOut struct {
    Path   string `json:"path"`
    Status string `json:"status"`
}

func main() {
    reg := codemode.NewRegistry()
    _ = codemode.RegisterTyped(reg, codemode.ToolMeta{
        Name:        "project.inspect",
        Summary:     "Inspect a project workspace",
        ReadOnly:    true,
        GateFeature: "workspace.read",
    }, func(ctx context.Context, in InspectIn) (InspectOut, error) {
        return InspectOut{Path: in.Path, Status: "ok"}, nil
    })

    runner := cli.New(reg, cli.Config{
        AppName:   "mytool",
        Version:   "1.0.0",
        TierLabel: "standard",
    })
    os.Exit(runner.Run(context.Background(), os.Args[1:]))
}
```

Invocations automatically supported by the program above:
- `mytool project inspect --path ./work --format full --json`
- `echo '{"path":"./work"}' | mytool project inspect --input-json -`
- `mytool mcp --mode=codemode --read-only`
- `mytool mcp --mode=classic`
- `mytool completion zsh`
- `mytool docs-md`
