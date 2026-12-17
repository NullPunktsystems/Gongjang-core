//go:build amd64 && !purego

#include "textflag.h"

// func hasAVX2FMA() bool
TEXT ·hasAVX2FMA(SB), NOSPLIT, $0-1
	XORL AX, AX
	CPUID
	CMPL AX, $7
	JL   no_avx2

	MOVL $1, AX
	XORL CX, CX
	CPUID
	// Check OSXSAVE (bit 27), AVX (bit 28), FMA (bit 12) in ECX
	ANDL $0x18001000, CX
	CMPL CX, $0x18001000
	JNE  no_avx2

	// Check XCR0[2:1] == 11b (OS saves XMM & YMM registers)
	XORL CX, CX
	XGETBV
	ANDL $0x06, AX
	CMPL AX, $0x06
	JNE  no_avx2

	// Check AVX2 (bit 5 of EBX in leaf 7, subleaf 0)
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

// func matvecAVX2(w *float64, in *float64, b *float64, out *float64, inDim int, outDim int)
// Computes out[o] = b[o] + dot(w[o*inDim : (o+1)*inDim], in[0:inDim]) for 0 <= o < outDim.
// Caller guarantees inDim > 0, outDim > 0, and slices have sufficient length.
TEXT ·matvecAVX2(SB), NOSPLIT, $0-48
	MOVQ w+0(FP), R8       // R8 = w base
	MOVQ in+8(FP), R9      // R9 = in base
	MOVQ b+16(FP), R10     // R10 = b base
	MOVQ out+24(FP), R11   // R11 = out base
	MOVQ inDim+32(FP), R12 // R12 = inDim
	MOVQ outDim+40(FP), R13 // R13 = outDim

	MOVQ R12, R14
	SHLQ $3, R14           // R14 = rowStrideBytes = inDim * 8

	// Main loop: 4 output rows per iteration
row4_loop:
	CMPQ R13, $4
	JL   row1_loop

	// Row pointers: SI=r0, DI=r1, BX=r2, DX=r3
	MOVQ R8, SI
	LEAQ (SI)(R14*1), DI
	LEAQ (DI)(R14*1), BX
	LEAQ (BX)(R14*1), DX

	VXORPD Y0, Y0, Y0      // acc0a
	VXORPD Y1, Y1, Y1      // acc1a
	VXORPD Y2, Y2, Y2      // acc2a
	VXORPD Y3, Y3, Y3      // acc3a
	VXORPD Y4, Y4, Y4      // acc0b
	VXORPD Y5, Y5, Y5      // acc1b
	VXORPD Y6, Y6, Y6      // acc2b
	VXORPD Y7, Y7, Y7      // acc3b

	MOVQ R9, AX            // AX = cur in ptr
	MOVQ R12, CX           // CX = remaining elements

col8_loop:
	CMPQ CX, $8
	JL   col4_check

	VMOVUPD (AX), Y8
	VMOVUPD 32(AX), Y9

	VFMADD231PD (SI), Y8, Y0
	VFMADD231PD (DI), Y8, Y1
	VFMADD231PD (BX), Y8, Y2
	VFMADD231PD (DX), Y8, Y3

	VFMADD231PD 32(SI), Y9, Y4
	VFMADD231PD 32(DI), Y9, Y5
	VFMADD231PD 32(BX), Y9, Y6
	VFMADD231PD 32(DX), Y9, Y7

	ADDQ $64, AX
	ADDQ $64, SI
	ADDQ $64, DI
	ADDQ $64, BX
	ADDQ $64, DX
	SUBQ $8, CX
	JMP  col8_loop

col4_check:
	VADDPD Y4, Y0, Y0
	VADDPD Y5, Y1, Y1
	VADDPD Y6, Y2, Y2
	VADDPD Y7, Y3, Y3

	CMPQ CX, $4
	JL   col4_hsum

	VMOVUPD (AX), Y8
	VFMADD231PD (SI), Y8, Y0
	VFMADD231PD (DI), Y8, Y1
	VFMADD231PD (BX), Y8, Y2
	VFMADD231PD (DX), Y8, Y3

	ADDQ $32, AX
	ADDQ $32, SI
	ADDQ $32, DI
	ADDQ $32, BX
	ADDQ $32, DX
	SUBQ $4, CX

