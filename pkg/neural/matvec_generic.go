//go:build !amd64 || purego

package neural

func linearIntoFast(d *DenseParams, in, out []float64) {
	linearIntoGeneric(d, in, out)
}
