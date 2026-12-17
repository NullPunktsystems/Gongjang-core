//go:build amd64 && !purego

#include "textflag.h"

DATA ·siluConst<>+0(SB)/8, $-30.0
DATA ·siluConst<>+8(SB)/8, $30.0
DATA ·siluConst<>+16(SB)/8, $1.4426950408889634074
DATA ·siluConst<>+24(SB)/8, $0.69314718036912381649
DATA ·siluConst<>+32(SB)/8, $1.90821492927058770002e-10
DATA ·siluConst<>+40(SB)/8, $1.0
DATA ·siluConst<>+48(SB)/8, $0.5
DATA ·siluConst<>+56(SB)/8, $0.16666666666666666667
DATA ·siluConst<>+64(SB)/8, $0.041666666666666666667
DATA ·siluConst<>+72(SB)/8, $0.0083333333333333333333
DATA ·siluConst<>+80(SB)/8, $0.0013888888888888888889
DATA ·siluConst<>+88(SB)/8, $0.0001984126984126984127
DATA ·siluConst<>+96(SB)/8, $0.000024801587301587301587
DATA ·siluConst<>+104(SB)/8, $0.0000027557319223985890653
DATA ·siluConst<>+112(SB)/8, $1023
DATA ·siluConst<>+120(SB)/8, $0x8000000000000000
GLOBL ·siluConst<>(SB), RODATA|NOPTR, $128

// func hasAVX512F() bool
TEXT ·hasAVX512F(SB), NOSPLIT, $0-1
	XORL AX, AX
	CPUID
	CMPL AX, $7
	JL   no_avx512

	MOVL $1, AX
	XORL CX, CX
	CPUID
	// OSXSAVE (27), AVX (28), FMA (12)
	ANDL $0x18001000, CX
	CMPL CX, $0x18001000
	JNE  no_avx512

	// XCR0: XMM(1), YMM(2), opmask(5), ZMM_Hi256(6), Hi16_ZMM(7) => 0xE6
	XORL CX, CX
	XGETBV
	ANDL $0xE6, AX
	CMPL AX, $0xE6
	JNE  no_avx512

	// Leaf 7, subleaf 0: AVX2 (bit 5) and AVX512F (bit 16)
	MOVL $7, AX
	XORL CX, CX
	CPUID
	ANDL $0x00010020, BX
	CMPL BX, $0x00010020
	JNE  no_avx512

	MOVB $1, ret+0(FP)
	RET

no_avx512:
	MOVB $0, ret+0(FP)
	RET

// func siluAVX2(v *float64, n4 int)
// Applies exact degree-9 range-reduced SiLU in-place on n4 elements (must be a multiple of 4).
TEXT ·siluAVX2(SB), NOSPLIT, $0-16
	MOVQ v+0(FP), AX
	MOVQ n4+8(FP), CX
	LEAQ ·siluConst<>(SB), DX

	VBROADCASTSD 0(DX), Y10   // -30.0
	VBROADCASTSD 8(DX), Y11   // +30.0
	VBROADCASTSD 16(DX), Y12  // log2e
	VBROADCASTSD 40(DX), Y13  // 1.0
	VPBROADCASTQ 112(DX), Y14 // int64(1023)
	VBROADCASTSD 120(DX), Y15 // sign bit mask (-0.0)

