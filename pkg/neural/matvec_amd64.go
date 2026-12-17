//go:build amd64 && !purego

package neural

//go:noescape
func hasAVX2FMA() bool

//go:noescape
func hasAVX512F() bool

//go:noescape
func matvecAVX2(w *float64, in *float64, b *float64, out *float64, inDim int, outDim int)

//go:noescape
func matvecAVX2F32W(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int)

//go:noescape
func matvecAVX2F32WAdd(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int)

//go:noescape
func matvecAVX512F32W(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int, addToOut int)

//go:noescape
func siluAVX2(v *float64, n4 int)

var (
	useAVX2FMA = hasAVX2FMA()
	useAVX512F = hasAVX512F()
)

type denseF32W struct {
	InDim  int
	OutDim int
	W      []float32
	B      []float64
}

func makeDenseF32W(d *DenseParams) denseF32W {
	w := make([]float32, len(d.W))
	for i, v := range d.W {
		w[i] = float32(v)
	}
	b := make([]float64, len(d.B))
	copy(b, d.B)
	return denseF32W{InDim: d.InDim, OutDim: d.OutDim, W: w, B: b}
}

func linearF32WInto(d *denseF32W, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	if inDim <= 0 || outDim <= 0 {
		return
	}
	_ = in[inDim-1]
	_ = out[outDim-1]
	_ = d.W[outDim*inDim-1]
	_ = d.B[outDim-1]
	if useAVX512F {
		matvecAVX512F32W(&d.W[0], &in[0], &d.B[0], &out[0], inDim, outDim, 0)
		return
	}
	if useAVX2FMA {
		matvecAVX2F32W(&d.W[0], &in[0], &d.B[0], &out[0], inDim, outDim)
		return
	}
	linearF32WGeneric(d, in, out)
}

func linearF32WAddInto(d *denseF32W, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	if inDim <= 0 || outDim <= 0 {
		return
	}
	_ = in[inDim-1]
	_ = out[outDim-1]
	_ = d.W[outDim*inDim-1]
	_ = d.B[outDim-1]
	if useAVX512F {
		matvecAVX512F32W(&d.W[0], &in[0], &d.B[0], &out[0], inDim, outDim, 1)
		return
	}
	if useAVX2FMA {
		matvecAVX2F32WAdd(&d.W[0], &in[0], &d.B[0], &out[0], inDim, outDim)
		return
	}
	linearF32WAddGeneric(d, in, out)
}

func linearF32WAddGeneric(d *denseF32W, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	for o := 0; o < outDim; o++ {
		row := d.W[o*inDim : (o+1)*inDim]
		sum := d.B[o]
		for i := 0; i < inDim; i++ {
			sum += float64(row[i]) * in[i]
		}
		out[o] += sum
	}
}

func applySiLUFastInPlace(v []float64) bool {
	if !useAVX2FMA || len(v) < 4 {
		return false
	}
	n4 := len(v) &^ 3
	siluAVX2(&v[0], n4)
	if n4 == len(v) {
		return true
	}
	applySiLUScalarInPlace(v[n4:])
	return true
}

func linearF32WGeneric(d *denseF32W, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	for o := 0; o < outDim; o++ {
		row := d.W[o*inDim : (o+1)*inDim]
		sum := d.B[o]
		for i := 0; i < inDim; i++ {
			sum += float64(row[i]) * in[i]
		}
		out[o] = sum
	}
}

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
