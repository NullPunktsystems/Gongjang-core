//go:build !amd64

package swrast

import "unsafe"

const hasAVX2 = false

type flatToneParams struct {
	tintHalf [8]float32
	vibMul   [8]float32
	maxVib   [8]float32
}

type bezelFixedYParams struct {
	tintHalf   [8]float32
	vibScale   [8]float32
	maxVib     [8]float32
	oxScale256 float32
	scaleX256  float32
	maxX256    int32
	bwM1       int32
	riy        uint32
	rty        uint32
}

type bezelGeneralParams struct {
	tintHalf   [8]float32
	vibScale   [8]float32
	maxVib     [8]float32
	oxScale256 float32
	scaleX256  float32
	maxX256    int32
	bwM1       int32
	syScale256 float32
	scaleY256  float32
	maxY256    int32
	bhM1       int32
	bStride    int64
}

func bezelFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n2 int, xStart int, params unsafe.Pointer) {
}

type bezelChromaFixedYParams struct {
	tintHalf   [8]float32
	vibScale   [8]float32
	maxVib     [8]float32
	oxScale256 float32
	scaleX256  float32
	maxX256    int32
	bwM1       int32
	riy        uint32
	rty        uint32
	chromaHalf float32
	chromaFull float32
}

func bezelGeneralRowAVX2(seg, pBase, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer) {
}

func bezelChromaFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer) {
}

func makeFlatToneParams(tintR, tintG, tintB, vibMul, maxVib float32) flatToneParams {
	return flatToneParams{}
}

func downsampleHalfRowAVX2(r0, r1, out unsafe.Pointer, n4 int) {}

func downsampleQuarterRowAVX2(r0, r1, r2, r3, out unsafe.Pointer, n2 int) {}

func kawaseRowAVX2(rC, rM, rP, dst unsafe.Pointer, n8 int) {}

func kawaseRowOffsetAVX2(rC, rMMinus, rMPlus, rPMinus, rPPlus, dst unsafe.Pointer, n8 int) {}

func flatUnitRowAVX2(src, dst unsafe.Pointer, n8 int, params unsafe.Pointer) {}

func flatHalfRowAVX2(rMajor, rMinor, dst unsafe.Pointer, n4Pairs int, params unsafe.Pointer) {}

// StreamCopyBytes falls back to standard copy on non-amd64 architectures.
func StreamCopyBytes(dst, src []byte) {
	copy(dst, src)
}
