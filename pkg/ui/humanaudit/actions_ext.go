package humanaudit

import (
	"fmt"
	"regexp"
	"strings"
)

var svgNonFiniteRe = regexp.MustCompile(`(?i)(?:^|[\s,"'=(])(?:nan|[+-]?inf)(?:$|[\s,"')\]/;])`)

// HasNonFiniteSVG reports whether an exported SVG document contains non-finite
// numeric tokens (NaN, +Inf, -Inf) in attributes or path data.
func HasNonFiniteSVG(svg string) bool {
	return svgNonFiniteRe.MatchString(svg)
}

// ParseGizmoAxis parses an axis identifier ("x"/"0", "y"/"1", "z"/"2") into
// its 0/1/2 basis index.
func ParseGizmoAxis(raw string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "x", "0":
		return 0, nil
	case "y", "1":
		return 1, nil
	case "z", "2":
		return 2, nil
	default:
		return -1, fmt.Errorf("invalid gizmo axis %q (expected x, y, or z)", raw)
	}
}

// KeyDispatchHandlers binds standard CAD shortcut actions for DispatchKeyAction.
type KeyDispatchHandlers struct {
	OnDelete          func(details map[string]any) bool
	OnUndo            func() error
	OnRedo            func() error
	OnEscape          func()
	OnFitCamera       func()
	OnToggleXRay      func() bool
	OnToggleWireframe func() bool
	OnCustom          func(normKey string, details map[string]any) (mutated bool, handled bool, err error)
}

// DispatchKeyAction normalizes rawKey and invokes the matching CAD shortcut
// handler, populating details and returning whether the document was mutated.
func DispatchKeyAction(rawKey string, h KeyDispatchHandlers) (mutated bool, details map[string]any, err error) {
	details = map[string]any{"key": rawKey}
	k := strings.ToLower(strings.TrimSpace(rawKey))
	switch k {
	case "delete", "backspace":
		if h.OnDelete == nil {
			return false, details, fmt.Errorf("key %q not supported by host", rawKey)
		}
		deleted := h.OnDelete(details)
		return deleted, details, nil

	case "ctrl+z":
		if h.OnUndo == nil {
			return false, details, fmt.Errorf("key %q not supported by host", rawKey)
		}
		uerr := h.OnUndo()
		details["undone"] = uerr == nil
		return uerr == nil, details, nil

	case "ctrl+y", "ctrl+shift+z":
		if h.OnRedo == nil {
			return false, details, fmt.Errorf("key %q not supported by host", rawKey)
		}
		rerr := h.OnRedo()
		details["redone"] = rerr == nil
		return rerr == nil, details, nil

	case "esc", "escape":
		if h.OnEscape != nil {
			h.OnEscape()
		}
		details["cleared_selection"] = true
		return false, details, nil

	case "f":
		if h.OnFitCamera != nil {
			h.OnFitCamera()
		}
		details["fitted"] = true
		return false, details, nil

	case "x":
		if h.OnToggleXRay == nil {
			return false, details, fmt.Errorf("key %q not supported by host", rawKey)
		}
		details["xray"] = h.OnToggleXRay()
		return false, details, nil

	case "w":
		if h.OnToggleWireframe == nil {
			return false, details, fmt.Errorf("key %q not supported by host", rawKey)
		}
		details["wireframe"] = h.OnToggleWireframe()
		return false, details, nil

	default:
		if h.OnCustom != nil {
			if m, handled, cerr := h.OnCustom(k, details); handled {
				return m, details, cerr
			}
		}
		return false, details, fmt.Errorf("unsupported key %q (allowed: Delete, Backspace, Ctrl+Z, Ctrl+Y, Esc, F, X, W)", rawKey)
	}
}

// MergeAuditChecks appends extra checks to base and recomputes PassedChecks,
// TotalChecks, and OverallPass.
func MergeAuditChecks(base AuditReport, extra []UsabilityCheck) AuditReport {
	out := base
	merged := make([]UsabilityCheck, 0, len(base.Checks)+len(extra))
	merged = append(merged, base.Checks...)
	merged = append(merged, extra...)
	overall, passed, total := EvaluateChecks(merged)
	out.Checks = merged
	out.PassedChecks = passed
	out.TotalChecks = total
	out.OverallPass = overall
	return out
}
