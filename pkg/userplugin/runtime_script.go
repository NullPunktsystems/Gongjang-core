package userplugin

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// HookContext is passed to every plugin hook invocation across all 3 runtimes.
type HookContext struct {
	AppID     string          `json:"app_id"`
	PluginID  string          `json:"plugin_id"`
	Hook      string          `json:"hook"`
	ModelJSON json.RawMessage `json:"model_json,omitempty"`
	Args      map[string]any  `json:"args,omitempty"`
	Params    map[string]any  `json:"params,omitempty"`
}

// RuleFinding represents one DFM/DRC/audit finding emitted by a plugin rule or hook.
type RuleFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // info, warning, error
	Message  string `json:"message"`
	EntityID string `json:"entity_id,omitempty"`
}

// BOMEntry represents a Bill-of-Materials row appended by a plugin hook.
type BOMEntry struct {
	Part     string `json:"part"`
	Qty      int    `json:"qty"`
	Material string `json:"material,omitempty"`
}

// ExportArtifact holds the payload produced by a plugin exporter hook.
type ExportArtifact struct {
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	Content  string `json:"content"`
}

// HookResult is the structured output of any plugin hook execution.
type HookResult struct {
	OK       bool               `json:"ok"`
	Props    map[string]string  `json:"props,omitempty"`
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	Findings []RuleFinding      `json:"findings,omitempty"`
	BOM      []BOMEntry         `json:"bom,omitempty"`
	Logs     []string           `json:"logs,omitempty"`
	Export   *ExportArtifact    `json:"export,omitempty"`
	Steps    int                `json:"steps,omitempty"`
}

// RunJSONPack executes a declarative json-pack plugin entry against hctx.
func RunJSONPack(packBytes []byte, hctx HookContext) (*HookResult, error) {
	var pack struct {
		Hooks map[string]HookResult `json:"hooks"`
	}
	if err := json.Unmarshal(packBytes, &pack); err != nil {
		return nil, fmt.Errorf("userplugin json-pack decode: %w", err)
	}
	res, ok := pack.Hooks[hctx.Hook]
	if !ok {
		if def, hasDef := pack.Hooks["*"]; hasDef {
			res = def
		} else {
			return nil, fmt.Errorf("userplugin json-pack: hook %q not defined", hctx.Hook)
		}
	}
	res.OK = true
	return &res, nil
}

// ScriptRuntime executes sandboxed .npscript hooks with zero filesystem/network/exec
// access, strict step budgeting, and panic recovery.
type ScriptRuntime struct {
	MaxSteps int
}

// DefaultScriptRuntime returns a ScriptRuntime capped at 10,000 steps.
func DefaultScriptRuntime() *ScriptRuntime {
	return &ScriptRuntime{MaxSteps: 10000}
}

