package vv_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vv"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vv/report"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vv/visual"
)

func TestCheckScalarAndSlices(t *testing.T) {
	spec := vv.ToleranceSpec{Name: "CL", Unit: "-", AbsTol: 1e-4, RelTol: 0.01}
	if r := vv.CheckScalar(spec, 1.0, 1.002); r.Verdict != vv.VerdictPass {
		t.Fatalf("expected PASS, got %+v", r)
	}
	if r := vv.CheckScalar(spec, 1.0, 1.009); r.Verdict != vv.VerdictWarn {
		t.Fatalf("expected WARN, got %+v", r)
	}
	if r := vv.CheckScalar(spec, 1.0, 1.02); r.Verdict != vv.VerdictFail {
		t.Fatalf("expected FAIL, got %+v", r)
	}
	if r := vv.CheckScalar(spec, 1.0, math.NaN()); r.Verdict != vv.VerdictFail {
		t.Fatalf("expected NaN FAIL, got %+v", r)
	}

	rmse := vv.CheckSliceRMSE("Cp", "-", []float64{0, 1, 2}, []float64{0, 1.01, 1.99}, 0.02)
	if rmse.Verdict != vv.VerdictPass {
		t.Fatalf("expected RMSE PASS, got %+v", rmse)
	}
	l2 := vv.CheckSliceL2("Gamma", "m2/s", []float64{1, 2, 3}, []float64{1, 2, 3.01}, 0.01)
	if l2.Verdict != vv.VerdictPass {
		t.Fatalf("expected L2 PASS, got %+v", l2)
	}
}

func TestRoacheGCIRecoversExactOrder(t *testing.T) {
	// Synthetic 2nd-order converging sequence: f(h) = 1.5 + 0.4 * h^2
	exact := 1.5
	f := func(h float64) float64 { return exact + 0.4*h*h }
	gci, err := vv.ComputeGCI(2.0, f(0.25), f(0.5), f(1.0), 1.25)
	if err != nil {
		t.Fatalf("ComputeGCI: %v", err)
	}
	if math.Abs(gci.ObservedOrderP-2.0) > 1e-12 {
		t.Errorf("expected p=2.0, got %.12f", gci.ObservedOrderP)
	}
	if math.Abs(gci.ExtrapolatedF-exact) > 1e-12 {
		t.Errorf("expected f_ext=%.12f, got %.12f", exact, gci.ExtrapolatedF)
	}
	if !gci.Monotonic {
		t.Errorf("expected monotonic convergence")
	}
	if math.Abs(gci.AsymptoticRatio-1.0) > 0.1 {
		t.Errorf("expected asymptotic ratio ~1.0, got %.4f", gci.AsymptoticRatio)
	}
}

func TestGoldenJSONAndDeterminism(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "golden.json")
	baseline := map[string]any{"cl": 0.500000, "cd": 0.025300, "tags": []string{"crm", "m085"}}
	if err := vv.CompareGoldenJSON(tmp, baseline, vv.GoldenOptions{Update: true}); err != nil {
		t.Fatalf("write golden: %v", err)
	}
	perturbed := map[string]any{"cl": 0.50000001, "cd": 0.025300, "tags": []string{"crm", "m085"}}
	if err := vv.CompareGoldenJSON(tmp, perturbed, vv.GoldenOptions{AbsTol: 1e-9, RelTol: 1e-6}); err != nil {
		t.Fatalf("expected within tolerance: %v", err)
	}
	bad := map[string]any{"cl": 0.52, "cd": 0.025300, "tags": []string{"crm", "m085"}}
	if err := vv.CompareGoldenJSON(tmp, bad, vv.GoldenOptions{AbsTol: 1e-9, RelTol: 1e-6}); err == nil {
		t.Fatalf("expected golden mismatch error")
	}

	if err := vv.AssertDeterministic(func() (any, error) {
		return map[string]float64{"a": 1.25, "b": 3.5}, nil
	}); err != nil {
		t.Fatalf("AssertDeterministic: %v", err)
	}
}

func TestVisualSSIMAndDossier(t *testing.T) {
	makePNG := func(delta uint8) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 32, 32))
		for y := 0; y < 32; y++ {
			for x := 0; x < 32; x++ {
				img.SetRGBA(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 7), B: 120 + delta, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	p0 := makePNG(0)
	resExact, err := visual.ComparePNGBytes(p0, p0, visual.DefaultDiffOptions())
	if err != nil || !resExact.Passed || !resExact.ExactSHA256Match || resExact.SSIM != 1.0 {
		t.Fatalf("exact PNG compare failed: %+v err=%v", resExact, err)
	}

	pBig := makePNG(80)
	resDiff, err := visual.ComparePNGBytes(p0, pBig, visual.DefaultDiffOptions())
	if err != nil {
		t.Fatalf("ComparePNGBytes diff err: %v", err)
	}
	if resDiff.Passed || len(resDiff.DiffHeatmapPNG) == 0 {
		t.Fatalf("expected diff to fail and produce heatmap: %+v", resDiff)
	}

	suite := &vv.Suite{
		Name: "Unit Smoke Suite",
		Cases: []vv.Case{
			{
				ID:        "V-SMOKE-01",
				Name:      "Identity Scalar",
				Subsystem: "pkg/vv",
				Category:  vv.CategoryCodeVerification,
				TargetCAS: vv.CASLevel4,
				Run: func(ctx context.Context) ([]vv.CheckResult, *vv.SolverDiagnostics, error) {
					return []vv.CheckResult{
						vv.CheckScalar(vv.ToleranceSpec{Name: "x", AbsTol: 1e-9}, 1.0, 1.0),
					}, nil, nil
				},
			},
		},
	}
	rep := suite.Run(context.Background())
	if rep.Verdict != vv.VerdictPass || rep.Passed != 1 {
		t.Fatalf("unexpected suite report: %+v", rep)
	}
	md := report.RenderMarkdown(rep)
	if !strings.Contains(md, "V-SMOKE-01") || !strings.Contains(md, "gongjang.vv.report.v1") {
		t.Fatalf("unexpected markdown dossier:\n%s", md)
	}
	js, err := report.RenderJSON(rep)
	if err != nil || len(js) == 0 {
		t.Fatalf("RenderJSON failed: %v", err)
	}
}
