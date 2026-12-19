//go:build amd64

#include "textflag.h"

DATA maskRB<>+0x00(SB)/4, $0x00FF00FF
DATA maskRB<>+0x04(SB)/4, $0x00FF00FF
DATA maskRB<>+0x08(SB)/4, $0x00FF00FF
DATA maskRB<>+0x0C(SB)/4, $0x00FF00FF
DATA maskRB<>+0x10(SB)/4, $0x00FF00FF
DATA maskRB<>+0x14(SB)/4, $0x00FF00FF
DATA maskRB<>+0x18(SB)/4, $0x00FF00FF
DATA maskRB<>+0x1C(SB)/4, $0x00FF00FF
GLOBL maskRB<>(SB), RODATA|NOPTR, $32

DATA constTwo16<>+0x00(SB)/4, $0x00020002
DATA constTwo16<>+0x04(SB)/4, $0x00020002
DATA constTwo16<>+0x08(SB)/4, $0x00020002
DATA constTwo16<>+0x0C(SB)/4, $0x00020002
DATA constTwo16<>+0x10(SB)/4, $0x00020002
DATA constTwo16<>+0x14(SB)/4, $0x00020002
DATA constTwo16<>+0x18(SB)/4, $0x00020002
DATA constTwo16<>+0x1C(SB)/4, $0x00020002
GLOBL constTwo16<>(SB), RODATA|NOPTR, $32

DATA constThree16<>+0x00(SB)/4, $0x00030003
DATA constThree16<>+0x04(SB)/4, $0x00030003
DATA constThree16<>+0x08(SB)/4, $0x00030003
DATA constThree16<>+0x0C(SB)/4, $0x00030003
DATA constThree16<>+0x10(SB)/4, $0x00030003
DATA constThree16<>+0x14(SB)/4, $0x00030003
DATA constThree16<>+0x18(SB)/4, $0x00030003
DATA constThree16<>+0x1C(SB)/4, $0x00030003
GLOBL constThree16<>(SB), RODATA|NOPTR, $32

