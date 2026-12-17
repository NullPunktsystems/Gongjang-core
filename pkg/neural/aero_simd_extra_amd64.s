//go:build amd64 && !purego

#include "textflag.h"

// func embedBagAVX2(table *float32, idx *int32, sign *float32, out *float64, nFeat int, eDim int)
// Computes out[j] = sum_{k=0}^{nFeat-1} float64(sign[k]) * float64(table[idx[k]*eDim + j])
// using register-blocked 32-wide float64 accumulators (zero writes to out inside the k loop).
TEXT ·embedBagAVX2(SB), NOSPLIT, $0-48
	MOVQ table+0(FP), R8
	MOVQ idx+8(FP), R9
	MOVQ sign+16(FP), R10
	MOVQ out+24(FP), R11
	MOVQ nFeat+32(FP), R12
	MOVQ eDim+40(FP), R13

	MOVQ R13, R15 // R15 = original eDim (row stride in float32 elements)
	XORQ R14, R14 // R14 = current column offset j

eb_col32:
	CMPQ R13, $32
	JL   eb_col4

	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1
	VXORPD Y2, Y2, Y2
	VXORPD Y3, Y3, Y3
	VXORPD Y4, Y4, Y4
	VXORPD Y5, Y5, Y5
	VXORPD Y6, Y6, Y6
	VXORPD Y7, Y7, Y7

	XORQ CX, CX

eb_col32_k:
	CMPQ CX, R12
	JGE  eb_col32_store

	MOVLQSX      (R9)(CX*4), AX
	IMULQ        R15, AX
	ADDQ         R14, AX
	LEAQ         (R8)(AX*4), SI
	VCVTSS2SD    (R10)(CX*4), X8, X8
	VBROADCASTSD X8, Y8

	VCVTPS2PD   (SI), Y9
	VCVTPS2PD   16(SI), Y10
	VCVTPS2PD   32(SI), Y11
	VCVTPS2PD   48(SI), Y12
	VFMADD231PD Y9, Y8, Y0
	VFMADD231PD Y10, Y8, Y1
	VFMADD231PD Y11, Y8, Y2
	VFMADD231PD Y12, Y8, Y3

	VCVTPS2PD   64(SI), Y9
	VCVTPS2PD   80(SI), Y10
	VCVTPS2PD   96(SI), Y11
	VCVTPS2PD   112(SI), Y12
	VFMADD231PD Y9, Y8, Y4
	VFMADD231PD Y10, Y8, Y5
	VFMADD231PD Y11, Y8, Y6
	VFMADD231PD Y12, Y8, Y7

	INCQ CX
	JMP  eb_col32_k

eb_col32_store:
	VMOVUPD Y0, (R11)
	VMOVUPD Y1, 32(R11)
	VMOVUPD Y2, 64(R11)
	VMOVUPD Y3, 96(R11)
	VMOVUPD Y4, 128(R11)
	VMOVUPD Y5, 160(R11)
	VMOVUPD Y6, 192(R11)
	VMOVUPD Y7, 224(R11)

	ADDQ $256, R11
	ADDQ $32, R14
	SUBQ $32, R13
	JMP  eb_col32

eb_col4:
	CMPQ R13, $4
	JL   eb_col1

	VXORPD Y0, Y0, Y0
	XORQ   CX, CX

eb_col4_k:
	CMPQ CX, R12
	JGE  eb_col4_store

	MOVLQSX      (R9)(CX*4), AX
	IMULQ        R15, AX
	ADDQ         R14, AX
	LEAQ         (R8)(AX*4), SI
	VCVTSS2SD    (R10)(CX*4), X8, X8
	VBROADCASTSD X8, Y8

	VCVTPS2PD   (SI), Y9
	VFMADD231PD Y9, Y8, Y0

	INCQ CX
	JMP  eb_col4_k

eb_col4_store:
	VMOVUPD Y0, (R11)
	ADDQ    $32, R11
	ADDQ    $4, R14
	SUBQ    $4, R13
	JMP     eb_col4

eb_col1:
	CMPQ R13, $0
	JLE  eb_done

	VXORPD X0, X0, X0
	XORQ   CX, CX

eb_col1_k:
	CMPQ CX, R12
	JGE  eb_col1_store

	MOVLQSX     (R9)(CX*4), AX
	IMULQ       R15, AX
	ADDQ        R14, AX
	VCVTSS2SD   (R10)(CX*4), X8, X8
	VCVTSS2SD   (R8)(AX*4), X9, X9
	VFMADD231SD X9, X8, X0

	INCQ CX
	JMP  eb_col1_k

eb_col1_store:
	VMOVSD X0, (R11)
	ADDQ   $8, R11
	INCQ   R14
	DECQ   R13
	JMP    eb_col1

eb_done:
	VZEROUPPER
	RET

// func layerNormAVX2(in *float64, gamma *float64, beta *float64, out *float64, n int, eps float64)
// Computes out[i] = ((in[i] - mean) / sqrt(var + eps)) * gamma[i] + beta[i] in AVX2+FMA float64.
TEXT ·layerNormAVX2(SB), NOSPLIT, $0-48
	MOVQ   in+0(FP), R8
	MOVQ   gamma+8(FP), R9
	MOVQ   beta+16(FP), R10
	MOVQ   out+24(FP), R11
	MOVQ   n+32(FP), R12
	VMOVSD eps+40(FP), X15

	// Pass 1: mean = sum(in) / n
	MOVQ   R8, AX
	MOVQ   R12, CX
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1

