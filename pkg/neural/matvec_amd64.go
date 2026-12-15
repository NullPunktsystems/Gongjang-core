//go:build amd64 && !purego

package neural

//go:noescape
func hasAVX2FMA() bool

//go:noescape
func matvecAVX2(w *float64, in *float64, b *float64, out *float64, inDim int, outDim int)

var useAVX2FMA = hasAVX2FMA()

func linearIntoFast(d *DenseParams, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	if inDim <= 0 || outDim <= 0 {
		return
	}
	// Bounds proofs before passing raw pointers to assembly.
	_ = in[inDim-1]
	_ = out[outDim-1]
	_ = d.W[outDim*inDim-1]
	_ = d.B[outDim-1]
	if useAVX2FMA {
		matvecAVX2(&d.W[0], &in[0], &d.B[0], &out[0], inDim, outDim)
		return
	}
	linearIntoGeneric(d, in, out)
}
