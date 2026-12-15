package neural

import "testing"

func benchResNetPredict(b *testing.B, hiddenDim, numBlocks, ensembleSize int) {
	inNames := make([]string, 12)
	for i := range inNames {
		inNames[i] = "x"
	}
	outNames := make([]string, 8)
	for i := range outNames {
		outNames[i] = "y"
	}
	ens := NewResNetEnsemble(ResNetConfig{
		InputNames:   inNames,
		OutputNames:  outNames,
		HiddenDim:    hiddenDim,
		NumBlocks:    numBlocks,
		EnsembleSize: ensembleSize,
		Activation:   "silu",
	})
	x := make([]float64, 12)
	for i := range x {
		x[i] = float64(i) * 0.1
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		pred := ens.Predict(x)
		sink += pred.Mean[0]
	}
	if sink != sink {
		b.Fatal("NaN prediction")
	}
}

func BenchmarkResNetPredictH64B2E5(b *testing.B)  { benchResNetPredict(b, 64, 2, 5) }
func BenchmarkResNetPredictH128B3E5(b *testing.B) { benchResNetPredict(b, 128, 3, 5) }
func BenchmarkResNetPredictH256B3E5(b *testing.B) { benchResNetPredict(b, 256, 3, 5) }