ln_sum8:
	CMPQ   CX, $8
	JL     ln_sum4
	VADDPD (AX), Y0, Y0
	VADDPD 32(AX), Y1, Y1
	ADDQ   $64, AX
	SUBQ   $8, CX
	JMP    ln_sum8

ln_sum4:
	VADDPD Y1, Y0, Y0
	CMPQ   CX, $4
	JL     ln_sum_hsum
	VADDPD (AX), Y0, Y0
	ADDQ   $32, AX
	SUBQ   $4, CX

ln_sum_hsum:
	VEXTRACTF128 $1, Y0, X2
	VADDPD       X2, X0, X0
	VHADDPD      X0, X0, X0

ln_sum1:
	CMPQ   CX, $0
	JLE    ln_mean_calc
	VADDSD (AX), X0, X0
	ADDQ   $8, AX
	DECQ   CX
	JMP    ln_sum1

ln_mean_calc:
	VCVTSI2SDQ   R12, X14, X14 // X14 = float64(n)
	VDIVSD       X14, X0, X12  // X12 = mean
	VBROADCASTSD X12, Y12

	// Pass 2: var = sum((in - mean)^2) / n
	MOVQ   R8, AX
	MOVQ   R12, CX
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1

ln_var8:
	CMPQ        CX, $8
	JL          ln_var4
	VMOVUPD     (AX), Y2
	VMOVUPD     32(AX), Y3
	VSUBPD      Y12, Y2, Y2
	VSUBPD      Y12, Y3, Y3
	VFMADD231PD Y2, Y2, Y0
	VFMADD231PD Y3, Y3, Y1
	ADDQ        $64, AX
	SUBQ        $8, CX
	JMP         ln_var8

ln_var4:
	VADDPD Y1, Y0, Y0
	CMPQ   CX, $4
	JL     ln_var_hsum
	VMOVUPD     (AX), Y2
	VSUBPD      Y12, Y2, Y2
	VFMADD231PD Y2, Y2, Y0
	ADDQ        $32, AX
	SUBQ        $4, CX

ln_var_hsum:
	VEXTRACTF128 $1, Y0, X2
	VADDPD       X2, X0, X0
	VHADDPD      X0, X0, X0

ln_var1:
	CMPQ        CX, $0
	JLE         ln_invstd_calc
	VMOVSD      (AX), X2
	VSUBSD      X12, X2, X2
	VFMADD231SD X2, X2, X0
	ADDQ        $8, AX
	DECQ        CX
	JMP         ln_var1

ln_invstd_calc:
	VDIVSD       X14, X0, X0
	VADDSD       X15, X0, X0
	VSQRTSD      X0, X0, X0
	MOVQ         $0x3FF0000000000000, AX // 1.0
	VMOVQ        AX, X13
	VDIVSD       X0, X13, X13            // X13 = invStd
	VBROADCASTSD X13, Y13

	// Pass 3: out[i] = ((in[i] - mean) * invStd) * gamma[i] + beta[i]
	MOVQ R8, AX
	MOVQ R9, SI
	MOVQ R10, DI
	MOVQ R11, DX
	MOVQ R12, CX

ln_out8:
	CMPQ        CX, $8
	JL          ln_out4
	VMOVUPD     (AX), Y0
	VMOVUPD     32(AX), Y1
	VSUBPD      Y12, Y0, Y0
	VSUBPD      Y12, Y1, Y1
	VMULPD      Y13, Y0, Y0
	VMULPD      Y13, Y1, Y1
	VMOVUPD     (SI), Y2
	VMOVUPD     32(SI), Y3
	VFMADD213PD (DI), Y2, Y0
	VFMADD213PD 32(DI), Y3, Y1
	VMOVUPD     Y0, (DX)
	VMOVUPD     Y1, 32(DX)
	ADDQ        $64, AX
	ADDQ        $64, SI
	ADDQ        $64, DI
	ADDQ        $64, DX
	SUBQ        $8, CX
	JMP         ln_out8

ln_out4:
	CMPQ        CX, $4
	JL          ln_out1
	VMOVUPD     (AX), Y0
	VSUBPD      Y12, Y0, Y0
	VMULPD      Y13, Y0, Y0
	VMOVUPD     (SI), Y2
	VFMADD213PD (DI), Y2, Y0
	VMOVUPD     Y0, (DX)
	ADDQ        $32, AX
	ADDQ        $32, SI
	ADDQ        $32, DI
	ADDQ        $32, DX
	SUBQ        $4, CX

ln_out1:
	CMPQ        CX, $0
	JLE         ln_done
	VMOVSD      (AX), X0
	VSUBSD      X12, X0, X0
	VMULSD      X13, X0, X0
	VMOVSD      (SI), X2
	VFMADD213SD (DI), X2, X0
	VMOVSD      X0, (DX)
	ADDQ        $8, AX
	ADDQ        $8, SI
	ADDQ        $8, DI
	ADDQ        $8, DX
	DECQ        CX
	JMP         ln_out1

ln_done:
	VZEROUPPER
	RET
