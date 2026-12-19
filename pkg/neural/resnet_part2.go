package neural

import (
	"errors"
	"fmt"
	"math"
)

// Predict executes pure-Go Pre-Norm ResNet-MLP deep ensemble forward inference
// with exact Lakshminarayanan mixture variance decomposition:
//
//	mu_ens = mean(mu_k)
//	var_total = mean(exp(logvar_k) + mu_k^2) - mu_ens^2
//
// and denormalizes back to physical SI/dBsm units via YMean, YStd.
func (e *ResNetEnsemble) Predict(x []float64) ResNetPrediction {
	var pred ResNetPrediction
	e.PredictInto(x, &pred)
	return pred
}

// PredictInto executes Predict writing results into dst (reusing existing slice
// capacities when len >= outDim for zero-allocation hot-loop inference).
func (e *ResNetEnsemble) PredictInto(x []float64, dst *ResNetPrediction) {
	if dst == nil {
		return
	}
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		*dst = ResNetPrediction{}
		return
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	mCount := len(ck.Members)

	parallel := hDim >= 256 && mCount >= 2
	// Pad each member's scratch stride to a multiple of 8 float64s (64-byte cache line)
	// when running members concurrently to prevent false sharing across CPU cores.
	memberStride := 4*hDim + 2*outDim
	if parallel {
		memberStride = (memberStride + 7) &^ 7
	}
	memberArea := memberStride
	if parallel {
		memberArea = mCount * memberStride
	}
	need := inDim + 3*outDim + memberArea

	sc := predictScratchPool.Get().(*predictScratch)
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]

	off := 0
	xNorm := buf[off : off+inDim]
	off += inDim
	muNormMean := buf[off : off+outDim]
	off += outDim
	muNormSqMean := buf[off : off+outDim]
	off += outDim
	aleaNormVar := buf[off : off+outDim]
	off += outDim
	work := buf[off : off+memberArea]

	clear(xNorm)
	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)

	for i := 0; i < inDim && i < len(x); i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		xNorm[i] = (x[i] - ck.XMean[i]) / std
	}

	if parallel {
		sc.wg.Add(mCount - 1)
		for mi := 1; mi < mCount; mi++ {
			go evalMemberForward(&sc.wg, &ck.Members[mi], xNorm, ck.LayerNormEps, ck.Activation,
				work[mi*memberStride:(mi+1)*memberStride], hDim, outDim)
		}
		// Calling goroutine evaluates member 0 directly.
		mem0 := &ck.Members[0]
		mw0 := work[0:memberStride]
		mem0.forwardFeatures(xNorm, ck.LayerNormEps, ck.Activation,
			mw0[0:hDim], mw0[hDim:2*hDim], mw0[2*hDim:3*hDim], mw0[3*hDim:4*hDim])
		linearInto(&mem0.Head, mw0[3*hDim:4*hDim], mw0[4*hDim:4*hDim+2*outDim])
		sc.wg.Wait()

		for mi := 0; mi < mCount; mi++ {
			headOut := work[mi*memberStride+4*hDim : mi*memberStride+4*hDim+2*outDim]
			for d := 0; d < outDim; d++ {
				mu := headOut[d]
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
	} else {
		h := work[0:hDim]
		tmp1 := work[hDim : 2*hDim]
		tmp2 := work[2*hDim : 3*hDim]
		feat := work[3*hDim : 4*hDim]
		headOut := work[4*hDim : 4*hDim+2*outDim]

		for mi := range ck.Members {
			mem := &ck.Members[mi]
			mem.forwardFeatures(xNorm, ck.LayerNormEps, ck.Activation, h, tmp1, tmp2, feat)
			linearInto(&mem.Head, feat, headOut)

			for d := 0; d < outDim; d++ {
				mu := headOut[d]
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
	}

	invM := 1.0 / float64(mCount)
	var mean, epiStd, aleaStd, totStd []float64
	if cap(dst.Mean) >= outDim && cap(dst.EpistemicStd) >= outDim && cap(dst.AleatoricStd) >= outDim && cap(dst.TotalStd) >= outDim {
		mean = dst.Mean[:outDim]
		epiStd = dst.EpistemicStd[:outDim]
		aleaStd = dst.AleatoricStd[:outDim]
		totStd = dst.TotalStd[:outDim]
	} else {
		outSlab := make([]float64, 4*outDim)
		mean = outSlab[0:outDim:outDim]
		epiStd = outSlab[outDim : 2*outDim : 2*outDim]
		aleaStd = outSlab[2*outDim : 3*outDim : 3*outDim]
		totStd = outSlab[3*outDim : 4*outDim : 4*outDim]
	}

	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		mean[d] = muEns*ys + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * ys
		aleaStd[d] = math.Sqrt(aVarNorm) * ys
		totStd[d] = math.Sqrt(totVarNorm) * ys
	}

	predictScratchPool.Put(sc)

	dst.Mean = mean
	dst.EpistemicStd = epiStd
	dst.AleatoricStd = aleaStd
	dst.TotalStd = totStd
}

// ForwardWithGrad runs exact ensemble inference together with analytical
// backpropagation through every ResNet block (LayerNorm, activation, residual
// skip connections, and input/output normalization).
//
// It returns:
//   - pred: denormalized ensemble prediction and uncertainty
//   - jacobian: [OutDim][InDim] matrix where jacobian[d][i] = d(Mean[d])/d(x[i])
//   - gradX: [InDim] scalar objective gradient dL/dx = J^T * dLossDOut when
//     len(dLossDOut) == OutDim (nil if dLossDOut is empty).
func (e *ResNetEnsemble) ForwardWithGrad(x []float64, dLossDOut []float64) (pred ResNetPrediction, jacobian [][]float64, gradX []float64) {
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		return ResNetPrediction{}, nil, nil
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	mCount := len(ck.Members)

	maxBlkFloats := 0
	for mi := range ck.Members {
		needBlk := 6 * hDim
		for bi := range ck.Members[mi].Blocks {
			needBlk += hDim + ck.Members[mi].Blocks[bi].FC1.OutDim
		}
		if needBlk > maxBlkFloats {
			maxBlkFloats = needBlk
		}
	}
	need := 3*inDim + 7*outDim + maxBlkFloats + 5*hDim
	sc, ok := gradScratchPool.Get().(*gradScratch)
	if !ok {
		sc = &gradScratch{}
	}
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]
	defer gradScratchPool.Put(sc)

	off := 0
	xNorm := buf[off : off+inDim]
	off += inDim
	invXStd := buf[off : off+inDim]
	off += inDim
	dXNorm := buf[off : off+inDim]
	off += inDim
	headOut := buf[off : off+2*outDim]
	off += 2 * outDim
	muNormMean := buf[off : off+outDim]
	off += outDim
	muNormSqMean := buf[off : off+outDim]
	off += outDim
	aleaNormVar := buf[off : off+outDim]
	off += outDim
	yStd := buf[off : off+outDim]
	off += outDim
	dHeadMu := buf[off : off+outDim]
	off += outDim
	fwdSlab := buf[off : off+maxBlkFloats]
	off += maxBlkFloats
	bwdSlab := buf[off : off+5*hDim]

	clear(xNorm)
	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)

	for i := 0; i < inDim; i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		invXStd[i] = 1.0 / std
		if i < len(x) {
			xNorm[i] = (x[i] - ck.XMean[i]) * invXStd[i]
		}
	}

	jacSlab := make([]float64, outDim*inDim)
	jacobian = make([][]float64, outDim)
	for d := 0; d < outDim; d++ {
		jacobian[d] = jacSlab[d*inDim : (d+1)*inDim : (d+1)*inDim]
	}

	invM := 1.0 / float64(mCount)
	for d := 0; d < outDim; d++ {
		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		yStd[d] = ys
	}

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		cache := mem.forwardFeaturesWithCacheInto(xNorm, ck.LayerNormEps, ck.Activation, sc, fwdSlab)
		linearInto(&mem.Head, cache.feat, headOut)

		for d := 0; d < outDim; d++ {
			mu := headOut[d]
			lv := clampLogVar(headOut[outDim+d])
			muNormMean[d] += mu
			muNormSqMean[d] += mu * mu
			aleaNormVar[d] += math.Exp(lv)
		}

		for d := 0; d < outDim; d++ {
			clear(dHeadMu)
			dHeadMu[d] = yStd[d] * invM
			mem.backwardToInputNormInto(&cache, dHeadMu, ck.Activation, dXNorm, bwdSlab)
			jRow := jacobian[d]
			for i := 0; i < inDim; i++ {
				jRow[i] += dXNorm[i] * invXStd[i]
			}
		}
	}

	outSlab := make([]float64, 4*outDim)
	mean := outSlab[0:outDim:outDim]
	epiStd := outSlab[outDim : 2*outDim : 2*outDim]
	aleaStd := outSlab[2*outDim : 3*outDim : 3*outDim]
	totStd := outSlab[3*outDim : 4*outDim : 4*outDim]
	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		mean[d] = muEns*yStd[d] + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * yStd[d]
		aleaStd[d] = math.Sqrt(aVarNorm) * yStd[d]
		totStd[d] = math.Sqrt(totVarNorm) * yStd[d]
	}

	pred = ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}

	if len(dLossDOut) == outDim {
		gradX = make([]float64, inDim)
		for d := 0; d < outDim; d++ {
			w := dLossDOut[d]
			if w == 0 {
				continue
			}
			jRow := jacobian[d]
			for i := 0; i < inDim; i++ {
				gradX[i] += w * jRow[i]
			}
		}
	}

	return pred, jacobian, gradX
}