silu_loop:
	CMPQ CX, $4
	JL   silu_done

	VMOVUPD (AX), Y0          // z

	// Clamp z into [-30, 30] in Y1 so kf stays well within int32 range.
	VMAXPD Y10, Y0, Y1
	VMINPD Y11, Y1, Y1
	VXORPD Y15, Y1, Y1        // x = -clamped(z)

	VMULPD   Y12, Y1, Y2      // x * log2e
	VROUNDPD $0, Y2, Y2       // kf = roundToEven(x * log2e)

	// r = (x - kf*ln2Hi) - kf*ln2Lo
	VBROADCASTSD 24(DX), Y3
	VFNMADD231PD Y2, Y3, Y1   // Y1 = x - kf*ln2Hi
	VBROADCASTSD 32(DX), Y3
	VFNMADD231PD Y2, Y3, Y1   // Y1 = r

	// Horner degree-9 polynomial p(r) in Y3
	VBROADCASTSD 104(DX), Y3  // c9
	VBROADCASTSD 96(DX), Y4   // c8
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 88(DX), Y4   // c7
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 80(DX), Y4   // c6
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 72(DX), Y4   // c5
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 64(DX), Y4   // c4
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 56(DX), Y4   // c3
	VFMADD213PD  Y4, Y1, Y3
	VBROADCASTSD 48(DX), Y4   // c2
	VFMADD213PD  Y4, Y1, Y3
	VFMADD213PD  Y13, Y1, Y3  // *r + 1.0
	VFMADD213PD  Y13, Y1, Y3  // *r + 1.0

	// pow2 = float64bits((int64(kf) + 1023) << 52)
	VCVTPD2DQY Y2, X4         // 4x float64 -> 4x int32 in X4
	VPMOVSXDQ  X4, Y4         // 4x int32 -> 4x int64 in Y4
	VPADDQ     Y14, Y4, Y4    // + 1023
	VPSLLQ     $52, Y4, Y4    // << 52 => pow2

	// denom = 1.0 + pow2 * p
	VFMADD213PD Y13, Y4, Y3   // Y3 = p*pow2 + 1.0
	VDIVPD      Y3, Y0, Y5    // Y5 = z / denom

	// Branchless saturation: z < -30 -> 0.0; z > 30 -> z
	VXORPD    Y6, Y6, Y6
	VCMPPD    $17, Y10, Y0, Y7 // Y0 < -30.0 (LT_OQ)
	VBLENDVPD Y7, Y6, Y5, Y5
	VCMPPD    $30, Y11, Y0, Y7 // Y0 > +30.0 (GT_OQ)
	VBLENDVPD Y7, Y0, Y5, Y5

	VMOVUPD Y5, (AX)
	ADDQ    $32, AX
	SUBQ    $4, CX
	JMP     silu_loop

silu_done:
	VZEROUPPER
	RET

// func matvecAVX512F32W(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int, addToOut int)
// Computes out[o] = (addToOut ? out[o] : 0) + b[o] + dot(float64(w[o*inDim:]), in)
// in full float64 precision using AVX-512F 8-wide float64 FMA (4 rows x 16 cols per iteration).
TEXT ·matvecAVX512F32W(SB), NOSPLIT, $0-56
	MOVQ w+0(FP), R8
	MOVQ in+8(FP), R9
	MOVQ b+16(FP), R10
	MOVQ out+24(FP), R11
	MOVQ inDim+32(FP), R12
	MOVQ outDim+40(FP), R13
	MOVQ addToOut+48(FP), R15

	MOVQ R12, R14
	SHLQ $2, R14 // rowStrideBytes = inDim * 4 (float32)

z512_row4_loop:
	CMPQ R13, $4
	JL   z512_row1_loop

	MOVQ R8, SI
	LEAQ (SI)(R14*1), DI
	LEAQ (DI)(R14*1), BX
	LEAQ (BX)(R14*1), DX

	VXORPD Z0, Z0, Z0
	VXORPD Z1, Z1, Z1
	VXORPD Z2, Z2, Z2
	VXORPD Z3, Z3, Z3
	VXORPD Z4, Z4, Z4
	VXORPD Z5, Z5, Z5
	VXORPD Z6, Z6, Z6
	VXORPD Z7, Z7, Z7

	MOVQ R9, AX
	MOVQ R12, CX

z512_col16_loop:
	CMPQ CX, $16
	JL   z512_col8_check

	VMOVUPD (AX), Z8
	VMOVUPD 64(AX), Z9

	VCVTPS2PD   (SI), Z10
	VCVTPS2PD   (DI), Z11
	VCVTPS2PD   (BX), Z12
	VCVTPS2PD   (DX), Z13
	VFMADD231PD Z10, Z8, Z0
	VFMADD231PD Z11, Z8, Z1
	VFMADD231PD Z12, Z8, Z2
	VFMADD231PD Z13, Z8, Z3

	VCVTPS2PD   32(SI), Z10
	VCVTPS2PD   32(DI), Z11
	VCVTPS2PD   32(BX), Z12
	VCVTPS2PD   32(DX), Z13
	VFMADD231PD Z10, Z9, Z4
	VFMADD231PD Z11, Z9, Z5
	VFMADD231PD Z12, Z9, Z6
	VFMADD231PD Z13, Z9, Z7

	ADDQ $128, AX
	ADDQ $64, SI
	ADDQ $64, DI
	ADDQ $64, BX
	ADDQ $64, DX
	SUBQ $16, CX
	JMP  z512_col16_loop

