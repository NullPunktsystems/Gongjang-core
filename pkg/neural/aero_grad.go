package neural

import (
	"fmt"
	"math"
)

func linearF32WBackwardInto(d *denseF32W, dOut, dIn []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	for i := 0; i < inDim; i++ {
		dIn[i] = 0
	}
	for o := 0; o < outDim; o++ {
		g := dOut[o]
		if g == 0 {
			continue
		}
		row := d.W[o*inDim : (o+1)*inDim]
		for i := 0; i < inDim; i++ {
			dIn[i] += g * float64(row[i])
		}
	}
}

// ScalarGrad computes the ensemble prediction and exact analytical scalar gradient
// dL/dx = sum_d dLossDOut[d] * d(Mean[d])/dx across input transforms, fused
// LN+FiLM blocks, optional per-block nonlinear LoRA adapters, direct skip
// connections, and inverse output transforms.
func (m *AeroModel) ScalarGrad(taskID string, x []float64, dLossDOut []float64) (ResNetPrediction, []float64, error) {
	if m == nil {
		return ResNetPrediction{}, nil, ErrAeroUnknownTask
	}
	pt, ok := m.tasks[taskID]
	if !ok {
		return ResNetPrediction{}, nil, fmt.Errorf("%w: %s", ErrAeroUnknownTask, taskID)
	}

	ck := &m.Checkpoint
	inDim := pt.inDim
	outDim := pt.outDim
	hDim := ck.HiddenDim
	nBlocks := pt.activeBlocks
	mCount := len(m.members)

	xNorm := make([]float64, inDim)
	dxNormDx := make([]float64, inDim)
	inScale := pt.spec.InputAsinhScale
	for i := 0; i < inDim; i++ {
		xv := pt.spec.XMean[i]
		if i < len(x) && !math.IsNaN(x[i]) && !math.IsInf(x[i], 0) {
			xv = x[i]
		}
		sc := 0.0
		if len(inScale) == inDim {
			sc = inScale[i]
		}
		xNorm[i] = (aeroAsinhTransform(xv, sc) - pt.spec.XMean[i]) * pt.invXStd[i]
		dxNormDx[i] = aeroAsinhDeriv(xv, sc) * pt.invXStd[i]
	}

	type blockCache struct {
		lnXHat   []float64
		lnInvStd float64
		preAct   []float64
		loraPre  []float64
	}
	type memberCache struct {
		blocks       []blockCache
		finalLNXHat  []float64
		finalLNInvSt float64
	}

	caches := make([]memberCache, mCount)
	headOut := make([]float64, 2*outDim)
	skipOut := make([]float64, outDim)
	muNormMean := make([]float64, outDim)
	muNormSqMean := make([]float64, outDim)
	aleaNormVar := make([]float64, outDim)

	for mi := 0; mi < mCount; mi++ {
		mem := &m.members[mi]
		ad := &pt.adapters[mi]
		h := make([]float64, hDim)
		linearF32WInto(&ad.inputProj, xNorm, h)

		bc := make([]blockCache, nBlocks)
		for bi := 0; bi < nBlocks; bi++ {
			blk := &mem.blocks[bi]
			lnXHat := make([]float64, hDim)
			lnOut := make([]float64, hDim)
			invStd := layerNormForwardCache(&ad.fusedLN[bi], h, lnXHat, lnOut, ck.LayerNormEps)

			preAct := make([]float64, hDim)
			linearF32WInto(&blk.fc1, lnOut, preAct)
			actOut := make([]float64, hDim)
			copy(actOut, preAct)
			applyActivationInPlace(actOut, ck.Activation)
			resOut := make([]float64, hDim)
			linearF32WInto(&blk.fc2, actOut, resOut)

			var loraPre []float64
			if ad.hasLoRA {
				loraPre = make([]float64, ad.loraRank)
				linearF32WInto(&ad.loraDown[bi], lnOut, loraPre)
				loraAct := make([]float64, ad.loraRank)
				copy(loraAct, loraPre)
				applyActivationInPlace(loraAct, ck.Activation)
				loraOut := make([]float64, hDim)
				linearF32WInto(&ad.loraUp[bi], loraAct, loraOut)
				for j := 0; j < hDim; j++ {
					h[j] += resOut[j] + loraOut[j]
				}
			} else {
				for j := 0; j < hDim; j++ {
					h[j] += resOut[j]
				}
			}
			bc[bi] = blockCache{
				lnXHat:   lnXHat,
				lnInvStd: invStd,
				preAct:   preAct,
				loraPre:  loraPre,
			}
		}

		finalXHat := make([]float64, hDim)
		feat := make([]float64, hDim)
		finalInvStd := layerNormForwardCache(&mem.finalLN, h, finalXHat, feat, ck.LayerNormEps)
		caches[mi] = memberCache{
			blocks:       bc,
			finalLNXHat:  finalXHat,
			finalLNInvSt: finalInvStd,
		}

		linearF32WInto(&ad.head, feat, headOut)
		linearF32WInto(&ad.skip, xNorm, skipOut)
		for d := 0; d < outDim; d++ {
			mu := headOut[d] + skipOut[d]
			lv := headOut[outDim+d]
			if lv < -10.0 {
				lv = -10.0
			} else if lv > 4.0 {
				lv = 4.0
			}
			muNormMean[d] += mu
			muNormSqMean[d] += mu * mu
			aleaNormVar[d] += math.Exp(lv)
		}
	}

	invM := 1.0 / float64(mCount)
	outScale := pt.spec.OutputAsinhScale
	cal := pt.calibScale
	mean := make([]float64, outDim)
	epiStd := make([]float64, outDim)
	aleaStd := make([]float64, outDim)
	totStd := make([]float64, outDim)
	dMuNorm := make([]float64, outDim)

	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		ys := pt.yStdSafe[d]
		uMean := muEns*ys + pt.spec.YMean[d]
		eU := math.Sqrt(eVarNorm) * ys * cal
		aU := math.Sqrt(aVarNorm) * ys * cal
		tU := math.Sqrt(totVarNorm) * ys * cal

		jac := 1.0
		if len(outScale) == outDim && outScale[d] > 0 {
			mean[d], jac = aeroAsinhInverse(uMean, outScale[d])
			epiStd[d] = eU * jac
			aleaStd[d] = aU * jac
			totStd[d] = tU * jac
		} else {
			mean[d] = uMean
			epiStd[d] = eU
			aleaStd[d] = aU
			totStd[d] = tU
		}

		if d < len(dLossDOut) {
			dMuNorm[d] = dLossDOut[d] * jac * ys * invM
		}
	}

	gradX := make([]float64, inDim)
	dFeat := make([]float64, hDim)
	dH := make([]float64, hDim)
	dAct := make([]float64, hDim)
	dLNOut := make([]float64, hDim)
	dLNLoRA := make([]float64, hDim)
	dResIn := make([]float64, hDim)
	dXNorm := make([]float64, inDim)
	dXSkip := make([]float64, inDim)
	var dLoRA []float64
	if pt.maxLoRARank > 0 {
		dLoRA = make([]float64, pt.maxLoRARank)
	}

	for mi := 0; mi < mCount; mi++ {
		mem := &m.members[mi]
		ad := &pt.adapters[mi]
		mc := &caches[mi]

		clear(dFeat)
		for d := 0; d < outDim; d++ {
			g := dMuNorm[d]
			if g == 0 {
				continue
			}
			row := ad.head.W[d*hDim : (d+1)*hDim]
			for j := 0; j < hDim; j++ {
				dFeat[j] += g * float64(row[j])
			}
		}

		layerNormBackwardInto(&mem.finalLN, mc.finalLNXHat, mc.finalLNInvSt, dFeat, dH)

		for bi := nBlocks - 1; bi >= 0; bi-- {
			blk := &mem.blocks[bi]
			bc := &mc.blocks[bi]

			linearF32WBackwardInto(&blk.fc2, dH, dAct)
			for j := 0; j < hDim; j++ {
				dAct[j] *= resnetActDeriv(bc.preAct[j], ck.Activation)
			}
			linearF32WBackwardInto(&blk.fc1, dAct, dLNOut)

			if ad.hasLoRA {
				dl := dLoRA[:ad.loraRank]
				linearF32WBackwardInto(&ad.loraUp[bi], dH, dl)
				for j := 0; j < ad.loraRank; j++ {
					dl[j] *= resnetActDeriv(bc.loraPre[j], ck.Activation)
				}
				linearF32WBackwardInto(&ad.loraDown[bi], dl, dLNLoRA)
				for j := 0; j < hDim; j++ {
					dLNOut[j] += dLNLoRA[j]
				}
			}

			layerNormBackwardInto(&ad.fusedLN[bi], bc.lnXHat, bc.lnInvStd, dLNOut, dResIn)
			for j := 0; j < hDim; j++ {
				dH[j] += dResIn[j]
			}
		}

		linearF32WBackwardInto(&ad.inputProj, dH, dXNorm)
		linearF32WBackwardInto(&ad.skip, dMuNorm, dXSkip)
		for i := 0; i < inDim; i++ {
			gradX[i] += (dXNorm[i] + dXSkip[i]) * dxNormDx[i]
		}
	}

	return ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}, gradX, nil
}
