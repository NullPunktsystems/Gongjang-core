package equations

import (
	"errors"
	"strings"
	"testing"
)

func TestParseExprRejectsExcessiveNestingDepthAndSize(t *testing.T) {
	t.Parallel()

	deepParens := strings.Repeat("(", 512) + "1" + strings.Repeat(")", 512)
	if _, err := ParseExpr(deepParens); !errors.Is(err, ErrInvalidExpression) {
		t.Fatalf("VULN-AP-03: ParseExpr accepted 512-deep nested parens (err=%v, want ErrInvalidExpression)", err)
	}

	deepUnary := strings.Repeat("-", 512) + "1"
	if _, err := ParseExpr(deepUnary); !errors.Is(err, ErrInvalidExpression) {
		t.Fatalf("VULN-AP-03: ParseExpr accepted 512-deep unary chain (err=%v, want ErrInvalidExpression)", err)
	}

	oversized := strings.Repeat("1+", 20000) + "1"
	if _, err := ParseExpr(oversized); !errors.Is(err, ErrInvalidExpression) {
		t.Fatalf("VULN-AP-03: ParseExpr accepted oversized expression (err=%v, want ErrInvalidExpression)", err)
	}
}

func FuzzParseExprAndEval(f *testing.F) {
	f.Add("1 + 2 * 3")
	f.Add("sin(deg2rad(45)) + clamp(x, 0, 10)")
	f.Add("(((1 + 2) ^ 3) / (4 - 4))")
	f.Add(strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200))
	f.Add("NaN + Inf")

	env := map[string]float64{"x": 2.5, "y": -1.0}
	f.Fuzz(func(t *testing.T, src string) {
		expr, err := ParseExpr(src)
		if err != nil {
			return
		}
		_, _ = expr.Eval(env)
	})
}