z512_col8_check:
	VADDPD Z4, Z0, Z0
	VADDPD Z5, Z1, Z1
	VADDPD Z6, Z2, Z2
	VADDPD Z7, Z3, Z3

	CMPQ CX, $8
	JL   z512_reduce_to_ymm

	VMOVUPD     (AX), Z8
	VCVTPS2PD   (SI), Z10
	VCVTPS2PD   (DI), Z11
	VCVTPS2PD   (BX), Z12
	VCVTPS2PD   (DX), Z13
	VFMADD231PD Z10, Z8, Z0
	VFMADD231PD Z11, Z8, Z1
	VFMADD231PD Z12, Z8, Z2
	VFMADD231PD Z13, Z8, Z3

	ADDQ $64, AX
	ADDQ $32, SI
	ADDQ $32, DI
	ADDQ $32, BX
	ADDQ $32, DX
	SUBQ $8, CX

z512_reduce_to_ymm:
	// Fold 512-bit Z0..Z3 into 256-bit Y0..Y3
	VEXTRACTF64X4 $1, Z0, Y8
	VEXTRACTF64X4 $1, Z1, Y9
	VEXTRACTF64X4 $1, Z2, Y10
	VEXTRACTF64X4 $1, Z3, Y11
	VADDPD        Y8, Y0, Y0
	VADDPD        Y9, Y1, Y1
	VADDPD        Y10, Y2, Y2
	VADDPD        Y11, Y3, Y3

	CMPQ CX, $4
	JL   z512_hsum4

	VMOVUPD     (AX), Y8
	VCVTPS2PD   (SI), Y10
	VCVTPS2PD   (DI), Y11
	VCVTPS2PD   (BX), Y12
	VCVTPS2PD   (DX), Y13
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y8, Y1
	VFMADD231PD Y12, Y8, Y2
	VFMADD231PD Y13, Y8, Y3

	ADDQ $32, AX
	ADDQ $16, SI
	ADDQ $16, DI
	ADDQ $16, BX
	ADDQ $16, DX
	SUBQ $4, CX

z512_hsum4:
	// 4-way horizontal sum of Y0..Y3 into X0..X3
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0

	VEXTRACTF128 $1, Y1, X8
	VADDPD       X8, X1, X1
	VHADDPD      X1, X1, X1

	VEXTRACTF128 $1, Y2, X8
	VADDPD       X8, X2, X2
	VHADDPD      X2, X2, X2

	VEXTRACTF128 $1, Y3, X8
	VADDPD       X8, X3, X3
	VHADDPD      X3, X3, X3

	VADDSD (R10), X0, X0
	VADDSD 8(R10), X1, X1
	VADDSD 16(R10), X2, X2
	VADDSD 24(R10), X3, X3

z512_col1_tail4:
	CMPQ CX, $0
	JLE  z512_row4_store

	VMOVSD      (AX), X8
	VCVTSS2SD   (SI), X10, X10
	VCVTSS2SD   (DI), X11, X11
	VCVTSS2SD   (BX), X12, X12
	VCVTSS2SD   (DX), X13, X13
	VFMADD231SD X10, X8, X0
	VFMADD231SD X11, X8, X1
	VFMADD231SD X12, X8, X2
	VFMADD231SD X13, X8, X3

	ADDQ $8, AX
	ADDQ $4, SI
	ADDQ $4, DI
	ADDQ $4, BX
	ADDQ $4, DX
	DECQ CX
	JMP  z512_col1_tail4

z512_row4_store:
	TESTQ R15, R15
	JZ    z512_row4_write
	VADDSD (R11), X0, X0
	VADDSD 8(R11), X1, X1
	VADDSD 16(R11), X2, X2
	VADDSD 24(R11), X3, X3

z512_row4_write:
	VMOVSD X0, (R11)
	VMOVSD X1, 8(R11)
	VMOVSD X2, 16(R11)
	VMOVSD X3, 24(R11)

	LEAQ (R8)(R14*4), R8
	ADDQ $32, R10
	ADDQ $32, R11
	SUBQ $4, R13
	JMP  z512_row4_loop

z512_row1_loop:
	CMPQ R13, $0
	JLE  z512_done

	MOVQ   R8, SI
	MOVQ   R9, AX
	MOVQ   R12, CX
	VXORPD Z0, Z0, Z0
	VXORPD Z1, Z1, Z1