// ScalarGrad computes the ensemble prediction and exact scalar objective gradient
// dL/dx = sum_d dLossDOut[d] * d(Mean[d])/dx in a single backward pass per member.
func (e *ResNetEnsemble) ScalarGrad(x []float64, dLossDOut []float64) (pred ResNetPrediction, gradX []float64) {
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		return ResNetPrediction{}, nil
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	mCount := len(ck.Members)

	maxBlkFloats := 0
	for mi := range ck.Members {
		needBlk := 6 * hDim
		for bi := range ck.Members[mi].Blocks {
			needBlk += hDim + ck.Members[mi].Blocks[bi].FC1.OutDim
		}
		if needBlk > maxBlkFloats {
			maxBlkFloats = needBlk
		}
	}
	need := 3*inDim + 7*outDim + maxBlkFloats + 5*hDim
	sc, ok := gradScratchPool.Get().(*gradScratch)
	if !ok {
		sc = &gradScratch{}
	}
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]
	defer gradScratchPool.Put(sc)

	off := 0
	xNorm := buf[off : off+inDim]
	off += inDim
	invXStd := buf[off : off+inDim]
	off += inDim
	dXNorm := buf[off : off+inDim]
	off += inDim
	headOut := buf[off : off+2*outDim]
	off += 2 * outDim
	muNormMean := buf[off : off+outDim]
	off += outDim
	muNormSqMean := buf[off : off+outDim]
	off += outDim
	aleaNormVar := buf[off : off+outDim]
	off += outDim
	yStd := buf[off : off+outDim]
	off += outDim
	dHeadMu := buf[off : off+outDim]
	off += outDim
	fwdSlab := buf[off : off+maxBlkFloats]
	off += maxBlkFloats
	bwdSlab := buf[off : off+5*hDim]

	clear(xNorm)
	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)
	clear(dHeadMu)

	for i := 0; i < inDim; i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		invXStd[i] = 1.0 / std
		if i < len(x) {
			xNorm[i] = (x[i] - ck.XMean[i]) * invXStd[i]
		}
	}

	invM := 1.0 / float64(mCount)
	for d := 0; d < outDim; d++ {
		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		yStd[d] = ys
		if d < len(dLossDOut) {
			dHeadMu[d] = dLossDOut[d] * ys * invM
		}
	}

	gradX = make([]float64, inDim)

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		cache := mem.forwardFeaturesWithCacheInto(xNorm, ck.LayerNormEps, ck.Activation, sc, fwdSlab)
		linearInto(&mem.Head, cache.feat, headOut)

		for d := 0; d < outDim; d++ {
			mu := headOut[d]
			lv := clampLogVar(headOut[outDim+d])
			muNormMean[d] += mu
			muNormSqMean[d] += mu * mu
			aleaNormVar[d] += math.Exp(lv)
		}

		mem.backwardToInputNormInto(&cache, dHeadMu, ck.Activation, dXNorm, bwdSlab)
		for i := 0; i < inDim; i++ {
			gradX[i] += dXNorm[i] * invXStd[i]
		}
	}

	outSlab := make([]float64, 4*outDim)
	mean := outSlab[0:outDim:outDim]
	epiStd := outSlab[outDim : 2*outDim : 2*outDim]
	aleaStd := outSlab[2*outDim : 3*outDim : 3*outDim]
	totStd := outSlab[3*outDim : 4*outDim : 4*outDim]
	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		mean[d] = muEns*yStd[d] + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * yStd[d]
		aleaStd[d] = math.Sqrt(aVarNorm) * yStd[d]
		totStd[d] = math.Sqrt(totVarNorm) * yStd[d]
	}

	return ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}, gradX
}

