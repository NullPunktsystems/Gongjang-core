package engpanels

import (
	"context"
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"

	"github.com/NullPunktsystems/Gongjang-core/pkg/equations"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/optim/montecarlo"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func testLayoutCtx() layout.Context {
	var ops op.Ops
	return layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(960, 720)),
	}
}

func TestEquationsPanelDAGCycleAndLayout(t *testing.T) {
	applied := false
	p := NewEquationsPanel(EquationsHooks{
		SeedVariables: func() (map[string]float64, error) {
			return map[string]float64{"base_len": 2.0}, nil
		},
		ApplyToModel: func(g *equations.Graph) (string, error) {
			applied = true
			return "rev-2", nil
		},
	})
	if err := p.SetEquation("derived_len", "0.5 * base_len"); err != nil {
		t.Fatalf("SetEquation: %v", err)
	}
	vals, err := p.Evaluate()
	if err != nil || vals["derived_len"] != 1.0 {
		t.Fatalf("Evaluate = %v, %v", vals, err)
	}
	if err := p.BindTarget("derived_len", "geometry.length"); err != nil {
		t.Fatalf("BindTarget: %v", err)
	}
	rev, err := p.ApplyToModel()
	if err != nil || !applied || rev != "rev-2" {
		t.Fatalf("ApplyToModel = %q, %v (applied=%v)", rev, err, applied)
	}

	// Introduce cycle and confirm cycle detection.
	_ = p.SetEquation("a", "b + 1")
	_ = p.SetEquation("b", "a + 1")
	snap := p.Snapshot()
	if !snap.HasCycle {
		t.Fatal("expected cycle detection")
	}

	th := theme.New()
	if dims := p.Layout(testLayoutCtx(), th); dims.Size.X <= 0 {
		t.Fatalf("EquationsPanel.Layout empty: %v", dims.Size)
	}
}

func TestMaterialsLibrarySectionLayout(t *testing.T) {
	sec := NewMaterialsLibrarySection(MaterialsHooks{})
	th := theme.New()
	if dims := sec.Layout(testLayoutCtx(), th); dims.Size.X <= 0 {
		t.Fatalf("MaterialsLibrarySection.Layout empty: %v", dims.Size)
	}
	if sec.SelectedID() == "" {
		t.Fatal("expected default selected material ID")
	}
}

func TestKinematicsPanelPresetsAndLayout(t *testing.T) {
	p := NewKinematicsPanel(KinematicsHooks{
		SyncModel: func() (string, KinematicsBinding, bool) {
			return "rev-1", KinematicsBinding{
				HasMechanism:  true,
				MechanismID:   "linkage_01",
				HasActuator:   true,
				ActuatorID:    "thruster_01",
				ActuatorCount: 2,
				MaxForceN:     500,
				PrimaryDiaM:   0.3,
				SecondaryDiaM: 0.3,
				BaseMassKg:    25,
			}, true
		},
		EvalMechanism: func(in MechanismSliderInputs) (MechanismMetrics, error) {
			return MechanismMetrics{
				PrimaryAngleDeg: 35.0 * in.PrimaryNorm,
				ProjectedSpanM:  2.0 - 0.5*in.PrimaryNorm,
				AspectRatio:     8.0,
				TotalMassKg:     25.0,
				InertiaDiag:     [3]float64{10, 20, 30},
			}, nil
		},
		EvalVectoring: func(in VectoringSliderInputs, _ MechanismMetrics) (VectoringMetrics, error) {
			return VectoringMetrics{
				UnitDirBody: math3d.Vec3{X: 1},
				ForceBodyN:  math3d.Vec3{X: in.ForceN},
				IsBalanced:  true,
			}, nil
		},
		EvalRotor: func(in RotorSliderInputs) (RotorMetrics, error) {
			return RotorMetrics{
				NetForceN:          220,
				Augmentation:       1.25,
				LipSharePct:        32,
				FigureOfMerit:      0.78,
				CrossoverSpeedMS:   45,
				CoaxTotalForceN:    210,
				CoaxNetTorqueNm:    0.1,
				CoaxBalancedPitchD: 14.5,
			}, nil
		},
	})
	p.ApplyPreset(KinPresetDeployed)
	if p.MechanismSnapshot().PrimaryAngleDeg != 35.0 {
		t.Fatalf("PrimaryAngleDeg = %v, want 35", p.MechanismSnapshot().PrimaryAngleDeg)
	}
	th := theme.New()
	if dims := p.Layout(testLayoutCtx(), th); dims.Size.X <= 0 {
		t.Fatalf("KinematicsPanel.Layout empty: %v", dims.Size)
	}
}

