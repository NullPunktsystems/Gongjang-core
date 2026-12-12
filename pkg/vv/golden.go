package vv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
)

// GoldenOptions configures golden numerical JSON regression comparison.
type GoldenOptions struct {
	AbsTol float64
	RelTol float64
	Update bool // If true, overwrites goldenPath with actual canonical JSON
}

// CompareGoldenJSON compares actual against a canonical JSON golden file at goldenPath
// using strict float tolerance bands (|a-b| <= AbsTol + RelTol*|b|).
func CompareGoldenJSON(goldenPath string, actual any, opts GoldenOptions) error {
	canonActual, err := CanonicalJSON(actual)
	if err != nil {
		return fmt.Errorf("vv/golden: canonicalize actual: %w", err)
	}

	if opts.Update {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			return err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, canonActual, "", "  "); err != nil {
			return err
		}
		pretty.WriteByte('\n')
		return os.WriteFile(goldenPath, pretty.Bytes(), 0o644)
	}

	rawGolden, err := os.ReadFile(goldenPath)
	if err != nil {
		return fmt.Errorf("vv/golden: read %s: %w", goldenPath, err)
	}

	var expVal, actVal any
	if err := json.Unmarshal(rawGolden, &expVal); err != nil {
		return fmt.Errorf("vv/golden: parse golden %s: %w", goldenPath, err)
	}
	if err := json.Unmarshal(canonActual, &actVal); err != nil {
		return fmt.Errorf("vv/golden: parse actual: %w", err)
	}

	return compareJSONValues("$", expVal, actVal, opts.AbsTol, opts.RelTol)
}

func compareJSONValues(path string, exp, act any, absTol, relTol float64) error {
	switch e := exp.(type) {
	case nil:
		if act != nil {
			return fmt.Errorf("%s: expected null, got %v", path, act)
		}
	case bool:
		a, ok := act.(bool)
		if !ok || a != e {
			return fmt.Errorf("%s: expected %v, got %v", path, e, act)
		}
	case string:
		a, ok := act.(string)
		if !ok || a != e {
			return fmt.Errorf("%s: expected %q, got %v", path, e, act)
		}
	case float64:
		a, ok := act.(float64)
		if !ok {
			return fmt.Errorf("%s: expected number %v, got %T", path, e, act)
		}
		if math.IsNaN(a) || math.IsInf(a, 0) {
			return fmt.Errorf("%s: non-finite actual value %v", path, a)
		}
		tol := absTol + relTol*math.Abs(e)
		if math.Abs(a-e) > tol {
			return fmt.Errorf("%s: actual=%.12g expected=%.12g (diff=%.3e > tol=%.3e)", path, a, e, math.Abs(a-e), tol)
		}
	case []any:
		a, ok := act.([]any)
		if !ok {
			return fmt.Errorf("%s: expected array, got %T", path, act)
		}
		if len(a) != len(e) {
			return fmt.Errorf("%s: array length mismatch (%d vs %d)", path, len(a), len(e))
		}
		for i := range e {
			if err := compareJSONValues(fmt.Sprintf("%s[%d]", path, i), e[i], a[i], absTol, relTol); err != nil {
				return err
			}
		}
	case map[string]any:
		a, ok := act.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", path, act)
		}
		if len(a) != len(e) {
			return fmt.Errorf("%s: object key count mismatch (%d vs %d)", path, len(a), len(e))
		}
		for k, ev := range e {
			av, exists := a[k]
			if !exists {
				return fmt.Errorf("%s.%s: missing key in actual", path, k)
			}
			if err := compareJSONValues(path+"."+k, ev, av, absTol, relTol); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%s: unsupported JSON type %T", path, exp)
	}
	return nil
}

// AssertDeterministic runs fn under GOMAXPROCS=1 and GOMAXPROCS=maxProcs and verifies
// bit-exact identical canonical JSON output (guarding against parallel reduction drift).
func AssertDeterministic(fn func() (any, error)) error {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)

	v1, err := fn()
	if err != nil {
		return fmt.Errorf("vv/determinism (GOMAXPROCS=1): %w", err)
	}
	b1, err := CanonicalJSON(v1)
	if err != nil {
		return err
	}

	runtime.GOMAXPROCS(max(2, prev))
	v2, err := fn()
	if err != nil {
		return fmt.Errorf("vv/determinism (GOMAXPROCS=%d): %w", max(2, prev), err)
	}
	b2, err := CanonicalJSON(v2)
	if err != nil {
		return err
	}
	if !bytes.Equal(b1, b2) {
		return fmt.Errorf("vv/determinism: output diverged between GOMAXPROCS=1 and GOMAXPROCS=%d", max(2, prev))
	}
	return nil
}
