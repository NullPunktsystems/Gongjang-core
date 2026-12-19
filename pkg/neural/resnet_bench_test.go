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

func BenchmarkResNetScalarGradH128B3E5(b *testing.B) {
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
		HiddenDim:    128,
		NumBlocks:    3,
		EnsembleSize: 5,
		Activation:   "silu",
	})
	x := make([]float64, 12)
	for i := range x {
		x[i] = float64(i) * 0.1
	}
	dLoss := []float64{1, -0.5, 0.25, 0, 0.1, -0.2, 0.3, 0.4}
	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for b.Loop() {
		pred, gx := ens.ScalarGrad(x, dLoss)
		sink += pred.Mean[0] + gx[0]
	}
	if sink != sink {
		b.Fatal("NaN")
	}
}

func BenchmarkResNetForwardWithGradH128B3E5(b *testing.B) {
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
		HiddenDim:    128,
		NumBlocks:    3,
		EnsembleSize: 5,
		Activation:   "silu",
	})
	x := make([]float64, 12)
	for i := range x {
		x[i] = float64(i) * 0.1
	}
	dLoss := []float64{1, -0.5, 0.25, 0, 0.1, -0.2, 0.3, 0.4}
	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for b.Loop() {
		pred, jac, gx := ens.ForwardWithGrad(x, dLoss)
		sink += pred.Mean[0] + jac[0][0] + gx[0]
	}
	if sink != sink {
		b.Fatal("NaN")
	}
}