col4_hsum:
	// Horizontal sum Y0..Y3 into scalar X0..X3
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

	// Add biases
	VADDSD (R10), X0, X0
	VADDSD 8(R10), X1, X1
	VADDSD 16(R10), X2, X2
	VADDSD 24(R10), X3, X3

	// Scalar tail for remaining 0..3 elements
col1_tail4:
	CMPQ CX, $0
	JLE  row4_store

	VMOVSD (AX), X8
	VFMADD231SD (SI), X8, X0
	VFMADD231SD (DI), X8, X1
	VFMADD231SD (BX), X8, X2
	VFMADD231SD (DX), X8, X3

	ADDQ $8, AX
	ADDQ $8, SI
	ADDQ $8, DI
	ADDQ $8, BX
	ADDQ $8, DX
	DECQ CX
	JMP  col1_tail4

row4_store:
	VMOVSD X0, (R11)
	VMOVSD X1, 8(R11)
	VMOVSD X2, 16(R11)
	VMOVSD X3, 24(R11)

	// Advance w by 4*rowStrideBytes, b and out by 32 bytes
	LEAQ (R8)(R14*4), R8
	ADDQ $32, R10
	ADDQ $32, R11
	SUBQ $4, R13
	JMP  row4_loop

	// Remaining 0..3 output rows (1 row per iteration)
row1_loop:
	CMPQ R13, $0
	JLE  done

	MOVQ R8, SI
	MOVQ R9, AX
	MOVQ R12, CX
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1

row1_col8:
	CMPQ CX, $8
	JL   row1_col4
	VMOVUPD (AX), Y8
	VMOVUPD 32(AX), Y9
	VFMADD231PD (SI), Y8, Y0
	VFMADD231PD 32(SI), Y9, Y1
	ADDQ $64, AX
	ADDQ $64, SI
	SUBQ $8, CX
	JMP  row1_col8

row1_col4:
	VADDPD Y1, Y0, Y0
	CMPQ CX, $4
	JL   row1_hsum
	VMOVUPD (AX), Y8
	VFMADD231PD (SI), Y8, Y0
	ADDQ $32, AX
	ADDQ $32, SI
	SUBQ $4, CX

row1_hsum:
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0
	VADDSD       (R10), X0, X0

row1_tail:
	CMPQ CX, $0
	JLE  row1_store
	VMOVSD (AX), X8
	VFMADD231SD (SI), X8, X0
	ADDQ $8, AX
	ADDQ $8, SI
	DECQ CX
	JMP  row1_tail

row1_store:
	VMOVSD X0, (R11)
	ADDQ R14, R8
	ADDQ $8, R10
	ADDQ $8, R11
	DECQ R13
	JMP  row1_loop

done:
	VZEROUPPER
	RET

// func matvecAVX2F32W(w *float32, in *float64, b *float64, out *float64, inDim int, outDim int)
// Computes out[o] = b[o] + dot(float64(w[o*inDim:(o+1)*inDim]), in[0:inDim]) in full float64
// precision while streaming float32 weights (2x less cache bandwidth).
TEXT ·matvecAVX2F32W(SB), NOSPLIT, $0-48
	MOVQ w+0(FP), R8       // R8 = float32 w base
	MOVQ in+8(FP), R9      // R9 = float64 in base
	MOVQ b+16(FP), R10     // R10 = float64 b base
	MOVQ out+24(FP), R11   // R11 = float64 out base
	MOVQ inDim+32(FP), R12 // R12 = inDim
	MOVQ outDim+40(FP), R13 // R13 = outDim

	MOVQ R12, R14
	SHLQ $2, R14           // R14 = rowStrideBytes = inDim * 4 (float32)

