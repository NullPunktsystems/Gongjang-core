package neural

import (
	"bytes"
	stdgzip "compress/gzip"
	"encoding/json"
	"io"
	"math"
	"sync"
	"testing"
)

func makeBenchResNetEnsemble(hDim, nBlocks, mCount int) *ResNetEnsemble {
	inNames := make([]string, 12)
	for i := range inNames {
		inNames[i] = "x"
	}
	outNames := make([]string, 8)
	for i := range outNames {
		outNames[i] = "y"
	}
	return NewResNetEnsemble(ResNetConfig{
		Name:         "BenchSurrogate-v1",
		Version:      "1.0.0",
		InputNames:   inNames,
		OutputNames:  outNames,
		HiddenDim:    hDim,
		NumBlocks:    nBlocks,
		EnsembleSize: mCount,
		Activation:   "silu",
		Seed:         42,
	})
}

func TestFastLoadResNetExactParityAndRace(t *testing.T) {
	orig := makeBenchResNetEnsemble(128, 3, 5)
	gz, err := orig.SaveResNetCheckpointGZ()
	if err != nil {
		t.Fatalf("SaveResNetCheckpointGZ: %v", err)
	}

	// Reference decode with stdlib compress/gzip + encoding/json.
	sgr, err := stdgzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("stdgzip.NewReader: %v", err)
	}
	rawJSON, err := io.ReadAll(sgr)
	_ = sgr.Close()
	if err != nil {
		t.Fatalf("stdgzip ReadAll: %v", err)
	}
	var refCkpt ResNetCheckpoint
	if err := json.Unmarshal(rawJSON, &refCkpt); err != nil {
		t.Fatalf("stdlib json.Unmarshal: %v", err)
	}
	refEns := &ResNetEnsemble{Checkpoint: refCkpt}

	fastEns, err := LoadResNetCheckpointGZ(gz)
	if err != nil {
		t.Fatalf("LoadResNetCheckpointGZ: %v", err)
	}
	streamEns, err := LoadResNetCheckpointGZReader(bytes.NewReader(gz), len(gz))
	if err != nil {
		t.Fatalf("LoadResNetCheckpointGZReader: %v", err)
	}

	x := make([]float64, 12)
	for i := range x {
		x[i] = float64(i)*0.15 - 0.5
	}
	var refP, fastP, streamP ResNetPrediction
	refEns.PredictInto(x, &refP)
	fastEns.PredictInto(x, &fastP)
	streamEns.PredictInto(x, &streamP)
	for d := range refP.Mean {
		if math.Abs(refP.Mean[d]-fastP.Mean[d]) > 1e-12 {
			t.Fatalf("fast mean[%d] drift: got %v, want %v", d, fastP.Mean[d], refP.Mean[d])
		}
		if math.Abs(refP.Mean[d]-streamP.Mean[d]) > 1e-12 {
			t.Fatalf("stream mean[%d] drift: got %v, want %v", d, streamP.Mean[d], refP.Mean[d])
		}
		if math.Abs(refP.TotalStd[d]-fastP.TotalStd[d]) > 1e-12 {
			t.Fatalf("fast total_std[%d] drift", d)
		}
	}

	// Verify 0 allocs/eval on PredictInto for H=128 B=3 E=5.
	allocs := testing.AllocsPerRun(50, func() {
		fastEns.PredictInto(x, &fastP)
	})
	if allocs != 0 {
		t.Fatalf("PredictInto(H=128) allocs = %v, want 0", allocs)
	}

	// Concurrent cold-load + inference race check.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, lerr := LoadResNetCheckpointGZReader(bytes.NewReader(gz), len(gz))
			if lerr != nil {
				t.Errorf("concurrent load: %v", lerr)
				return
			}
			var p ResNetPrediction
			e.PredictInto(x, &p)
		}()
	}
	wg.Wait()
}

func BenchmarkLoadResNetCheckpointGZ_H128B3E5(b *testing.B) {
	ens := makeBenchResNetEnsemble(128, 3, 5)
	gz, err := ens.SaveResNetCheckpointGZ()
	if err != nil {
		b.Fatal(err)
	}
	b.Run("StdlibGzipJSON", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			gr, err := stdgzip.NewReader(bytes.NewReader(gz))
			if err != nil {
				b.Fatal(err)
			}
			raw, err := io.ReadAll(gr)
			_ = gr.Close()
			if err != nil {
				b.Fatal(err)
			}
			var ck ResNetCheckpoint
			if err := json.Unmarshal(raw, &ck); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("FastLoadFlatSlab", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := LoadResNetCheckpointGZ(gz); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkResNetPredictIntoH128B3E5(b *testing.B) {
	ens := makeBenchResNetEnsemble(128, 3, 5)
	x := make([]float64, 12)
	var pred ResNetPrediction
	ens.PredictInto(x, &pred)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ens.PredictInto(x, &pred)
	}
}