// FineTune performs fast online Adam adaptation of the heteroscedastic output heads
// (Gaussian NLL loss) on newly collected exact physics evaluations.
func (e *ResNetEnsemble) FineTune(xs, ys [][]float64, epochs int, lr float64) (valR2, valMAE, cov95 float64, err error) {
	if e == nil || len(e.Checkpoint.Members) == 0 {
		return 0, 0, 0, errors.New("neural: uninitialized ResNetEnsemble")
	}
	n := len(xs)
	if n == 0 || len(ys) != n {
		return 0, 0, 0, errors.New("neural: empty or mismatched fine-tune dataset")
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	if inDim <= 0 || outDim <= 0 || hDim <= 0 {
		return 0, 0, 0, errors.New("neural: invalid checkpoint dimensions")
	}
	for i := 0; i < n; i++ {
		if len(xs[i]) != inDim || len(ys[i]) != outDim {
			return 0, 0, 0, fmt.Errorf("neural: sample %d dimension mismatch (got %d/%d, want %d/%d)", i, len(xs[i]), len(ys[i]), inDim, outDim)
		}
	}
	if epochs < 1 {
		epochs = 25
	}
	if lr <= 0 {
		lr = 0.015
	}
	if len(e.headMW) != len(e.Checkpoint.Members) {
		e.initAdamState()
	}

	if ck.NumSamples == 0 {
		ck.XMean = make([]float64, inDim)
		ck.XStd = make([]float64, inDim)
		ck.YMean = make([]float64, outDim)
		ck.YStd = make([]float64, outDim)
		for i := 0; i < n; i++ {
			for d := 0; d < inDim; d++ {
				ck.XMean[d] += xs[i][d]
			}
			for d := 0; d < outDim; d++ {
				ck.YMean[d] += ys[i][d]
			}
		}
		invN := 1.0 / float64(n)
		for d := range ck.XMean {
			ck.XMean[d] *= invN
		}
		for d := range ck.YMean {
			ck.YMean[d] *= invN
		}
		for i := 0; i < n; i++ {
			for d := 0; d < inDim; d++ {
				diff := xs[i][d] - ck.XMean[d]
				ck.XStd[d] += diff * diff
			}
			for d := 0; d < outDim; d++ {
				diff := ys[i][d] - ck.YMean[d]
				ck.YStd[d] += diff * diff
			}
		}
		for d := range ck.XStd {
			ck.XStd[d] = math.Sqrt(ck.XStd[d] * invN)
			if ck.XStd[d] < 1e-6 {
				ck.XStd[d] = 1.0
			}
		}
		for d := range ck.YStd {
			ck.YStd[d] = math.Sqrt(ck.YStd[d] * invN)
			if ck.YStd[d] < 1e-6 {
				ck.YStd[d] = 1.0
			}
		}
	}

	xNorm := make([][]float64, n)
	yNorm := make([][]float64, n)
	for i := 0; i < n; i++ {
		xn := make([]float64, inDim)
		for d := 0; d < inDim; d++ {
			std := ck.XStd[d]
			if std < 1e-8 {
				std = 1.0
			}
			xn[d] = (xs[i][d] - ck.XMean[d]) / std
		}
		yn := make([]float64, outDim)
		for d := 0; d < outDim; d++ {
			std := ck.YStd[d]
			if std < 1e-8 {
				std = 1.0
			}
			yn[d] = (ys[i][d] - ck.YMean[d]) / std
		}
		xNorm[i] = xn
		yNorm[i] = yn
	}

	const (
		beta1 = 0.9
		beta2 = 0.999
		eps   = 1e-8
	)
	invN := 1.0 / float64(n)
	hBuf := make([]float64, hDim)
	tmp1 := make([]float64, hDim)
	tmp2 := make([]float64, hDim)

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		feats := make([][]float64, n)
		for i := 0; i < n; i++ {
			fOut := make([]float64, hDim)
			mem.forwardFeatures(xNorm[i], ck.LayerNormEps, ck.Activation, hBuf, tmp1, tmp2, fOut)
			feats[i] = fOut
		}

		headOut := make([]float64, 2*outDim)
		gW := make([]float64, len(mem.Head.W))
		gB := make([]float64, len(mem.Head.B))

		for ep := 0; ep < epochs; ep++ {
			for k := range gW {
				gW[k] = 0
			}
			for k := range gB {
				gB[k] = 0
			}
			for i := 0; i < n; i++ {
				fVec := feats[i]
				linearInto(&mem.Head, fVec, headOut)
				for d := 0; d < outDim; d++ {
					mu := headOut[d]
					lv := headOut[outDim+d]
					if lv < -10.0 {
						lv = -10.0
					} else if lv > 4.0 {
						lv = 4.0
					}
					invVar := math.Exp(-lv)
					diff := mu - yNorm[i][d]
					dMu := invN * invVar * diff
					dLv := invN * 0.5 * (1.0 - invVar*diff*diff)

					gB[d] += dMu
					gB[outDim+d] += dLv
					offMu := d * hDim
					offLv := (outDim + d) * hDim
					for j := 0; j < hDim; j++ {
						gW[offMu+j] += dMu * fVec[j]
						gW[offLv+j] += dLv * fVec[j]
					}
				}
			}

			step := e.step + ep + 1
			bc1 := 1.0 - math.Pow(beta1, float64(step))
			bc2 := 1.0 - math.Pow(beta2, float64(step))
			for k := range mem.Head.W {
				g := gW[k] + 1e-4*mem.Head.W[k]
				e.headMW[mi][k] = beta1*e.headMW[mi][k] + (1.0-beta1)*g
				e.headVW[mi][k] = beta2*e.headVW[mi][k] + (1.0-beta2)*g*g
				mem.Head.W[k] -= lr * (e.headMW[mi][k] / bc1) / (math.Sqrt(e.headVW[mi][k]/bc2) + eps)
			}
			for k := range mem.Head.B {
				g := gB[k]
				e.headMB[mi][k] = beta1*e.headMB[mi][k] + (1.0-beta1)*g
				e.headVB[mi][k] = beta2*e.headVB[mi][k] + (1.0-beta2)*g*g
				mem.Head.B[k] -= lr * (e.headMB[mi][k] / bc1) / (math.Sqrt(e.headVB[mi][k]/bc2) + eps)
			}
		}
	}
	e.step += epochs

	ssRes, ssTot, absErr := 0.0, 0.0, 0.0
	perRes := make([]float64, outDim)
	perTot := make([]float64, outDim)
	perMAE := make([]float64, outDim)
	covered := 0
	for i := 0; i < n; i++ {
		pred := e.Predict(xs[i])
		for d := 0; d < outDim; d++ {
			diff := ys[i][d] - pred.Mean[d]
			ssRes += diff * diff
			absErr += math.Abs(diff)
			tot := ys[i][d] - ck.YMean[d]
			ssTot += tot * tot
			perRes[d] += diff * diff
			perTot[d] += tot * tot
			perMAE[d] += math.Abs(diff)
			if math.Abs(diff) <= 1.96*math.Max(1e-6, pred.TotalStd[d]) {
				covered++
			}
		}
	}
	valR2 = 1.0
	if ssTot > 1e-12 {
		valR2 = 1.0 - ssRes/ssTot
	}
	valMAE = absErr / float64(n*outDim)
	cov95 = float64(covered) / float64(n*outDim)

	r2Per := make([]float64, outDim)
	maePer := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		if perTot[d] > 1e-12 {
			r2Per[d] = 1.0 - perRes[d]/perTot[d]
		} else {
			r2Per[d] = 1.0
		}
		maePer[d] = perMAE[d] / float64(n)
	}
	ck.ValR2 = valR2
	ck.ValMAE = valMAE
	ck.ValR2PerOutput = r2Per
	ck.ValMAEPerOutput = maePer
	ck.Coverage95 = cov95
	ck.NumSamples += n
	return valR2, valMAE, cov95, nil
}