// Run executes scriptSrc for hctx and returns a deterministic HookResult.
func (sr *ScriptRuntime) Run(scriptSrc string, hctx HookContext) (out *HookResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = fmt.Errorf("userplugin script panic: %v", r)
		}
	}()

	maxSteps := sr.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 10000
	}

	var modelMap map[string]any
	if len(hctx.ModelJSON) > 0 {
		modelMap = make(map[string]any)
		_ = json.Unmarshal(hctx.ModelJSON, &modelMap)
	}

	res := &HookResult{
		OK:      true,
		Props:   make(map[string]string),
		Metrics: make(map[string]float64),
	}
	var mergedArgs map[string]any
	switch {
	case len(hctx.Args) == 0:
		mergedArgs = hctx.Params
	case len(hctx.Params) == 0:
		mergedArgs = hctx.Args
	default:
		mergedArgs = make(map[string]any, len(hctx.Args)+len(hctx.Params))
		for k, v := range hctx.Params {
			mergedArgs[k] = v
		}
		for k, v := range hctx.Args {
			mergedArgs[k] = v
		}
	}

	inHook := ""
	steps := 0
	rem := scriptSrc
	lineNo := 0

	for len(rem) > 0 || lineNo == 0 {
		var raw string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			raw = rem[:nl]
			rem = rem[nl+1:]
		} else {
			raw = rem
			rem = ""
		}
		lineNo++
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			if len(rem) == 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "hook ") && strings.HasSuffix(line, ":") {
			inHook = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "hook "), ":"))
			if len(rem) == 0 {
				break
			}
			continue
		}
		if inHook != "" && inHook != "*" && inHook != hctx.Hook {
			if len(rem) == 0 {
				break
			}
			continue
		}

		// Optional repeat <N> <stmt> for deterministic loop testing of step cap.
		repeatCount := 1
		if strings.HasPrefix(line, "repeat ") {
			rest := strings.TrimSpace(line[7:])
			if sp := strings.IndexByte(rest, ' '); sp >= 0 {
				n, convErr := strconv.Atoi(rest[:sp])
				if convErr != nil || n < 0 {
					return nil, fmt.Errorf("script line %d: invalid repeat count %q", lineNo, rest[:sp])
				}
				repeatCount = n
				line = strings.TrimSpace(rest[sp+1:])
			}
		}

		for range repeatCount {
			steps++
			if steps > maxSteps {
				return nil, fmt.Errorf("%w: exceeded %d steps at line %d", ErrStepBudget, maxSteps, lineNo)
			}
			stmt := line
			if strings.HasPrefix(stmt, "if ") {
				idx := strings.Index(stmt, " then ")
				if idx < 0 {
					return nil, fmt.Errorf("script line %d: missing 'then' in conditional", lineNo)
				}
				cond := strings.TrimSpace(stmt[3:idx])
				if !evalCondition(cond, modelMap, mergedArgs, res.Metrics) {
					continue
				}
				stmt = strings.TrimSpace(stmt[idx+6:])
			}
			if execErr := execScriptStmt(stmt, modelMap, mergedArgs, res); execErr != nil {
				return nil, fmt.Errorf("script line %d: %w", lineNo, execErr)
			}
		}
		if len(rem) == 0 {
			break
		}
	}

	res.Steps = steps
	return res, nil
}

func nextField(s string) (tok, rest string) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	start := i
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' {
		i++
	}
	tok = s[start:i]
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return tok, s[i:]
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func execScriptStmt(stmt string, model, args map[string]any, res *HookResult) error {
	op, rest := nextField(stmt)
	if op == "" {
		return nil
	}
	switch op {
	case "set_prop":
		key, val := nextField(rest)
		val = strings.TrimSpace(val)
		if key == "" || val == "" {
			return fmt.Errorf("set_prop requires key and value")
		}
		res.Props[key] = val
	case "compute_metric":
		key, expr := nextField(rest)
		expr = strings.TrimSpace(expr)
		if key == "" || expr == "" {
			return fmt.Errorf("compute_metric requires key and expression")
		}
		val, err := evalExpr(expr, model, args, res.Metrics)
		if err != nil {
			return err
		}
		if !isFiniteFloat(val) {
			return fmt.Errorf("non-finite metric value for %q", key)
		}
		res.Metrics[key] = val
	case "emit_warning":
		code, msg := nextField(rest)
		msg = strings.TrimSpace(msg)
		if code == "" || msg == "" {
			return fmt.Errorf("emit_warning requires code and message")
		}
		res.Findings = append(res.Findings, RuleFinding{Code: code, Severity: "warning", Message: msg})
	case "emit_error":
		code, msg := nextField(rest)
		msg = strings.TrimSpace(msg)
		if code == "" || msg == "" {
			return fmt.Errorf("emit_error requires code and message")
		}
		res.Findings = append(res.Findings, RuleFinding{Code: code, Severity: "error", Message: msg})
	case "append_bom":
		part, afterPart := nextField(rest)
		qtyTok, matRest := nextField(afterPart)
		if part == "" || qtyTok == "" {
			return fmt.Errorf("append_bom requires part and qty")
		}
		qty, err := strconv.Atoi(qtyTok)
		if err != nil {
			return fmt.Errorf("append_bom invalid qty %q: %w", qtyTok, err)
		}
		mat := strings.TrimSpace(matRest)
		if strings.ContainsAny(mat, "\t\r\n") || strings.Contains(mat, "  ") {
			mat = strings.Join(strings.Fields(mat), " ")
		}
		res.BOM = append(res.BOM, BOMEntry{Part: part, Qty: qty, Material: mat})
	case "log":
		res.Logs = append(res.Logs, strings.TrimSpace(rest))
	case "export":
		filename, afterFile := nextField(rest)
		mime, content := nextField(afterFile)
		content = strings.TrimSpace(content)
		if filename == "" || mime == "" || content == "" {
			return fmt.Errorf("export requires filename, mime, and content")
		}
		res.Export = &ExportArtifact{Filename: filename, MimeType: mime, Content: content}
	default:
		return fmt.Errorf("unknown directive %q", op)
	}
	return nil
}