z512_row1_col16:
	CMPQ CX, $16
	JL   z512_row1_col8
	VMOVUPD     (AX), Z8
	VMOVUPD     64(AX), Z9
	VCVTPS2PD   (SI), Z10
	VCVTPS2PD   32(SI), Z11
	VFMADD231PD Z10, Z8, Z0
	VFMADD231PD Z11, Z9, Z1
	ADDQ        $128, AX
	ADDQ        $64, SI
	SUBQ        $16, CX
	JMP         z512_row1_col16

z512_row1_col8:
	VADDPD Z1, Z0, Z0
	CMPQ   CX, $8
	JL     z512_row1_ymm
	VMOVUPD     (AX), Z8
	VCVTPS2PD   (SI), Z10
	VFMADD231PD Z10, Z8, Z0
	ADDQ        $64, AX
	ADDQ        $32, SI
	SUBQ        $8, CX

z512_row1_ymm:
	VEXTRACTF64X4 $1, Z0, Y8
	VADDPD        Y8, Y0, Y0
	CMPQ          CX, $4
	JL            z512_row1_hsum
	VMOVUPD       (AX), Y8
	VCVTPS2PD     (SI), Y10
	VFMADD231PD   Y10, Y8, Y0
	ADDQ          $32, AX
	ADDQ          $16, SI
	SUBQ          $4, CX

z512_row1_hsum:
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0
	VADDSD       (R10), X0, X0

z512_row1_tail:
	CMPQ        CX, $0
	JLE         z512_row1_store
	VMOVSD      (AX), X8
	VCVTSS2SD   (SI), X10, X10
	VFMADD231SD X10, X8, X0
	ADDQ        $8, AX
	ADDQ        $4, SI
	DECQ        CX
	JMP         z512_row1_tail

z512_row1_store:
	TESTQ  R15, R15
	JZ     z512_row1_write
	VADDSD (R11), X0, X0

z512_row1_write:
	VMOVSD X0, (R11)
	ADDQ   R14, R8
	ADDQ   $8, R10
	ADDQ   $8, R11
	DECQ   R13
	JMP    z512_row1_loop

z512_done:
	VZEROUPPER
	RET

// func matvecAVX2F32WAdd(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int)
// Computes out[o] += b[o] + dot(float64(w[o*inDim:(o+1)*inDim]), in[0:inDim]).
TEXT ·matvecAVX2F32WAdd(SB), NOSPLIT, $0-48
	MOVQ w+0(FP), R8
	MOVQ in+8(FP), R9
	MOVQ b+16(FP), R10
	MOVQ out+24(FP), R11
	MOVQ inDim+32(FP), R12
	MOVQ outDim+40(FP), R13

	MOVQ R12, R14
	SHLQ $2, R14

a32_row4_loop:
	CMPQ R13, $4
	JL   a32_row1_loop

	MOVQ R8, SI
	LEAQ (SI)(R14*1), DI
	LEAQ (DI)(R14*1), BX
	LEAQ (BX)(R14*1), DX

	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1
	VXORPD Y2, Y2, Y2
	VXORPD Y3, Y3, Y3
	VXORPD Y4, Y4, Y4
	VXORPD Y5, Y5, Y5
	VXORPD Y6, Y6, Y6
	VXORPD Y7, Y7, Y7

	MOVQ R9, AX
	MOVQ R12, CX

a32_col8_loop:
	CMPQ CX, $8
	JL   a32_col4_check

	VMOVUPD (AX), Y8
	VMOVUPD 32(AX), Y9

	VCVTPS2PD   (SI), Y10
	VCVTPS2PD   (DI), Y11
	VCVTPS2PD   (BX), Y12
	VCVTPS2PD   (DX), Y13
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y8, Y1
	VFMADD231PD Y12, Y8, Y2
	VFMADD231PD Y13, Y8, Y3

	VCVTPS2PD   16(SI), Y10
	VCVTPS2PD   16(DI), Y11
	VCVTPS2PD   16(BX), Y12
	VCVTPS2PD   16(DX), Y13
	VFMADD231PD Y10, Y9, Y4
	VFMADD231PD Y11, Y9, Y5
	VFMADD231PD Y12, Y9, Y6
	VFMADD231PD Y13, Y9, Y7

	ADDQ $64, AX
	ADDQ $32, SI
	ADDQ $32, DI
	ADDQ $32, BX
	ADDQ $32, DX
	SUBQ $8, CX
	JMP  a32_col8_loop

