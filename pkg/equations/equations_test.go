package equations_test

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/equations"
)

func TestMultiLayerTopologicalEvaluationAndLivePropagation(t *testing.T) {
	t.Parallel()

	g := equations.NewGraph()

	// Intentionally register downstream equations before upstream equations to
	// verify true topological sorting rather than insertion-order luck.
	if err := g.SetEquation("sec_span", "sqrt(sec_ar * sec_area)"); err != nil {
		t.Fatalf("SetEquation sec_span: %v", err)
	}
	if err := g.SetEquation("sec_area", "v_h * panel_area * panel_mac / lever_arm"); err != nil {
		t.Fatalf("SetEquation sec_area: %v", err)
	}
	if err := g.SetEquation("lever_arm", "0.45 * main_span"); err != nil {
		t.Fatalf("SetEquation lever_arm: %v", err)
	}
	if err := g.SetEquation("panel_mac", "(2/3) * root_depth * (1 + taper + taper^2) / (1 + taper)"); err != nil {
		t.Fatalf("SetEquation panel_mac: %v", err)
	}
	if err := g.SetEquation("panel_area", "0.5 * (1 + taper) * root_depth * main_span"); err != nil {
		t.Fatalf("SetEquation panel_area: %v", err)
	}
	if err := g.SetEquation("root_depth", "2 * (main_span / aspect_ratio) / (1 + taper)"); err != nil {
		t.Fatalf("SetEquation root_depth: %v", err)
	}
	if err := g.SetEquation("sweep_qc_rad", "atan(tan(deg2rad(sweep_le_deg)) - (1 - taper) / (aspect_ratio * (1 + taper)))"); err != nil {
		t.Fatalf("SetEquation sweep_qc_rad: %v", err)
	}

	mustSetVar(t, g, "main_span", 12.0)
	mustSetVar(t, g, "aspect_ratio", 9.0)
	mustSetVar(t, g, "taper", 0.5)
	mustSetVar(t, g, "v_h", 0.55)
	mustSetVar(t, g, "sec_ar", 4.0)
	mustSetVar(t, g, "sweep_le_deg", 15.0)

	vals, err := g.Evaluate()
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}

	wantArea := 16.0
	wantRoot := 16.0 / 9.0
	wantMAC := (2.0 / 3.0) * wantRoot * (1.75 / 1.5)
	wantLeverArm := 5.4
	wantSecArea := 0.55 * wantArea * wantMAC / wantLeverArm
	wantSecSpan := math.Sqrt(4.0 * wantSecArea)

	assertNear(t, "panel_area", vals["panel_area"], wantArea, 1e-9)
	assertNear(t, "panel_mac", vals["panel_mac"], wantMAC, 1e-9)
	assertNear(t, "lever_arm", vals["lever_arm"], wantLeverArm, 1e-9)
	assertNear(t, "sec_area", vals["sec_area"], wantSecArea, 1e-9)
	assertNear(t, "sec_span", vals["sec_span"], wantSecSpan, 1e-9)

	// Live propagation when upstream main_span changes from 12.0m -> 15.0m.
	updated, err := g.UpdateVariable("main_span", 15.0)
	if err != nil {
		t.Fatalf("UpdateVariable(main_span=15): %v", err)
	}
	wantArea2 := 225.0 / 9.0
	wantRoot2 := 2.0 * (15.0 / 9.0) / 1.5
	wantMAC2 := (2.0 / 3.0) * wantRoot2 * (1.75 / 1.5)
	wantLeverArm2 := 0.45 * 15.0
	wantSecArea2 := 0.55 * wantArea2 * wantMAC2 / wantLeverArm2

	assertNear(t, "updated panel_area", updated["panel_area"], wantArea2, 1e-9)
	assertNear(t, "updated lever_arm", updated["lever_arm"], wantLeverArm2, 1e-9)
	assertNear(t, "updated sec_area", updated["sec_area"], wantSecArea2, 1e-9)
}