f32_row4_loop:
	CMPQ R13, $4
	JL   f32_row1_loop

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

f32_col8_loop:
	CMPQ CX, $8
	JL   f32_col4_check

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
	JMP  f32_col8_loop

f32_col4_check:
	VADDPD Y4, Y0, Y0
	VADDPD Y5, Y1, Y1
	VADDPD Y6, Y2, Y2
	VADDPD Y7, Y3, Y3

	CMPQ CX, $4
	JL   f32_col4_hsum

	VMOVUPD (AX), Y8
	VCVTPS2PD (SI), Y10
	VCVTPS2PD (DI), Y11
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y8, Y1

	VCVTPS2PD (BX), Y10
	VCVTPS2PD (DX), Y11
	VFMADD231PD Y10, Y8, Y2
	VFMADD231PD Y11, Y8, Y3

	ADDQ $32, AX
	ADDQ $16, SI
	ADDQ $16, DI
	ADDQ $16, BX
	ADDQ $16, DX
	SUBQ $4, CX

f32_col4_hsum:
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

f32_col1_tail4:
	CMPQ CX, $0
	JLE  f32_row4_store

	VMOVSD (AX), X8
	VCVTSS2SD (SI), X10, X10
	VCVTSS2SD (DI), X11, X11
	VFMADD231SD X10, X8, X0
	VFMADD231SD X11, X8, X1

	VCVTSS2SD (BX), X10, X10
	VCVTSS2SD (DX), X11, X11
	VFMADD231SD X10, X8, X2
	VFMADD231SD X11, X8, X3

	ADDQ $8, AX
	ADDQ $4, SI
	ADDQ $4, DI
	ADDQ $4, BX
	ADDQ $4, DX
	DECQ CX
	JMP  f32_col1_tail4

f32_row4_store:
	VMOVSD X0, (R11)
	VMOVSD X1, 8(R11)
	VMOVSD X2, 16(R11)
	VMOVSD X3, 24(R11)

	LEAQ (R8)(R14*4), R8
	ADDQ $32, R10
	ADDQ $32, R11
	SUBQ $4, R13
	JMP  f32_row4_loop

f32_row1_loop:
	CMPQ R13, $0
	JLE  f32_done

	MOVQ R8, SI
	MOVQ R9, AX
	MOVQ R12, CX
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1

f32_row1_col8:
	CMPQ CX, $8
	JL   f32_row1_col4
	VMOVUPD (AX), Y8
	VMOVUPD 32(AX), Y9
	VCVTPS2PD (SI), Y10
	VCVTPS2PD 16(SI), Y11
	VFMADD231PD Y10, Y8, Y0
	VFMADD231PD Y11, Y9, Y1
	ADDQ $64, AX
	ADDQ $32, SI
	SUBQ $8, CX
	JMP  f32_row1_col8

f32_row1_col4:
	VADDPD Y1, Y0, Y0
	CMPQ CX, $4
	JL   f32_row1_hsum
	VMOVUPD (AX), Y8
	VCVTPS2PD (SI), Y10
	VFMADD231PD Y10, Y8, Y0
	ADDQ $32, AX
	ADDQ $16, SI
	SUBQ $4, CX

f32_row1_hsum:
	VEXTRACTF128 $1, Y0, X8
	VADDPD       X8, X0, X0
	VHADDPD      X0, X0, X0
	VADDSD       (R10), X0, X0

f32_row1_tail:
	CMPQ CX, $0
	JLE  f32_row1_store
	VMOVSD (AX), X8
	VCVTSS2SD (SI), X10, X10
	VFMADD231SD X10, X8, X0
	ADDQ $8, AX
	ADDQ $4, SI
	DECQ CX
	JMP  f32_row1_tail

f32_row1_store:
	VMOVSD X0, (R11)
	ADDQ R14, R8
	ADDQ $8, R10
	ADDQ $8, R11
	DECQ R13
	JMP  f32_row1_loop

f32_done:
	VZEROUPPER
	RET
