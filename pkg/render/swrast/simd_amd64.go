//go:build amd64

package swrast

import "unsafe"

var hasAVX2 = cpuidHasAVX2()

type flatToneParams struct {
	tintHalf [8]float32
	vibMul   [8]float32
	maxVib   [8]float32
}

//go:noescape
func cpuidHasAVX2() bool

//go:noescape
func streamCopyAVX2(dst, src unsafe.Pointer, n uintptr)

//go:noescape
func downsampleHalfRowAVX2(r0, r1, out unsafe.Pointer, n4 int)

//go:noescape
func downsampleQuarterRowAVX2(r0, r1, r2, r3, out unsafe.Pointer, n2 int)

//go:noescape
func kawaseRowAVX2(rC, rM, rP, dst unsafe.Pointer, n8 int)

//go:noescape
func kawaseRowOffsetAVX2(rC, rMMinus, rMPlus, rPMinus, rPPlus, dst unsafe.Pointer, n8 int)

//go:noescape
func flatUnitRowAVX2(src, dst unsafe.Pointer, n8 int, params unsafe.Pointer)

//go:noescape
func flatHalfRowAVX2(rMajor, rMinor, dst unsafe.Pointer, n4Pairs int, params unsafe.Pointer)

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

//go:noescape
func bezelFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n2 int, xStart int, params unsafe.Pointer)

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

//go:noescape
func bezelGeneralRowAVX2(seg, pBase, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer)

//go:noescape
func bezelChromaFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer)

func makeFlatToneParams(tintR, tintG, tintB, vibMul, maxVib float32) flatToneParams {
	return flatToneParams{
		tintHalf: [8]float32{
			tintR + 0.5, tintG + 0.5, tintB + 0.5, 255.0,
			tintR + 0.5, tintG + 0.5, tintB + 0.5, 255.0,
		},
		vibMul: [8]float32{vibMul, vibMul, vibMul, 0, vibMul, vibMul, vibMul, 0},
		maxVib: [8]float32{maxVib, maxVib, maxVib, 0, maxVib, maxVib, maxVib, 0},
	}
}

// StreamCopyBytes copies src into dst using non-temporal AVX2 streaming stores
// for large buffers (>= 256 KiB) to avoid Read-For-Ownership cache pollution.
func StreamCopyBytes(dst, src []byte) {
	n := min(len(dst), len(src))
	if n == 0 {
		return
	}
	if !hasAVX2 || n < 256<<10 {
		copy(dst[:n], src[:n])
		return
	}
	dptr := uintptr(unsafe.Pointer(&dst[0]))
	head := int((32 - (dptr & 31)) & 31)
	if head > 0 {
		copy(dst[:head], src[:head])
		dst = dst[head:]
		src = src[head:]
		n -= head
	}
	aligned := n &^ 127
	if aligned > 0 {
		streamCopyAVX2(unsafe.Pointer(&dst[0]), unsafe.Pointer(&src[0]), uintptr(aligned))
	}
	if aligned < n {
		copy(dst[aligned:n], src[aligned:n])
	}
}