func TestBuiltinMathFunctionsAndPrecedence(t *testing.T) {
	t.Parallel()

	expr, err := equations.ParseExpr(
		"clamp(min(10, max(2, -2^2 + 2^3^2 / 128)) + sin(pi/6) + cos(0) + rad2deg(atan2(1, 1)) - 45 + abs(-3) + sqrt(9) + rad2deg(asin(0.5)) + rad2deg(acos(0.5)) - 90 + rad2deg(atan(1)) - 45, 0, 20)",
	)
	if err != nil {
		t.Fatalf("ParseExpr: %v", err)
	}
	got, err := expr.Eval(nil)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	// -2^2 + 2^(3^2)/128 = -4 + 512/128 = 0 -> max(2, 0) = 2 -> min(10, 2) = 2
	// + sin(pi/6)=0.5 + cos(0)=1.0 + 45 - 45 + 3 + 3 + 30 + 60 - 90 + 45 - 45 = 9.5
	assertNear(t, "builtin math expression", got, 9.5, 1e-9)
}

func TestCycleDetection2NodeAnd3Node(t *testing.T) {
	t.Parallel()

	// 2-node cycle: a -> b -> a
	g2 := equations.NewGraph()
	if err := g2.SetEquation("a", "b + 1"); err != nil {
		t.Fatalf("SetEquation a: %v", err)
	}
	if err := g2.SetEquation("b", "2 * a"); err != nil {
		t.Fatalf("SetEquation b: %v", err)
	}
	_, err := g2.Evaluate()
	var ce2 *equations.CycleError
	if !errors.As(err, &ce2) {
		t.Fatalf("expected *CycleError for 2-node cycle, got %v", err)
	}
	want2 := []string{"a", "b", "a"}
	if !reflect.DeepEqual(ce2.Cycle, want2) {
		t.Fatalf("2-node cycle = %v, want %v", ce2.Cycle, want2)
	}

	// 3-node cycle: x -> y -> z -> x
	g3 := equations.NewGraph()
	mustSetVar(t, g3, "k", 2.0)
	_ = g3.SetEquation("y", "z * k")
	_ = g3.SetEquation("z", "x - 1")
	_ = g3.SetEquation("x", "y + 4")

	_, err = g3.TopologicalOrder()
	var ce3 *equations.CycleError
	if !errors.As(err, &ce3) {
		t.Fatalf("expected *CycleError for 3-node cycle, got %v", err)
	}
	want3 := []string{"x", "y", "z", "x"}
	if !reflect.DeepEqual(ce3.Cycle, want3) {
		t.Fatalf("3-node cycle = %v, want %v", ce3.Cycle, want3)
	}
}

func TestUndefinedDivisionByZeroAndNaNRejection(t *testing.T) {
	t.Parallel()

	// Undefined variable
	gUndef := equations.NewGraph()
	_ = gUndef.SetEquation("y", "missing_var * 2")
	if _, err := gUndef.Evaluate(); !errors.Is(err, equations.ErrUndefinedVariable) {
		t.Fatalf("expected ErrUndefinedVariable, got %v", err)
	}

	// Division by zero
	gDiv := equations.NewGraph()
	mustSetVar(t, gDiv, "num", 10.0)
	mustSetVar(t, gDiv, "den", 5.0)
	_ = gDiv.SetEquation("q", "num / (den - 5.0)")
	if _, err := gDiv.Evaluate(); !errors.Is(err, equations.ErrDivisionByZero) {
		t.Fatalf("expected ErrDivisionByZero, got %v", err)
	}

	// Negative power of zero -> division by zero
	gPowZero := equations.NewGraph()
	_ = gPowZero.SetEquation("z", "0 ^ -2")
	if _, err := gPowZero.Evaluate(); !errors.Is(err, equations.ErrDivisionByZero) {
		t.Fatalf("expected ErrDivisionByZero on 0^-2, got %v", err)
	}

	// NaN / Inf rejection on variable assignment and domain violation (sqrt(-1), asin(2))
	gNaN := equations.NewGraph()
	if err := gNaN.SetVariable("bad_nan", math.NaN()); !errors.Is(err, equations.ErrNonFinite) {
		t.Fatalf("expected ErrNonFinite on NaN variable, got %v", err)
	}
	if err := gNaN.SetVariable("bad_inf", math.Inf(1)); !errors.Is(err, equations.ErrNonFinite) {
		t.Fatalf("expected ErrNonFinite on Inf variable, got %v", err)
	}
	mustSetVar(t, gNaN, "neg", -4.0)
	_ = gNaN.SetEquation("bad_sqrt", "sqrt(neg)")
	if _, err := gNaN.Evaluate(); !errors.Is(err, equations.ErrNonFinite) {
		t.Fatalf("expected ErrNonFinite on sqrt(-4), got %v", err)
	}
}