a32_col4_check:
	VADDPD Y4, Y0, Y0
	VADDPD Y5, Y1, Y1
	VADDPD Y6, Y2, Y2
	VADDPD Y7, Y3, Y3

	CMPQ CX, $4
	JL   a32_col4_hsum

	VMOVUPD     (AX), Y8
	VCVTPS2PD   (SI), Y10
	VCVTPS2PD   (DI), Y11
	VCVTPS2PD   (BX), Y12
	VCVTPS2PD   (DX), Y13
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y8, Y1
	VFMADD231PD Y12, Y8, Y2
	VFMADD231PD Y13, Y8, Y3

	ADDQ $32, AX
	ADDQ $16, SI
	ADDQ $16, DI
	ADDQ $16, BX
	ADDQ $16, DX
	SUBQ $4, CX

a32_col4_hsum:
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0

	VEXTRACTF128 $1, Y1, X8
	VADDPD       X8, X1, X1
	VHADDPD      X1, X1, X1

	VEXTRACTF128 $1, Y2, X8
	VADDPD       X8, X2, X2
	VHADDPD      X2, X2, X2

	VEXTRACTF128 $1, Y3, X8
	VADDPD       X8, X3, X3
	VHADDPD      X3, X3, X3

	VADDSD (R10), X0, X0
	VADDSD 8(R10), X1, X1
	VADDSD 16(R10), X2, X2
	VADDSD 24(R10), X3, X3

a32_col1_tail4:
	CMPQ CX, $0
	JLE  a32_row4_store

	VMOVSD      (AX), X8
	VCVTSS2SD   (SI), X10, X10
	VCVTSS2SD   (DI), X11, X11
	VCVTSS2SD   (BX), X12, X12
	VCVTSS2SD   (DX), X13, X13
	VFMADD231SD X10, X8, X0
	VFMADD231SD X11, X8, X1
	VFMADD231SD X12, X8, X2
	VFMADD231SD X13, X8, X3

	ADDQ $8, AX
	ADDQ $4, SI
	ADDQ $4, DI
	ADDQ $4, BX
	ADDQ $4, DX
	DECQ CX
	JMP  a32_col1_tail4

a32_row4_store:
	VADDSD (R11), X0, X0
	VADDSD 8(R11), X1, X1
	VADDSD 16(R11), X2, X2
	VADDSD 24(R11), X3, X3
	VMOVSD X0, (R11)
	VMOVSD X1, 8(R11)
	VMOVSD X2, 16(R11)
	VMOVSD X3, 24(R11)

	LEAQ (R8)(R14*4), R8
	ADDQ $32, R10
	ADDQ $32, R11
	SUBQ $4, R13
	JMP  a32_row4_loop

a32_row1_loop:
	CMPQ R13, $0
	JLE  a32_done

	MOVQ   R8, SI
	MOVQ   R9, AX
	MOVQ   R12, CX
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1

a32_row1_col8:
	CMPQ CX, $8
	JL   a32_row1_col4
	VMOVUPD     (AX), Y8
	VMOVUPD     32(AX), Y9
	VCVTPS2PD   (SI), Y10
	VCVTPS2PD   16(SI), Y11
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y9, Y1
	ADDQ        $64, AX
	ADDQ        $32, SI
	SUBQ        $8, CX
	JMP         a32_row1_col8

a32_row1_col4:
	VADDPD Y1, Y0, Y0
	CMPQ   CX, $4
	JL     a32_row1_hsum
	VMOVUPD     (AX), Y8
	VCVTPS2PD   (SI), Y10
	VFMADD231PD Y10, Y8, Y0
	ADDQ        $32, AX
	ADDQ        $16, SI
	SUBQ        $4, CX

a32_row1_hsum:
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0
	VADDSD       (R10), X0, X0

a32_row1_tail:
	CMPQ        CX, $0
	JLE         a32_row1_store
	VMOVSD      (AX), X8
	VCVTSS2SD   (SI), X10, X10
	VFMADD231SD X10, X8, X0
	ADDQ        $8, AX
	ADDQ        $4, SI
	DECQ        CX
	JMP         a32_row1_tail

a32_row1_store:
	VADDSD (R11), X0, X0
	VMOVSD X0, (R11)
	ADDQ   R14, R8
	ADDQ   $8, R10
	ADDQ   $8, R11
	DECQ   R13
	JMP    a32_row1_loop

a32_done:
	VZEROUPPER
	RET