DATA constMulDiv6<>+0x00(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x04(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x08(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x0C(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x10(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x14(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x18(SB)/4, $0xAAABAAAB
DATA constMulDiv6<>+0x1C(SB)/4, $0xAAABAAAB
GLOBL constMulDiv6<>(SB), RODATA|NOPTR, $32

DATA alphaMask<>+0x00(SB)/4, $0xFF000000
DATA alphaMask<>+0x04(SB)/4, $0xFF000000
DATA alphaMask<>+0x08(SB)/4, $0xFF000000
DATA alphaMask<>+0x0C(SB)/4, $0xFF000000
DATA alphaMask<>+0x10(SB)/4, $0xFF000000
DATA alphaMask<>+0x14(SB)/4, $0xFF000000
DATA alphaMask<>+0x18(SB)/4, $0xFF000000
DATA alphaMask<>+0x1C(SB)/4, $0xFF000000
GLOBL alphaMask<>(SB), RODATA|NOPTR, $32

DATA constEight16<>+0x00(SB)/4, $0x00080008
DATA constEight16<>+0x04(SB)/4, $0x00080008
DATA constEight16<>+0x08(SB)/4, $0x00080008
DATA constEight16<>+0x0C(SB)/4, $0x00080008
DATA constEight16<>+0x10(SB)/4, $0x00080008
DATA constEight16<>+0x14(SB)/4, $0x00080008
DATA constEight16<>+0x18(SB)/4, $0x00080008
DATA constEight16<>+0x1C(SB)/4, $0x00080008
GLOBL constEight16<>(SB), RODATA|NOPTR, $32

DATA permQuarterDwords<>+0x00(SB)/4, $0
DATA permQuarterDwords<>+0x04(SB)/4, $4
DATA permQuarterDwords<>+0x08(SB)/4, $0
DATA permQuarterDwords<>+0x0C(SB)/4, $4
DATA permQuarterDwords<>+0x10(SB)/4, $0
DATA permQuarterDwords<>+0x14(SB)/4, $4
DATA permQuarterDwords<>+0x18(SB)/4, $0
DATA permQuarterDwords<>+0x1C(SB)/4, $4
GLOBL permQuarterDwords<>(SB), RODATA|NOPTR, $32

DATA permEvenDwords<>+0x00(SB)/4, $0
DATA permEvenDwords<>+0x04(SB)/4, $2
DATA permEvenDwords<>+0x08(SB)/4, $4
DATA permEvenDwords<>+0x0C(SB)/4, $6
DATA permEvenDwords<>+0x10(SB)/4, $0
DATA permEvenDwords<>+0x14(SB)/4, $2
DATA permEvenDwords<>+0x18(SB)/4, $4
DATA permEvenDwords<>+0x1C(SB)/4, $6
GLOBL permEvenDwords<>(SB), RODATA|NOPTR, $32

// func cpuidHasAVX2() bool
TEXT ·cpuidHasAVX2(SB), NOSPLIT, $0-1
	MOVL $0, AX
	CPUID
	CMPL AX, $7
	JL   no_avx2

	MOVL $1, AX
	CPUID
	ANDL $0x18000000, CX
	CMPL CX, $0x18000000
	JNE  no_avx2

	XORL CX, CX
	XGETBV
	ANDL $6, AX
	CMPL AX, $6
	JNE  no_avx2

	MOVL $7, AX
	XORL CX, CX
	CPUID
	TESTL $(1<<5), BX
	JZ    no_avx2

	MOVB $1, ret+0(FP)
	RET

no_avx2:
	MOVB $0, ret+0(FP)
	RET

// func streamCopyAVX2(dst, src unsafe.Pointer, n uintptr)
// Precondition: dst is 32-byte aligned, n is a multiple of 128 bytes, n > 0.
TEXT ·streamCopyAVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	SHRQ $7, CX
	JZ   done

loop:
	VMOVDQU  0(SI), Y0
	VMOVDQU  32(SI), Y1
	VMOVDQU  64(SI), Y2
	VMOVDQU  96(SI), Y3
	VMOVNTDQ Y0, 0(DI)
	VMOVNTDQ Y1, 32(DI)
	VMOVNTDQ Y2, 64(DI)
	VMOVNTDQ Y3, 96(DI)
	ADDQ $128, SI
	ADDQ $128, DI
	DECQ CX
	JNZ  loop

	SFENCE
	VZEROUPPER

done:
	RET

// func downsampleHalfRowAVX2(r0, r1, out unsafe.Pointer, n4 int)
// Processes n4*4 output pixels (n4*8 source pixels per row). Bit-exact (sum+2)>>2.
TEXT ·downsampleHalfRowAVX2(SB), NOSPLIT, $0-32
	MOVQ r0+0(FP), SI
	MOVQ r1+8(FP), DX
	MOVQ out+16(FP), DI
	MOVQ n4+24(FP), CX
	TESTQ CX, CX
	JLE  ds_done

	VMOVDQU maskRB<>(SB), Y8
	VMOVDQU constTwo16<>(SB), Y9
	VMOVDQU permEvenDwords<>(SB), Y10
	VMOVDQU alphaMask<>(SB), X11

ds_loop:
	VMOVDQU 0(SI), Y0
	VMOVDQU 0(DX), Y1

	// RB 16-bit vertical sum
	VPAND  Y8, Y0, Y2
	VPAND  Y8, Y1, Y3
	VPADDW Y3, Y2, Y2

	// GA 16-bit vertical sum (high byte shifted down -> zero high bits)
	VPSRLW $8, Y0, Y4
	VPSRLW $8, Y1, Y5
	VPADDW Y5, Y4, Y4

	// Horizontal pair sum (adjacent 32-bit pixels in each 64-bit qword)
	VPSRLQ $32, Y2, Y3
	VPADDW Y3, Y2, Y2
	VPADDW Y9, Y2, Y2
	VPSRLW $2, Y2, Y2

	VPSRLQ $32, Y4, Y5
	VPADDW Y5, Y4, Y4
	VPADDW Y9, Y4, Y4
	VPSRLW $2, Y4, Y4
	VPSLLW $8, Y4, Y4

	VPOR    Y4, Y2, Y2
	VPERMD  Y2, Y10, Y2
	VPOR    X11, X2, X2
	VMOVDQU X2, 0(DI)

	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $16, DI
	DECQ CX
	JNZ  ds_loop

	VZEROUPPER

ds_done:
	RET

// func kawaseRowAVX2(rC, rM, rP, dst unsafe.Pointer, n8 int)
// Processes n8*8 pixels per call. Bit-exact ((2*c + mm + mp + pm + pp + 3) * 43691) >> 18.
TEXT ·kawaseRowAVX2(SB), NOSPLIT, $0-40
	MOVQ rC+0(FP), SI
	MOVQ rM+8(FP), DX
	MOVQ rP+16(FP), R8
	MOVQ dst+24(FP), DI
	MOVQ n8+32(FP), CX
	TESTQ CX, CX
	JLE  kw_done

	VMOVDQU maskRB<>(SB), Y10
	VMOVDQU constThree16<>(SB), Y11
	VMOVDQU constMulDiv6<>(SB), Y12
	VMOVDQU alphaMask<>(SB), Y13

kw_loop:
	VMOVDQU 0(SI), Y0    // c
	VMOVDQU -4(DX), Y1   // mm
	VMOVDQU 4(DX), Y2    // mp
	VMOVDQU -4(R8), Y3   // pm
	VMOVDQU 4(R8), Y4    // pp

	// RB channel sum: 2*c + mm + mp + pm + pp + 3
	VPAND  Y10, Y0, Y5
	VPADDW Y5, Y5, Y5
	VPAND  Y10, Y1, Y6
	VPADDW Y6, Y5, Y5
	VPAND  Y10, Y2, Y6
	VPADDW Y6, Y5, Y5
	VPAND  Y10, Y3, Y6
	VPADDW Y6, Y5, Y5
	VPAND  Y10, Y4, Y6
	VPADDW Y6, Y5, Y5
	VPADDW Y11, Y5, Y5
	VPMULHUW Y12, Y5, Y5
	VPSRLW $2, Y5, Y5

	// GA channel sum
	VPSRLW $8, Y0, Y7
	VPADDW Y7, Y7, Y7
	VPSRLW $8, Y1, Y6
	VPADDW Y6, Y7, Y7
	VPSRLW $8, Y2, Y6
	VPADDW Y6, Y7, Y7
	VPSRLW $8, Y3, Y6
	VPADDW Y6, Y7, Y7
	VPSRLW $8, Y4, Y6
	VPADDW Y6, Y7, Y7
	VPADDW Y11, Y7, Y7
	VPMULHUW Y12, Y7, Y7
	VPSRLW $2, Y7, Y7
	VPSLLW $8, Y7, Y7

	VPOR    Y7, Y5, Y5
	VPOR    Y13, Y5, Y5
	VMOVDQU Y5, 0(DI)

	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $32, R8
	ADDQ $32, DI
	DECQ CX
	JNZ  kw_loop

	VZEROUPPER

kw_done:
	RET

// func downsampleQuarterRowAVX2(r0, r1, r2, r3, out unsafe.Pointer, n2 int)
// Processes n2*2 output pixels (n2*8 source pixels per row across 4 rows). Bit-exact (sum+8)>>4.
TEXT ·downsampleQuarterRowAVX2(SB), NOSPLIT, $0-48
	MOVQ r0+0(FP), SI
	MOVQ r1+8(FP), DX
	MOVQ r2+16(FP), R8
	MOVQ r3+24(FP), R9
	MOVQ out+32(FP), DI
	MOVQ n2+40(FP), CX
	TESTQ CX, CX
	JLE  dq_done

	VMOVDQU maskRB<>(SB), Y10
	VMOVDQU constEight16<>(SB), Y11
	VMOVDQU permQuarterDwords<>(SB), Y12
	VMOVDQU alphaMask<>(SB), X13

dq_loop:
	VMOVDQU 0(SI), Y0
	VMOVDQU 0(DX), Y1
	VMOVDQU 0(R8), Y2
	VMOVDQU 0(R9), Y3

	// RB 16-bit vertical sum across 4 rows
	VPAND  Y10, Y0, Y4
	VPAND  Y10, Y1, Y5
	VPADDW Y5, Y4, Y4
	VPAND  Y10, Y2, Y5
	VPADDW Y5, Y4, Y4
	VPAND  Y10, Y3, Y5
	VPADDW Y5, Y4, Y4

	// GA 16-bit vertical sum across 4 rows
	VPSRLW $8, Y0, Y6
	VPSRLW $8, Y1, Y7
	VPADDW Y7, Y6, Y6
	VPSRLW $8, Y2, Y7
	VPADDW Y7, Y6, Y6
	VPSRLW $8, Y3, Y7
	VPADDW Y7, Y6, Y6

	// Horizontal 4-pixel sum within each 128-bit lane
	VPSRLQ  $32, Y4, Y5
	VPADDW  Y5, Y4, Y4
	VPSRLDQ $8, Y4, Y5
	VPADDW  Y5, Y4, Y4
	VPADDW  Y11, Y4, Y4
	VPSRLW  $4, Y4, Y4

	VPSRLQ  $32, Y6, Y7
	VPADDW  Y7, Y6, Y6
	VPSRLDQ $8, Y6, Y7
	VPADDW  Y7, Y6, Y6
	VPADDW  Y11, Y6, Y6
	VPSRLW  $4, Y6, Y6
	VPSLLW  $8, Y6, Y6

	VPOR    Y6, Y4, Y4
	VPERMD  Y4, Y12, Y4
	VPOR    X13, X4, X4
	VMOVQ   X4, 0(DI)

	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $32, R8
	ADDQ $32, R9
	ADDQ $8, DI
	DECQ CX
	JNZ  dq_loop

	VZEROUPPER

dq_done:
	RET

// func kawaseRowOffsetAVX2(rC, rMMinus, rMPlus, rPMinus, rPPlus, dst unsafe.Pointer, n8 int)
// Processes n8*8 pixels per call for arbitrary Kawase offset. Bit-exact ((2*c + mm + mp + pm + pp + 3) * 43691) >> 18.
TEXT ·kawaseRowOffsetAVX2(SB), NOSPLIT, $0-56
	MOVQ rC+0(FP), SI
	MOVQ rMMinus+8(FP), DX
	MOVQ rMPlus+16(FP), R8
	MOVQ rPMinus+24(FP), R9
	MOVQ rPPlus+32(FP), R10
	MOVQ dst+40(FP), DI
	MOVQ n8+48(FP), CX
	TESTQ CX, CX
	JLE  kwo_done

	VMOVDQU maskRB<>(SB), Y11
	VMOVDQU constThree16<>(SB), Y12
	VMOVDQU constMulDiv6<>(SB), Y13
	VMOVDQU alphaMask<>(SB), Y14

kwo_loop:
	VMOVDQU 0(SI), Y0    // c
	VMOVDQU 0(DX), Y1    // mm
	VMOVDQU 0(R8), Y2    // mp
	VMOVDQU 0(R9), Y3    // pm
	VMOVDQU 0(R10), Y4   // pp

	// RB channel sum: 2*c + mm + mp + pm + pp + 3
	VPAND    Y11, Y0, Y5
	VPADDW   Y5, Y5, Y5
	VPAND    Y11, Y1, Y6
	VPADDW   Y6, Y5, Y5
	VPAND    Y11, Y2, Y6
	VPADDW   Y6, Y5, Y5
	VPAND    Y11, Y3, Y6
	VPADDW   Y6, Y5, Y5
	VPAND    Y11, Y4, Y6
	VPADDW   Y6, Y5, Y5
	VPADDW   Y12, Y5, Y5
	VPMULHUW Y13, Y5, Y5
	VPSRLW   $2, Y5, Y5

	// GA channel sum
	VPSRLW   $8, Y0, Y7
	VPADDW   Y7, Y7, Y7
	VPSRLW   $8, Y1, Y6
	VPADDW   Y6, Y7, Y7
	VPSRLW   $8, Y2, Y6
	VPADDW   Y6, Y7, Y7
	VPSRLW   $8, Y3, Y6
	VPADDW   Y6, Y7, Y7
	VPSRLW   $8, Y4, Y6
	VPADDW   Y6, Y7, Y7
	VPADDW   Y12, Y7, Y7
	VPMULHUW Y13, Y7, Y7
	VPSRLW   $2, Y7, Y7
	VPSLLW   $8, Y7, Y7

	VPOR    Y7, Y5, Y5
	VPOR    Y14, Y5, Y5
	VMOVDQU Y5, 0(DI)

	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $32, R8
	ADDQ $32, R9
	ADDQ $32, R10
	ADDQ $32, DI
	DECQ CX
	JNZ  kwo_loop

	VZEROUPPER

kwo_done:
	RET

// func flatUnitRowAVX2(src, dst unsafe.Pointer, n8 int, params unsafe.Pointer)
// Processes n8*8 RGBA pixels per call.
// params layout: [0..31]=tintHalf, [32..63]=vibMul, [64..95]=maxVib
TEXT ·flatUnitRowAVX2(SB), NOSPLIT, $0-32
	MOVQ src+0(FP), SI
	MOVQ dst+8(FP), DI
	MOVQ n8+16(FP), CX
	MOVQ params+24(FP), R8
	TESTQ CX, CX
	JLE  fu_done

	VMOVUPS 0(R8), Y8    // tintHalf
	VMOVUPS 32(R8), Y9   // vibMul
	VMOVUPS 64(R8), Y10  // maxVib
	VMOVDQU alphaMask<>(SB), Y11

fu_loop:
	VPMOVZXBD 0(SI), Y0
	VPMOVZXBD 8(SI), Y1
	VPMOVZXBD 16(SI), Y2
	VPMOVZXBD 24(SI), Y3

	VCVTDQ2PS Y0, Y0
	VCVTDQ2PS Y1, Y1
	VCVTDQ2PS Y2, Y2
	VCVTDQ2PS Y3, Y3

	VMULPS Y9, Y0, Y0
	VMULPS Y9, Y1, Y1
	VMULPS Y9, Y2, Y2
	VMULPS Y9, Y3, Y3

	VMINPS Y10, Y0, Y0
	VMINPS Y10, Y1, Y1
	VMINPS Y10, Y2, Y2
	VMINPS Y10, Y3, Y3

	VADDPS Y8, Y0, Y0
	VADDPS Y8, Y1, Y1
	VADDPS Y8, Y2, Y2
	VADDPS Y8, Y3, Y3

	VCVTTPS2DQ Y0, Y0
	VCVTTPS2DQ Y1, Y1
	VCVTTPS2DQ Y2, Y2
	VCVTTPS2DQ Y3, Y3

	VPACKUSDW Y1, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VPACKUSDW Y3, Y2, Y2
	VPERMQ    $0xD8, Y2, Y2

	VPACKUSWB Y2, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VPOR      Y11, Y0, Y0
	VMOVDQU   Y0, 0(DI)

	ADDQ $32, SI
	ADDQ $32, DI
	DECQ CX
	JNZ  fu_loop

	VZEROUPPER

fu_done:
	RET

// func flatHalfRowAVX2(rMajor, rMinor, dst unsafe.Pointer, n4Pairs int, params unsafe.Pointer)
// Processes n4Pairs*4 source half-res pairs -> n4Pairs*8 output RGBA pixels (32 bytes/iter).
// rMajor has vertical weight 3, rMinor has vertical weight 1.
// params layout: [0..31]=tintHalf, [32..63]=vibMulDiv16, [64..95]=maxVib
TEXT ·flatHalfRowAVX2(SB), NOSPLIT, $0-40
	MOVQ rMajor+0(FP), SI
	MOVQ rMinor+8(FP), DX
	MOVQ dst+16(FP), DI
	MOVQ n4Pairs+24(FP), CX
	MOVQ params+32(FP), R8
	TESTQ CX, CX
	JLE  fh_done

	VMOVUPS 0(R8), Y8    // tintHalf
	VMOVUPS 32(R8), Y9   // vibMulDiv16
	VMOVUPS 64(R8), Y10  // maxVib
	VMOVDQU alphaMask<>(SB), Y11

fh_loop:
	// Load 4 half-res pixels at k..k+3 and k+1..k+4 from rMajor and rMinor
	VPMOVZXBW 0(SI), Y0   // a0 = [p0,p1 | p2,p3] (u16)
	VPMOVZXBW 4(SI), Y1   // a1 = [p1,p2 | p3,p4] (u16)
	VPMOVZXBW 0(DX), Y2   // b0 = [q0,q1 | q2,q3] (u16)
	VPMOVZXBW 4(DX), Y3   // b1 = [q1,q2 | q3,q4] (u16)

	// Vertical blend: v0 = 3*a0 + b0, v1 = 3*a1 + b1
	VPSLLW $1, Y0, Y4
	VPADDW Y0, Y4, Y4
	VPADDW Y2, Y4, Y4     // Y4 = v0

	VPSLLW $1, Y1, Y5
	VPADDW Y1, Y5, Y5
	VPADDW Y3, Y5, Y5     // Y5 = v1

	// Horizontal blend: sum = v0 + v1; ev = sum + 2*v0; od = sum + 2*v1
	VPADDW Y5, Y4, Y6     // sum
	VPSLLW $1, Y4, Y4
	VPADDW Y6, Y4, Y4     // Y4 = ev [e0,e1 | e2,e3]
	VPSLLW $1, Y5, Y5
	VPADDW Y6, Y5, Y5     // Y5 = od [o0,o1 | o2,o3]

	// Interleave even/odd 64-bit pixels:
	// Y6 = [e0,o0 | e2,o2], Y7 = [e1,o1 | e3,o3]
	VPUNPCKLQDQ Y5, Y4, Y6
	VPUNPCKHQDQ Y5, Y4, Y7

	// Expand to 32-bit int -> float32 (2 pixels per YMM)
	VPMOVZXWD X6, Y0                // [e0 | o0] = px 0,1
	VPMOVZXWD X7, Y1                // [e1 | o1] = px 2,3
	VEXTRACTI128 $1, Y6, X2
	VPMOVZXWD X2, Y2                // [e2 | o2] = px 4,5
	VEXTRACTI128 $1, Y7, X3
	VPMOVZXWD X3, Y3                // [e3 | o3] = px 6,7

	VCVTDQ2PS Y0, Y0
	VCVTDQ2PS Y1, Y1
	VCVTDQ2PS Y2, Y2
	VCVTDQ2PS Y3, Y3

	VMULPS Y9, Y0, Y0
	VMULPS Y9, Y1, Y1
	VMULPS Y9, Y2, Y2
	VMULPS Y9, Y3, Y3

	VMINPS Y10, Y0, Y0
	VMINPS Y10, Y1, Y1
	VMINPS Y10, Y2, Y2
	VMINPS Y10, Y3, Y3

	VADDPS Y8, Y0, Y0
	VADDPS Y8, Y1, Y1
	VADDPS Y8, Y2, Y2
	VADDPS Y8, Y3, Y3

	VCVTTPS2DQ Y0, Y0
	VCVTTPS2DQ Y1, Y1
	VCVTTPS2DQ Y2, Y2
	VCVTTPS2DQ Y3, Y3

	VPACKUSDW Y1, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VPACKUSDW Y3, Y2, Y2
	VPERMQ    $0xD8, Y2, Y2

	VPACKUSWB Y2, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VPOR      Y11, Y0, Y0
	VMOVDQU   Y0, 0(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $32, DI
	DECQ CX
	JNZ  fh_loop

	VZEROUPPER

fh_done:
	RET

// func bezelFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n2 int, xStart int, params unsafe.Pointer)
// Processes n2*2 consecutive opaque, non-chroma, dy==0 bezel pixels (stride 32 bytes in seg).
// params layout:
//   0..31:   tintHalf [8]float32
//   32..63:  vibScale [8]float32
//   64..95:  maxVib   [8]float32
//   96:      oxScale256 float32
//   100:     scaleX256  float32
//   104:     maxX256    int32
//   108:     bwM1       int32
//   112:     riy        uint32
//   116:     rty        uint32
TEXT ·bezelFixedYRowAVX2(SB), NOSPLIT, $0-56
	MOVQ seg+0(FP), SI
	MOVQ row0+8(FP), R8
	MOVQ row1+16(FP), R9
	MOVQ dst+24(FP), DI
	MOVQ n2+32(FP), CX
	MOVQ xStart+40(FP), R10
	MOVQ params+48(FP), R11
	TESTQ CX, CX
	JLE  bz_done

	VMOVUPS 0(R11), Y8      // tintHalf
	VMOVUPS 32(R11), Y9     // vibScale
	VMOVUPS 64(R11), Y10    // maxVib
	VMOVSS  96(R11), X11    // oxScale256
	VMOVSS  100(R11), X12   // scaleX256
	MOVL    104(R11), R12   // maxX256
	MOVL    108(R11), R13   // bwM1
	SHLL    $2, R13         // bwM1 * 4
	VPBROADCASTD 112(R11), X13 // riy (4x u32)
	VPBROADCASTD 116(R11), X14 // rty (4x u32)
	VMOVDQU alphaMask<>(SB), X15

bz_loop:
	// --- Pixel 0 ---
	VCVTSI2SSL R10, X0, X0
	VADDSS     0(SI), X0, X0    // x + bp0.dx
	VMULSS     X12, X0, X0      // * scaleX256
	VADDSS     X11, X0, X0      // + oxScale256
	VCVTTSS2SI X0, AX           // fx256_0 (int32 in AX)

	TESTL AX, AX
	JLE   bz_p0_zero
	CMPL  AX, R12
	JGE   bz_p0_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX                // off0 = (fx>>8)*4
	ANDL  $0xFF, AX             // tx
	MOVL  $256, DX
	SUBL  AX, DX                // ix = 256 - tx
	MOVQ  (R8)(BX*1), X1        // [p00, p10]
	MOVQ  (R9)(BX*1), X2        // [p01, p11]
	JMP   bz_p0_blend

bz_p0_zero:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  0(R8), X1
	MOVL  0(R9), X2
	JMP   bz_p0_blend

bz_p0_max:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  (R8)(R13*1), X1
	MOVL  (R9)(R13*1), X2

bz_p0_blend:
	// X1 = [p00, p10], X2 = [p01, p11]
	VPMOVZXBW X1, X1            // [p00(4 u16), p10(4 u16)]
	VPMOVZXBW X2, X2            // [p01(4 u16), p11(4 u16)]
	VPSRLDQ   $8, X1, X3        // [p10(4 u16), 0]
	VPSRLDQ   $8, X2, X4        // [p11(4 u16), 0]
	VMOVD     DX, X5
	VPBROADCASTW X5, X5         // ix
	VMOVD     AX, X6
	VPBROADCASTW X6, X6         // tx
	VPMULLW   X5, X1, X1        // p00*ix
	VPMULLW   X6, X3, X3        // p10*tx
	VPADDW    X3, X1, X1        // h0 (u16)
	VPMULLW   X5, X2, X2        // p01*ix
	VPMULLW   X6, X4, X4        // p11*tx
	VPADDW    X4, X2, X2        // h1 (u16)
	VPMOVZXWD X1, X1            // h0 (u32)
	VPMOVZXWD X2, X2            // h1 (u32)
	VPMULLD   X13, X1, X1       // h0*riy
	VPMULLD   X14, X2, X2       // h1*rty
	VPADDD    X2, X1, X0        // X0 = pixel 0 RGBA*65536 (i32)

	// --- Pixel 1 ---
	LEAL       1(R10), R14
	VCVTSI2SSL R14, X1, X1
	VADDSS     32(SI), X1, X1   // (x+1) + bp1.dx
	VMULSS     X12, X1, X1
	VADDSS     X11, X1, X1
	VCVTTSS2SI X1, AX           // fx256_1

	TESTL AX, AX
	JLE   bz_p1_zero
	CMPL  AX, R12
	JGE   bz_p1_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX
	ANDL  $0xFF, AX
	MOVL  $256, DX
	SUBL  AX, DX
	MOVQ  (R8)(BX*1), X1
	MOVQ  (R9)(BX*1), X2
	JMP   bz_p1_blend

bz_p1_zero:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  0(R8), X1
	MOVL  0(R9), X2
	JMP   bz_p1_blend

bz_p1_max:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  (R8)(R13*1), X1
	MOVL  (R9)(R13*1), X2

bz_p1_blend:
	VPMOVZXBW X1, X1
	VPMOVZXBW X2, X2
	VPSRLDQ   $8, X1, X3
	VPSRLDQ   $8, X2, X4
	VMOVD     DX, X5
	VPBROADCASTW X5, X5
	VMOVD     AX, X6
	VPBROADCASTW X6, X6
	VPMULLW   X5, X1, X1
	VPMULLW   X6, X3, X3
	VPADDW    X3, X1, X1
	VPMULLW   X5, X2, X2
	VPMULLW   X6, X4, X4
	VPADDW    X4, X2, X2
	VPMOVZXWD X1, X1
	VPMOVZXWD X2, X2
	VPMULLD   X13, X1, X1
	VPMULLD   X14, X2, X2
	VPADDD    X2, X1, X1        // X1 = pixel 1 RGBA*65536 (i32)

	// Combine pixel 0 (low 128) + pixel 1 (high 128) into Y0
	VINSERTI128 $1, X1, Y0, Y0
	VCVTDQ2PS   Y0, Y0
	VMULPS      Y9, Y0, Y0      // * vibScale
	VMINPS      Y10, Y0, Y0     // min(..., maxVib)
	VADDPS      Y8, Y0, Y0      // + tintHalf

	// Add [addR, addG, addB, cov] (alpha gets overwritten with 0xFF)
	VMOVUPS     8(SI), X3
	VMOVUPS     40(SI), X4
	VINSERTF128 $1, X4, Y3, Y3
	VADDPS      Y3, Y0, Y0

	VCVTTPS2DQ  Y0, Y0
	VPACKUSDW   Y0, Y0, Y0
	VPERMQ      $0xD8, Y0, Y0
	VPACKUSWB   Y0, Y0, Y0
	VPOR        X15, X0, X0
	MOVQ        X0, 0(DI)

	ADDQ $64, SI
	ADDQ $8, DI
	ADDQ $2, R10
	DECQ CX
	JNZ  bz_loop

	VZEROUPPER

bz_done:
	RET

// func bezelGeneralRowAVX2(seg, pBase, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer)
// Processes n consecutive opaque, non-chroma bezel pixels with arbitrary (dx, dy) (stride 32 bytes in seg).
// params layout (bezelGeneralParams):
//   0..31:   tintHalf [8]float32
//   32..63:  vibScale [8]float32
//   64..95:  maxVib   [8]float32
//   96:      oxScale256 float32
//   100:     scaleX256  float32
//   104:     maxX256    int32
//   108:     bwM1       int32
//   112:     syScale256 float32   // (sy*scaleY - 0.5)*256
//   116:     scaleY256  float32   // scaleY*256
//   120:     maxY256    int32
//   124:     bhM1       int32
//   128:     bStride    int64
TEXT ·bezelGeneralRowAVX2(SB), NOSPLIT, $0-48
	MOVQ seg+0(FP), SI
	MOVQ pBase+8(FP), R8
	MOVQ dst+16(FP), DI
	MOVQ n+24(FP), CX
	MOVQ xStart+32(FP), R10
	MOVQ params+40(FP), R11
	TESTQ CX, CX
	JLE  bg_done

	VMOVUPS 0(R11), X8      // tintHalf (4x f32)
	VMOVUPS 32(R11), X9     // vibScale (4x f32)
	VMOVUPS 64(R11), X10    // maxVib   (4x f32)
	VMOVSS  96(R11), X11    // oxScale256
	VMOVSS  100(R11), X12   // scaleX256
	VMOVSS  112(R11), X13   // syScale256
	VMOVSS  116(R11), X14   // scaleY256
	VMOVDQU alphaMask<>(SB), X15
	MOVQ    128(R11), R9    // bStride

bg_loop:
	// Compute fy256 -> row0 (R12), row1 (R13), iy (R14D), ty (R15D)
	VMOVSS     4(SI), X0        // bp.dy
	VMULSS     X14, X0, X0      // dy * scaleY256
	VADDSS     X13, X0, X0      // + syScale256
	VCVTTSS2SI X0, AX           // fy256

	TESTL AX, AX
	JLE   bg_y_zero
	CMPL  AX, 120(R11)          // maxY256
	JGE   bg_y_max
	MOVL  AX, BX
	SHRL  $8, BX                // y0
	ANDL  $0xFF, AX             // ty
	MOVL  AX, R15
	MOVL  $256, R14
	SUBL  AX, R14               // iy = 256 - ty
	IMULQ R9, BX
	LEAQ  (R8)(BX*1), R12       // row0
	LEAQ  (R12)(R9*1), R13      // row1
	JMP   bg_x

bg_y_zero:
	XORL  R15, R15
	MOVL  $256, R14
	MOVQ  R8, R12
	MOVQ  R8, R13
	JMP   bg_x

bg_y_max:
	XORL  R15, R15
	MOVL  $256, R14
	MOVL  124(R11), BX          // bhM1
	IMULQ R9, BX
	LEAQ  (R8)(BX*1), R12
	MOVQ  R12, R13

bg_x:
	VCVTSI2SSL R10, X0, X0
	VADDSS     0(SI), X0, X0    // x + bp.dx
	VMULSS     X12, X0, X0      // * scaleX256
	VADDSS     X11, X0, X0      // + oxScale256
	VCVTTSS2SI X0, AX           // fx256

	TESTL AX, AX
	JLE   bg_x_zero
	CMPL  AX, 104(R11)          // maxX256
	JGE   bg_x_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX
	ANDL  $0xFF, AX             // tx
	MOVL  $256, DX
	SUBL  AX, DX                // ix = 256 - tx
	MOVQ  (R12)(BX*1), X1       // [p00, p10]
	MOVQ  (R13)(BX*1), X2       // [p01, p11]
	JMP   bg_blend

bg_x_zero:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  0(R12), X1
	MOVL  0(R13), X2
	JMP   bg_blend

bg_x_max:
	XORL  AX, AX
	MOVL  $256, DX
	MOVL  108(R11), BX          // bwM1
	SHLL  $2, BX
	MOVL  (R12)(BX*1), X1
	MOVL  (R13)(BX*1), X2

bg_blend:
	VPMOVZXBW X1, X1
	VPMOVZXBW X2, X2
	VPSRLDQ   $8, X1, X3
	VPSRLDQ   $8, X2, X4
	VMOVD     DX, X5
	VPBROADCASTW X5, X5
	VMOVD     AX, X6
	VPBROADCASTW X6, X6
	VPMULLW   X5, X1, X1
	VPMULLW   X6, X3, X3
	VPADDW    X3, X1, X1
	VPMULLW   X5, X2, X2
	VPMULLW   X6, X4, X4
	VPADDW    X4, X2, X2
	VPMOVZXWD X1, X1
	VPMOVZXWD X2, X2
	VMOVD     R14, X5
	VPBROADCASTD X5, X5         // iy
	VMOVD     R15, X6
	VPBROADCASTD X6, X6         // ty
	VPMULLD   X5, X1, X1
	VPMULLD   X6, X2, X2
	VPADDD    X2, X1, X0

	VCVTDQ2PS  X0, X0
	VMULPS     X9, X0, X0
	VMINPS     X10, X0, X0
	VADDPS     X8, X0, X0
	VMOVUPS    8(SI), X3        // [addR, addG, addB, cov]
	VADDPS     X3, X0, X0
	VCVTTPS2DQ X0, X0
	VPACKUSDW  X0, X0, X0
	VPACKUSWB  X0, X0, X0
	VPOR       X15, X0, X0
	MOVL       X0, 0(DI)

	ADDQ $32, SI
	ADDQ $4, DI
	INCQ R10
	DECQ CX
	JNZ  bg_loop

	VZEROUPPER

bg_done:
	RET

// func bezelChromaFixedYRowAVX2(seg, row0, row1, dst unsafe.Pointer, n int, xStart int, params unsafe.Pointer)
// Processes n consecutive opaque, chroma-bend, dy==0 bezel pixels (stride 32 bytes in seg).
// params layout (bezelChromaFixedYParams):
//   0..31:   tintHalf [8]float32
//   32..63:  vibScale [8]float32
//   64..95:  maxVib   [8]float32
//   96:      oxScale256 float32
//   100:     scaleX256  float32
//   104:     maxX256    int32
//   108:     bwM1       int32
//   112:     riy        uint32
//   116:     rty        uint32
//   120:     chromaHalf float32
//   124:     chromaFull float32
TEXT ·bezelChromaFixedYRowAVX2(SB), NOSPLIT, $0-56
	MOVQ seg+0(FP), SI
	MOVQ row0+8(FP), R8
	MOVQ row1+16(FP), R9
	MOVQ dst+24(FP), DI
	MOVQ n+32(FP), CX
	MOVQ xStart+40(FP), R10
	MOVQ params+48(FP), R11
	TESTQ CX, CX
	JLE  bc_done

	VMOVUPS 0(R11), X8      // tintHalf
	VMOVUPS 32(R11), X9     // vibScale
	VMOVUPS 64(R11), X10    // maxVib
	VMOVSS  96(R11), X11    // oxScale256
	VMOVSS  100(R11), X12   // scaleX256
	VMOVSS  120(R11), X13   // chromaHalf
	VMOVSS  124(R11), X14   // chromaFull
	VMOVDQU alphaMask<>(SB), X15
	MOVL    104(R11), R12   // maxX256
	MOVL    108(R11), R13   // bwM1
	SHLL    $2, R13         // bwM1 * 4

bc_loop:
	VCVTSI2SSL R10, X0, X0
	VMULSS     X12, X0, X0
	VADDSS     X11, X0, X0      // X0 = fxBase
	VMOVSS     0(SI), X1        // X1 = bp.dx
	VMULSS     X12, X1, X2      // X2 = dx * scaleX256
	VPXOR      X7, X7, X7

	// --- R channel (ch=0) ---
	VADDSS     X0, X2, X3
	VCVTTSS2SI X3, AX
	TESTL AX, AX
	JLE   bc_r_zero
	CMPL  AX, R12
	JGE   bc_r_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX
	ANDL  $0xFF, AX
	MOVL  AX, R14               // tx
	MOVL  $256, R15
	SUBL  AX, R15               // ix
	MOVBLZX 0(R8)(BX*1), AX
	IMULL   R15, AX
	MOVBLZX 4(R8)(BX*1), DX
	IMULL   R14, DX
	ADDL    DX, AX
	IMULL   112(R11), AX
	MOVBLZX 0(R9)(BX*1), DX
	IMULL   R15, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	MOVBLZX 4(R9)(BX*1), DX
	IMULL   R14, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	JMP     bc_r_ins

bc_r_zero:
	MOVBLZX 0(R8), AX
	IMULL   112(R11), AX
	MOVBLZX 0(R9), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX
	JMP     bc_r_ins

bc_r_max:
	MOVBLZX 0(R8)(R13*1), AX
	IMULL   112(R11), AX
	MOVBLZX 0(R9)(R13*1), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX

bc_r_ins:
	VPINSRD $0, AX, X7, X7

	// --- G channel (ch=1) ---
	VMULSS     X13, X2, X3      // dx * chromaHalf * scaleX256
	VADDSS     X0, X3, X3
	VCVTTSS2SI X3, AX
	TESTL AX, AX
	JLE   bc_g_zero
	CMPL  AX, R12
	JGE   bc_g_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX
	ANDL  $0xFF, AX
	MOVL  AX, R14
	MOVL  $256, R15
	SUBL  AX, R15
	MOVBLZX 1(R8)(BX*1), AX
	IMULL   R15, AX
	MOVBLZX 5(R8)(BX*1), DX
	IMULL   R14, DX
	ADDL    DX, AX
	IMULL   112(R11), AX
	MOVBLZX 1(R9)(BX*1), DX
	IMULL   R15, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	MOVBLZX 5(R9)(BX*1), DX
	IMULL   R14, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	JMP     bc_g_ins

bc_g_zero:
	MOVBLZX 1(R8), AX
	IMULL   112(R11), AX
	MOVBLZX 1(R9), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX
	JMP     bc_g_ins

bc_g_max:
	MOVBLZX 1(R8)(R13*1), AX
	IMULL   112(R11), AX
	MOVBLZX 1(R9)(R13*1), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX

bc_g_ins:
	VPINSRD $1, AX, X7, X7

	// --- B channel (ch=2) ---
	VMULSS     X14, X2, X3      // dx * chromaFull * scaleX256
	VADDSS     X0, X3, X3
	VCVTTSS2SI X3, AX
	TESTL AX, AX
	JLE   bc_b_zero
	CMPL  AX, R12
	JGE   bc_b_max
	MOVL  AX, BX
	SHRL  $8, BX
	SHLL  $2, BX
	ANDL  $0xFF, AX
	MOVL  AX, R14
	MOVL  $256, R15
	SUBL  AX, R15
	MOVBLZX 2(R8)(BX*1), AX
	IMULL   R15, AX
	MOVBLZX 6(R8)(BX*1), DX
	IMULL   R14, DX
	ADDL    DX, AX
	IMULL   112(R11), AX
	MOVBLZX 2(R9)(BX*1), DX
	IMULL   R15, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	MOVBLZX 6(R9)(BX*1), DX
	IMULL   R14, DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	JMP     bc_b_ins

bc_b_zero:
	MOVBLZX 2(R8), AX
	IMULL   112(R11), AX
	MOVBLZX 2(R9), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX
	JMP     bc_b_ins

bc_b_max:
	MOVBLZX 2(R8)(R13*1), AX
	IMULL   112(R11), AX
	MOVBLZX 2(R9)(R13*1), DX
	IMULL   116(R11), DX
	ADDL    DX, AX
	SHLL    $8, AX

bc_b_ins:
	VPINSRD $2, AX, X7, X7

	VCVTDQ2PS  X7, X7
	VMULPS     X9, X7, X7
	VMINPS     X10, X7, X7
	VADDPS     X8, X7, X7
	VMOVUPS    8(SI), X3
	VADDPS     X3, X7, X7
	VCVTTPS2DQ X7, X7
	VPACKUSDW  X7, X7, X7
	VPACKUSWB  X7, X7, X7
	VPOR       X15, X7, X7
	MOVL       X7, 0(DI)

	ADDQ $32, SI
	ADDQ $4, DI
	INCQ R10
	DECQ CX
	JNZ  bc_loop

	VZEROUPPER

bc_done:
	RET