func TestBindingsAndConcurrentGraphAccess(t *testing.T) {
	t.Parallel()

	g := equations.NewGraph()
	mustSetVar(t, g, "span", 3.0)
	mustSetVar(t, g, "width", 0.6)
	_ = g.SetEquation("arm", "0.45 * span")
	_ = g.SetEquation("offset_x", "0.5 + arm")
	_ = g.SetEquation("area", "0.55 * span * width / arm")

	for _, b := range [][2]string{
		{"span", "ref.span"},
		{"offset_x", "parts.secondary.origin.x"},
		{"area", "parts.secondary.area"},
	} {
		if err := g.Bind(b[0], b[1]); err != nil {
			t.Fatalf("Bind %v: %v", b, err)
		}
	}
	if err := g.Bind("span", "bad..path"); !errors.Is(err, equations.ErrInvalidBinding) {
		t.Fatalf("expected ErrInvalidBinding for malformed path, got %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for k := 0; k < 25; k++ {
				v := 3.0 + float64(idx)*0.1 + float64(k)*0.01
				vals, err := g.UpdateVariable("span", v)
				if err != nil {
					t.Errorf("UpdateVariable[%d]: %v", idx, err)
					return
				}
				if math.Abs(vals["arm"]-0.45*vals["span"]) > 1e-9 {
					t.Errorf("inconsistent snapshot: arm=%g span=%g", vals["arm"], vals["span"])
				}
			}
		}(i)
	}
	wg.Wait()
}

func BenchmarkExprEval_TrigAndClamp(b *testing.B) {
	expr, err := equations.ParseExpr("clamp(atan(tan(deg2rad(sweep_deg)) - (1 - taper) / (ar * (1 + taper))) + sqrt(span), 0, 100)")
	if err != nil {
		b.Fatal(err)
	}
	env := map[string]float64{"sweep_deg": 25, "taper": 0.5, "ar": 9, "span": 12}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := expr.Eval(env); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGraphUpdateVariable_CachedTopo(b *testing.B) {
	g := equations.NewGraph()
	_ = g.SetVariable("main_span", 12.0)
	_ = g.SetVariable("aspect_ratio", 9.0)
	_ = g.SetVariable("taper", 0.5)
	_ = g.SetVariable("vol_coeff", 0.65)
	_ = g.SetVariable("sec_ar", 4.5)
	_ = g.SetEquation("root_depth", "2 * (main_span / aspect_ratio) / (1 + taper)")
	_ = g.SetEquation("panel_area", "0.5 * (1 + taper) * root_depth * main_span")
	_ = g.SetEquation("mean_depth", "(2/3) * root_depth * (1 + taper + taper^2) / (1 + taper)")
	_ = g.SetEquation("lever_arm", "0.45 * main_span")
	_ = g.SetEquation("sec_area", "vol_coeff * panel_area * mean_depth / lever_arm")
	_ = g.SetEquation("sec_span", "sqrt(sec_ar * sec_area)")
	if _, err := g.Evaluate(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if _, err := g.UpdateVariable("main_span", 10.0+float64(i%10)*0.5); err != nil {
			b.Fatal(err)
		}
	}
}

func mustSetVar(t *testing.T, g *equations.Graph, name string, val float64) {
	t.Helper()
	if err := g.SetVariable(name, val); err != nil {
		t.Fatalf("SetVariable(%q, %g): %v", name, val, err)
	}
}

func assertNear(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.IsNaN(got) || math.IsInf(got, 0) || math.Abs(got-want) > tol {
		t.Fatalf("%s = %.10g, want %.10g (tol=%g)", label, got, want, tol)
	}
}
