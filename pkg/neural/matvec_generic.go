//go:build !amd64 || purego

package neural

func linearIntoFast(d *DenseParams, in, out []float64) {
	linearIntoGeneric(d, in, out)
}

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
	for o := 0; o < outDim; o++ {
		row := d.W[o*inDim : (o+1)*inDim]
		sum := d.B[o]
		for i := 0; i < inDim; i++ {
			sum += float64(row[i]) * in[i]
		}
		out[o] = sum
	}
}

func linearF32WAddInto(d *denseF32W, in, out []float64) {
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

func applySiLUFastInPlace(_ []float64) bool {
	return false
}