func evalCondition(cond string, model, args map[string]any, metrics map[string]float64) bool {
	for _, op := range []string{"<=", ">=", "==", "!=", "<", ">"} {
		if idx := strings.Index(cond, op); idx > 0 {
			lhs, errL := evalExpr(strings.TrimSpace(cond[:idx]), model, args, metrics)
			rhs, errR := evalExpr(strings.TrimSpace(cond[idx+len(op):]), model, args, metrics)
			if errL != nil || errR != nil {
				return false
			}
			switch op {
			case "<=":
				return lhs <= rhs
			case ">=":
				return lhs >= rhs
			case "==":
				return math.Abs(lhs-rhs) < 1e-9
			case "!=":
				return math.Abs(lhs-rhs) >= 1e-9
			case "<":
				return lhs < rhs
			case ">":
				return lhs > rhs
			}
		}
	}
	v, err := evalExpr(cond, model, args, metrics)
	return err == nil && v != 0
}

func evalExpr(expr string, model, args map[string]any, metrics map[string]float64) (float64, error) {
	expr = strings.TrimSpace(expr)
	for _, op := range []string{"+", "-"} {
		if idx := strings.LastIndex(expr, " "+op+" "); idx > 0 {
			l, err := evalExpr(expr[:idx], model, args, metrics)
			if err != nil {
				return 0, err
			}
			r, err := evalExpr(expr[idx+3:], model, args, metrics)
			if err != nil {
				return 0, err
			}
			if op == "+" {
				return l + r, nil
			}
			return l - r, nil
		}
	}
	for _, op := range []string{"*", "/"} {
		if idx := strings.LastIndex(expr, " "+op+" "); idx > 0 {
			l, err := evalExpr(expr[:idx], model, args, metrics)
			if err != nil {
				return 0, err
			}
			r, err := evalExpr(expr[idx+3:], model, args, metrics)
			if err != nil {
				return 0, err
			}
			if op == "*" {
				return l * r, nil
			}
			if r == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			return l / r, nil
		}
	}
	return resolveNumber(expr, model, args, metrics)
}

func resolveNumber(tok string, model, args map[string]any, metrics map[string]float64) (float64, error) {
	if strings.HasPrefix(tok, "model.") {
		return lookupNum(model, tok[6:])
	}
	if strings.HasPrefix(tok, "args.") {
		return lookupNum(args, tok[5:])
	}
	if strings.HasPrefix(tok, "params.") {
		return lookupNum(args, tok[7:])
	}
	if strings.HasPrefix(tok, "metric.") {
		if v, ok := metrics[tok[7:]]; ok {
			return v, nil
		}
		return 0, fmt.Errorf("unknown metric %q", tok)
	}
	if v, err := strconv.ParseFloat(tok, 64); err == nil {
		if !isFiniteFloat(v) {
			return 0, fmt.Errorf("non-finite number %q", tok)
		}
		return v, nil
	}
	return 0, fmt.Errorf("invalid token %q", tok)
}

func lookupNum(m map[string]any, path string) (float64, error) {
	if m == nil {
		return 0, fmt.Errorf("missing key %q", path)
	}
	var cur any = m
	rem := path
	for {
		var seg string
		if dot := strings.IndexByte(rem, '.'); dot >= 0 {
			seg = rem[:dot]
			rem = rem[dot+1:]
		} else {
			seg = rem
			rem = ""
		}
		obj, ok := cur.(map[string]any)
		if !ok {
			return 0, fmt.Errorf("key %q not found", path)
		}
		cur, ok = obj[seg]
		if !ok {
			return 0, fmt.Errorf("key %q not found", path)
		}
		if rem == "" {
			break
		}
	}
	switch v := cur.(type) {
	case float64:
		if !isFiniteFloat(v) {
			return 0, fmt.Errorf("key %q is non-finite", path)
		}
		return v, nil
	case int:
		return float64(v), nil
	case json.Number:
		f, err := v.Float64()
		if err != nil || !isFiniteFloat(f) {
			return 0, fmt.Errorf("key %q is invalid or non-finite", path)
		}
		return f, nil
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("key %q is not numeric", path)
	}
}