func TestCompositesPanelCLTPlyBookAndLayout(t *testing.T) {
	p := NewCompositesPanel(CompositesHooks{
		DefaultPartID: "panel_skin",
		EvaluateFluidBurn: func(_ ReservoirBoundsConfig, _, _ float64) FluidBurnSummary {
			return FluidBurnSummary{
				FullLiters: 120,
				FullMassKg: 96,
				CGTravelXM: 0.04,
				Steps: []FluidBurnStep{
					{FillFraction: 1.0, VolumeLiters: 120, MassKg: 96},
					{FillFraction: 0.0, VolumeLiters: 0, MassKg: 0},
				},
			}
		},
	})
	p.ExportDir = t.TempDir()
	p.AddPly(0)
	pb, cut, err := p.ExportTDPPlyBook()
	if err != nil {
		t.Fatalf("ExportTDPPlyBook: %v", err)
	}
	if cut.TotalPlies <= 0 || pb.PartNumber == "" {
		t.Fatalf("unexpected ply book output: pb=%+v cut=%+v", pb, cut)
	}
	if p.LastExportPath != filepath.Join(p.ExportDir, "composite_ply_book.json") {
		t.Fatalf("LastExportPath = %q", p.LastExportPath)
	}

	th := theme.New()
	if dims := p.Layout(testLayoutCtx(), th); dims.Size.X <= 0 {
		t.Fatalf("CompositesPanel.Layout empty: %v", dims.Size)
	}
}

func TestAnalysisPanelDiffScriptMonteCarloRace(t *testing.T) {
	p := NewAnalysisPanel(AnalysisHooks{
		CaptureBaseline: func() (string, error) { return "rev-base", nil },
		CompareBaseline: func(ctx context.Context) (*DiffReportSummary, error) {
			return &DiffReportSummary{
				ModifiedCount: 1,
				KPIs:          []DiffKPIRow{{Label: "dMass", Value: "+1.2 kg"}},
				Components:    []DiffComponentRow{{ID: "part_1", Summary: "[MODIFIED] thickness +0.5 mm"}},
			}, nil
		},
		RunScript: func(ctx context.Context, src string, timeout time.Duration) (*ScriptResultSummary, error) {
			return &ScriptResultSummary{
				Columns:             []string{"x", "y"},
				Rows:                []ScriptRow{{Index: 1, Values: map[string]float64{"x": 1, "y": 2}, AssertionsPassed: true}},
				StepsExecuted:       1,
				AllAssertionsPassed: true,
				CSVData:             "x,y\n1,2\n",
				JSONData:            []byte(`{"rows":1}`),
			}, nil
		},
		BuildMonteCarloRun: func(ctx context.Context, params MonteCarloUIParams) (montecarlo.Config, montecarlo.EvalFunc, error) {
			cfg := montecarlo.Config{
				Seed:            params.Seed,
				NumSamples:      16,
				Workers:         2,
				DispersionAxisX: "X (m)",
				DispersionAxisY: "Y (m)",
				Distributions: []montecarlo.ParamDist{
					{Name: "dx", Kind: montecarlo.DistNormalTrunc3Sigma, Mean: 0, Sigma: 1},
				},
			}
			eval := func(_ context.Context, _ int, pm map[string]float64) (montecarlo.TrialOutcome, error) {
				dx := pm["dx"]
				return montecarlo.TrialOutcome{
					Point2D: [2]float64{dx, -0.5 * dx},
					Metrics: map[string]float64{"x_m": dx},
				}, nil
			}
			return cfg, eval, nil
		},
		MCConvergenceKey: "x_m",
		MCMetrics:        []MonteCarloMetricSpec{{Key: "x_m", Label: "Dispersion X", Unit: "m"}},
	})

	if err := p.CaptureCurrentAsBaseline(); err != nil {
		t.Fatalf("CaptureCurrentAsBaseline: %v", err)
	}
	if _, err := p.CompareAgainstBaselineSync(context.Background()); err != nil {
		t.Fatalf("CompareAgainstBaselineSync: %v", err)
	}

	scriptDone := make(chan error, 1)
	p.RunScriptAsync(func(_ *ScriptResultSummary, err error) { scriptDone <- err })
	if err := <-scriptDone; err != nil {
		t.Fatalf("RunScriptAsync: %v", err)
	}
	p.ExportDir = t.TempDir()
	if _, err := p.ExportScriptCSV(); err != nil {
		t.Fatalf("ExportScriptCSV: %v", err)
	}

	mcDone := make(chan error, 1)
	p.RunMonteCarloAsync(func(_ *montecarlo.Report, err error) { mcDone <- err })
	if err := <-mcDone; err != nil {
		t.Fatalf("RunMonteCarloAsync: %v", err)
	}
	if _, ok := p.BuildDispersionPlotSpec(); !ok {
		t.Fatal("expected dispersion plot spec")
	}

	th := theme.New()
	for tab := 0; tab < 3; tab++ {
		p.SetActiveTab(tab)
		if dims := p.Layout(testLayoutCtx(), th); dims.Size.X <= 0 {
			t.Fatalf("AnalysisPanel.Layout(tab=%d) empty: %v", tab, dims.Size)
		}
	}
}

func BenchmarkEquationsEvaluate(b *testing.B) {
	p := NewEquationsPanel(EquationsHooks{
		InitialVars: map[string]float64{"a": 2.0, "b": 3.0},
		InitialEqs:  map[string]string{"c": "a * b + 1", "d": "c * 0.5"},
	})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = p.Evaluate()
	}
}
