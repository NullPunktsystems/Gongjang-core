package fleet

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

func makeTestCheckpointGZ(t *testing.T, name string, inDim, outDim int) []byte {
	t.Helper()
	inNames := make([]string, inDim)
	for i := range inNames {
		inNames[i] = "in"
	}
	outNames := make([]string, outDim)
	for i := range outNames {
		outNames[i] = "out"
	}
	ens := neural.NewResNetEnsemble(neural.ResNetConfig{
		Name:         name,
		Version:      "v1",
		InputNames:   inNames,
		OutputNames:  outNames,
		HiddenDim:    8,
		NumBlocks:    1,
		EnsembleSize: 2,
		Seed:         42,
	})
	gz, err := ens.SaveResNetCheckpointGZ()
	if err != nil {
		t.Fatalf("SaveResNetCheckpointGZ: %v", err)
	}
	return gz
}

func TestFleetLazyLoadWarmAndFallback(t *testing.T) {
	fsys := fstest.MapFS{
		"weights/aero_v1.json.gz": &fstest.MapFile{Data: makeTestCheckpointGZ(t, "aero_v1", 4, 2)},
		"weights/pcb_v1.json.gz":  &fstest.MapFile{Data: makeTestCheckpointGZ(t, "pcb_v1", 3, 2)},
	}

	fl := NewFromFS(fsys, "weights",
		ModelSpec{ID: "aero", Domain: "aerospace", Filename: "aero_v1.json.gz", InputDim: 4, OutputDim: 2},
		ModelSpec{ID: "pcb", Domain: "eda", Filename: "pcb_v1.json.gz", InputDim: 3, OutputDim: 2},
		ModelSpec{
			ID:        "thermal_fb",
			Domain:    "thermal",
			Filename:  "missing.json.gz",
			InputDim:  2,
			OutputDim: 1,
			Fallback: func(x []float64) neural.ResNetPrediction {
				return neural.ResNetPrediction{Mean: []float64{x[0] + x[1]}}
			},
		},
		ModelSpec{ID: "untrained", Domain: "test", Filename: "absent.json.gz", InputDim: 2, OutputDim: 1},
	)

	st := fl.Status()
	if len(st) != 4 {
		t.Fatalf("expected 4 statuses, got %d", len(st))
	}
	if !st[0].Loaded || !st[1].Loaded || st[2].Loaded || st[3].Loaded {
		t.Fatalf("unexpected loaded flags: %+v", st)
	}

	pred, fb, err := fl.Predict("aero", []float64{1, 2, 3, 4})
	if err != nil || fb || len(pred.Mean) != 2 {
		t.Fatalf("Predict(aero) failed: pred=%+v fb=%v err=%v", pred, fb, err)
	}

	predFB, fb, err := fl.Predict("thermal_fb", []float64{3.5, 1.5})
	if err != nil || !fb || len(predFB.Mean) != 1 || predFB.Mean[0] != 5.0 {
		t.Fatalf("Predict(thermal_fb) failed: pred=%+v fb=%v err=%v", predFB, fb, err)
	}

	if _, _, err := fl.Predict("untrained", []float64{1, 2}); !errors.Is(err, ErrNotTrained) {
		t.Fatalf("expected ErrNotTrained, got %v", err)
	}

	_, jac, gradX, err := fl.ForwardWithGrad("pcb", []float64{0.5, -0.2, 1.1}, []float64{1.0, 0.0})
	if err != nil || len(jac) != 2 || len(gradX) != 3 {
		t.Fatalf("ForwardWithGrad(pcb) failed: jac=%d gradX=%d err=%v", len(jac), len(gradX), err)
	}

	rep := fl.EvaluateBatch([]BatchRequest{
		{ID: "aero", Input: []float64{1, 2, 3, 4}},
		{ID: "thermal_fb", Input: []float64{2, 3}},
	})
	if rep.TrainedModelsLoaded != 1 || rep.TotalModels != 2 || !rep.UsingFallback {
		t.Fatalf("unexpected BatchReport: %+v", rep)
	}
}
