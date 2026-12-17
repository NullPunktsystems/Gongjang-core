package neural

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// ErrAeroUnknownPolicy is returned when a requested policy ID is absent.
var ErrAeroUnknownPolicy = errors.New("neural: unknown aero policy id")

// ErrAeroAllToolsMasked is returned when allowMask blocks every tool in the policy catalog.
var ErrAeroAllToolsMasked = errors.New("neural: all policy tools masked out")

// AeroPolicyToolSpec describes one canonical codemode tool selectable by a policy.
type AeroPolicyToolSpec struct {
	ToolName      string     `json:"tool_name"`
	ReadOnly      bool       `json:"read_only"`
	GateFeature   string     `json:"gate_feature,omitempty"`
	ArgNames      []string   `json:"arg_names,omitempty"`
	ArgMin        []float64  `json:"arg_min,omitempty"`
	ArgMax        []float64  `json:"arg_max,omitempty"`
	ArgIsInt      []bool     `json:"arg_is_int,omitempty"`
	ArgIsBool     []bool     `json:"arg_is_bool,omitempty"`
	ArgEnumValues [][]string `json:"arg_enum_values,omitempty"`
	ArgAsinhScale []float64  `json:"arg_asinh_scale,omitempty"`
	YMean         []float64  `json:"y_mean,omitempty"`
	YStd          []float64  `json:"y_std,omitempty"`
	CalibScale    float64    `json:"calib_scale,omitempty"`
}

// AeroPolicySpec defines one discrete-tool + continuous-arg policy head fused into Aero.
type AeroPolicySpec struct {
	ID              string               `json:"id"`
	App             string               `json:"app,omitempty"`
	StateNames      []string             `json:"state_names"`
	GoalNames       []string             `json:"goal_names"`
	XMean           []float64            `json:"x_mean"`
	XStd            []float64            `json:"x_std"`
	InputAsinhScale []float64            `json:"input_asinh_scale,omitempty"`
	Tools           []AeroPolicyToolSpec `json:"tools"`
	AbstainIndex    int                  `json:"abstain_index"`
	ActiveBlocks    int                  `json:"active_blocks,omitempty"`
	RouterTemp      float64              `json:"router_temp,omitempty"`
	IDDisagreeRef   float64              `json:"id_disagree_ref,omitempty"`
	NumSamples      int                  `json:"num_samples,omitempty"`
	ValTop1Acc      float64              `json:"val_top1_acc,omitempty"`
	ValArgR2        float64              `json:"val_arg_r2,omitempty"`
}

// AeroToolArgHead predicts [mu_norm, logvar_norm] for one tool's arguments conditioned on h & x_norm.
type AeroToolArgHead struct {
	FilmGamma []float64   `json:"film_gamma,omitempty"`
	FilmBeta  []float64   `json:"film_beta,omitempty"`
	Head      DenseParams `json:"head"`
	Skip      DenseParams `json:"skip"`
}

// AeroPolicyAdapter holds one ensemble member's policy weights sharing the AeroMember trunk.
type AeroPolicyAdapter struct {
	InputProj     DenseParams        `json:"input_proj"`
	PolicyBias    []float64          `json:"policy_bias"`
	BlockFiLM     []AeroFiLM         `json:"block_film"`
	BlockAdapters []AeroBlockAdapter `json:"block_adapters,omitempty"`
	RouterHead    DenseParams        `json:"router_head"`
	RouterSkip    DenseParams        `json:"router_skip,omitempty"`
	ArgHeads      []AeroToolArgHead  `json:"arg_heads"`
}

// AeroToolDecision holds zero-alloc reusable inference output from SelectToolInto.
type AeroToolDecision struct {
	ToolIndex    int
	ToolName     string
	Confidence   float64
	Entropy      float64
	Disagreement float64
	OODRatio     float64
	Abstained    bool
	Probs        []float64
	ArgMean      []float64
	ArgStd       []float64
}

type aeroFusedArgHead struct {
	hasHead bool
	head    denseF32W // optional FiLM pre-fused into W and B at load time
	hasSkip bool
	skip    denseF32W
}

type aeroFusedPolicyAdapter struct {
	inputProj     denseF32W
	fusedLN       []LayerNormParams
	hasLoRA       bool
	loraRank      int
	loraDown      []denseF32W
	loraUp        []denseF32W
	routerHead    denseF32W
	hasRouterSkip bool
	routerSkip    denseF32W
	argHeads      []aeroFusedArgHead
}

type aeroPreparedPolicyTool struct {
	spec       AeroPolicyToolSpec
	nArgs      int
	yMeanSafe  []float64
	yStdSafe   []float64
	calibScale float64
}

type aeroPreparedPolicy struct {
	spec          AeroPolicySpec
	stateDim      int
	goalDim       int
	inDim         int
	numTools      int
	maxArgs       int
	activeBlocks  int
	maxLoRARank   int
	invXStd       []float64
	routerTemp    float64
	invRouterTemp float64
	idDisagreeRef float64
	tools         []aeroPreparedPolicyTool
	adapters      []aeroFusedPolicyAdapter
}

func prepareAeroPolicies(ck *AeroCheckpoint) (map[string]*aeroPreparedPolicy, []string, error) {
	if len(ck.Policies) == 0 {
		return nil, nil, nil
	}
	policyIDs := make([]string, 0, len(ck.Policies))
	for id := range ck.Policies {
		policyIDs = append(policyIDs, id)
	}
	sort.Strings(policyIDs)

	mCount := len(ck.Members)
	hDim := ck.HiddenDim
	prepared := make(map[string]*aeroPreparedPolicy, len(ck.Policies))

	for _, id := range policyIDs {
		spec := ck.Policies[id]
		if spec.ID == "" {
			spec.ID = id
		}
		stateDim := len(spec.StateNames)
		goalDim := len(spec.GoalNames)
		inDim := stateDim + goalDim
		numTools := len(spec.Tools)
		if inDim <= 0 || numTools <= 0 || len(spec.XMean) != inDim || len(spec.XStd) != inDim {
			return nil, nil, fmt.Errorf("neural: aero policy %q invalid state/goal/tools stats", id)
		}
		if len(spec.InputAsinhScale) != 0 && len(spec.InputAsinhScale) != inDim {
			return nil, nil, fmt.Errorf("neural: aero policy %q input_asinh_scale length mismatch", id)
		}
		if spec.AbstainIndex < -1 || spec.AbstainIndex >= numTools {
			return nil, nil, fmt.Errorf("neural: aero policy %q invalid abstain_index %d", id, spec.AbstainIndex)
		}

		activeBlocks := ck.NumBlocks
		if spec.ActiveBlocks > 0 && spec.ActiveBlocks <= ck.NumBlocks {
			activeBlocks = spec.ActiveBlocks
		}
		routerTemp := spec.RouterTemp
		if routerTemp <= 0 || math.IsNaN(routerTemp) || math.IsInf(routerTemp, 0) {
			routerTemp = 1.0
		}
		idRef := spec.IDDisagreeRef
		if idRef < 1e-6 || math.IsNaN(idRef) || math.IsInf(idRef, 0) {
			idRef = 1e-6
		}

		invX := make([]float64, inDim)
		for i := 0; i < inDim; i++ {
			s := spec.XStd[i]
			if s < 1e-8 || math.IsNaN(s) || math.IsInf(s, 0) {
				s = 1.0
			}
			invX[i] = 1.0 / s
		}

		prepTools := make([]aeroPreparedPolicyTool, numTools)
		maxArgs := 0
		for ti := 0; ti < numTools; ti++ {
			ts := spec.Tools[ti]
			nArgs := len(ts.ArgNames)
			if nArgs > maxArgs {
				maxArgs = nArgs
			}
			if len(ts.YMean) != 0 && len(ts.YMean) != nArgs {
				return nil, nil, fmt.Errorf("neural: aero policy %q tool %d y_mean length mismatch", id, ti)
			}
			if len(ts.YStd) != 0 && len(ts.YStd) != nArgs {
				return nil, nil, fmt.Errorf("neural: aero policy %q tool %d y_std length mismatch", id, ti)
			}
			if len(ts.ArgAsinhScale) != 0 && len(ts.ArgAsinhScale) != nArgs {
				return nil, nil, fmt.Errorf("neural: aero policy %q tool %d arg_asinh_scale length mismatch", id, ti)
			}
			yMean := make([]float64, nArgs)
			yStd := make([]float64, nArgs)
			for d := 0; d < nArgs; d++ {
				if d < len(ts.YMean) && !math.IsNaN(ts.YMean[d]) && !math.IsInf(ts.YMean[d], 0) {
					yMean[d] = ts.YMean[d]
				}
				s := 1.0
				if d < len(ts.YStd) {
					s = ts.YStd[d]
				}
				if s < 1e-8 || math.IsNaN(s) || math.IsInf(s, 0) {
					s = 1.0
				}
				yStd[d] = s
			}
			cal := ts.CalibScale
			if cal <= 0 || math.IsNaN(cal) || math.IsInf(cal, 0) {
				cal = 1.0
			}
			prepTools[ti] = aeroPreparedPolicyTool{
				spec:       ts,
				nArgs:      nArgs,
				yMeanSafe:  yMean,
				yStdSafe:   yStd,
				calibScale: cal,
			}
		}

		maxRank := 0
		adapters := make([]aeroFusedPolicyAdapter, mCount)
		for mi := 0; mi < mCount; mi++ {
			mem := &ck.Members[mi]
			ad, ok := mem.Policies[id]
			if !ok {
				return nil, nil, fmt.Errorf("neural: aero member %d missing adapter for policy %q", mi, id)
			}
			if ad.InputProj.InDim != inDim || ad.InputProj.OutDim != hDim ||
				len(ad.InputProj.W) != inDim*hDim || len(ad.InputProj.B) != hDim ||
				len(ad.PolicyBias) != hDim || len(ad.BlockFiLM) < activeBlocks ||
				ad.RouterHead.InDim != hDim || ad.RouterHead.OutDim != numTools ||
				len(ad.RouterHead.W) != hDim*numTools || len(ad.RouterHead.B) != numTools ||
				len(ad.ArgHeads) != numTools {
				return nil, nil, fmt.Errorf("neural: aero member %d policy %q adapter shape mismatch", mi, id)
			}

			inProj := makeDenseF32W(&ad.InputProj)
			for j := 0; j < hDim; j++ {
				inProj.B[j] += ad.PolicyBias[j]
			}

			fusedLN := make([]LayerNormParams, activeBlocks)
			for bi := 0; bi < activeBlocks; bi++ {
				f := &ad.BlockFiLM[bi]
				if len(f.Gamma) != hDim || len(f.Beta) != hDim {
					return nil, nil, fmt.Errorf("neural: aero member %d policy %q block %d FiLM mismatch", mi, id, bi)
				}
				ln := &mem.Blocks[bi].LN
				fg := make([]float64, hDim)
				fb := make([]float64, hDim)
				for j := 0; j < hDim; j++ {
					scale := 1.0 + f.Gamma[j]
					fg[j] = scale * ln.Gamma[j]
					fb[j] = scale*ln.Beta[j] + f.Beta[j]
				}
				fusedLN[bi] = LayerNormParams{Gamma: fg, Beta: fb}
			}

			fa := aeroFusedPolicyAdapter{
				inputProj:  inProj,
				fusedLN:    fusedLN,
				routerHead: makeDenseF32W(&ad.RouterHead),
			}

			if ad.RouterSkip.InDim > 0 || len(ad.RouterSkip.W) > 0 || len(ad.RouterSkip.B) > 0 {
				if ad.RouterSkip.InDim != inDim || ad.RouterSkip.OutDim != numTools ||
					len(ad.RouterSkip.W) != inDim*numTools || len(ad.RouterSkip.B) != numTools {
					return nil, nil, fmt.Errorf("neural: aero member %d policy %q router_skip shape mismatch", mi, id)
				}
				fa.hasRouterSkip = true
				fa.routerSkip = makeDenseF32W(&ad.RouterSkip)
			}

			if len(ad.BlockAdapters) > 0 {
				if len(ad.BlockAdapters) < activeBlocks {
					return nil, nil, fmt.Errorf("neural: aero member %d policy %q block_adapters count %d < %d", mi, id, len(ad.BlockAdapters), activeBlocks)
				}
				rank := ad.BlockAdapters[0].Down.OutDim
				if rank <= 0 {
					return nil, nil, fmt.Errorf("neural: aero member %d policy %q invalid adapter rank %d", mi, id, rank)
				}
				fa.hasLoRA = true
				fa.loraRank = rank
				if rank > maxRank {
					maxRank = rank
				}
				fa.loraDown = make([]denseF32W, activeBlocks)
				fa.loraUp = make([]denseF32W, activeBlocks)
				for bi := 0; bi < activeBlocks; bi++ {
					ba := &ad.BlockAdapters[bi]
					if ba.Down.InDim != hDim || ba.Down.OutDim != rank ||
						len(ba.Down.W) != hDim*rank || len(ba.Down.B) != rank ||
						ba.Up.InDim != rank || ba.Up.OutDim != hDim ||
						len(ba.Up.W) != rank*hDim || len(ba.Up.B) != hDim {
						return nil, nil, fmt.Errorf("neural: aero member %d policy %q block %d adapter shape mismatch", mi, id, bi)
					}
					fa.loraDown[bi] = makeDenseF32W(&ba.Down)
					fa.loraUp[bi] = makeDenseF32W(&ba.Up)
				}
			}

			fusedArgs := make([]aeroFusedArgHead, numTools)
			for ti := 0; ti < numTools; ti++ {
				nArgs := prepTools[ti].nArgs
				ah := &ad.ArgHeads[ti]
				if nArgs == 0 {
					continue
				}
				if ah.Head.InDim != hDim || ah.Head.OutDim != 2*nArgs ||
					len(ah.Head.W) != hDim*2*nArgs || len(ah.Head.B) != 2*nArgs {
					return nil, nil, fmt.Errorf("neural: aero member %d policy %q tool %d arg head shape mismatch", mi, id, ti)
				}
				fusedHead := ah.Head
				if len(ah.FilmGamma) > 0 || len(ah.FilmBeta) > 0 {
					if len(ah.FilmGamma) != hDim || len(ah.FilmBeta) != hDim {
						return nil, nil, fmt.Errorf("neural: aero member %d policy %q tool %d arg FiLM mismatch", mi, id, ti)
					}
					// Pre-fuse FiLM(feat) = (1+gamma)*feat + beta directly into Head.W and Head.B.
					outD := ah.Head.OutDim
					wFused := make([]float64, outD*hDim)
					bFused := make([]float64, outD)
					for o := 0; o < outD; o++ {
						bAcc := ah.Head.B[o]
						rowOff := o * hDim
						for j := 0; j < hDim; j++ {
							w := ah.Head.W[rowOff+j]
							bAcc += w * ah.FilmBeta[j]
							wFused[rowOff+j] = w * (1.0 + ah.FilmGamma[j])
						}
						bFused[o] = bAcc
					}
					fusedHead = DenseParams{InDim: hDim, OutDim: outD, W: wFused, B: bFused}
				}
				fah := aeroFusedArgHead{
					hasHead: true,
					head:    makeDenseF32W(&fusedHead),
				}
				if ah.Skip.InDim > 0 || len(ah.Skip.W) > 0 || len(ah.Skip.B) > 0 {
					if ah.Skip.InDim != inDim || ah.Skip.OutDim != nArgs ||
						len(ah.Skip.W) != inDim*nArgs || len(ah.Skip.B) != nArgs {
						return nil, nil, fmt.Errorf("neural: aero member %d policy %q tool %d arg skip shape mismatch", mi, id, ti)
					}
					fah.hasSkip = true
					fah.skip = makeDenseF32W(&ah.Skip)
				}
				fusedArgs[ti] = fah
			}
			fa.argHeads = fusedArgs
			adapters[mi] = fa
		}

		prepared[id] = &aeroPreparedPolicy{
			spec:          spec,
			stateDim:      stateDim,
			goalDim:       goalDim,
			inDim:         inDim,
			numTools:      numTools,
			maxArgs:       maxArgs,
			activeBlocks:  activeBlocks,
			maxLoRARank:   maxRank,
			invXStd:       invX,
			routerTemp:    routerTemp,
			invRouterTemp: 1.0 / routerTemp,
			idDisagreeRef: idRef,
			tools:         prepTools,
			adapters:      adapters,
		}
	}

	return prepared, policyIDs, nil
}

// PolicyIDs returns the sorted list of policy IDs supported by this AeroModel.
func (m *AeroModel) PolicyIDs() []string {
	if m == nil || len(m.policyIDs) == 0 {
		return nil
	}
	out := make([]string, len(m.policyIDs))
	copy(out, m.policyIDs)
	return out
}

// PolicySpec returns the metadata for one policy ID.
func (m *AeroModel) PolicySpec(policyID string) (AeroPolicySpec, bool) {
	if m == nil {
		return AeroPolicySpec{}, false
	}
	pp, ok := m.policies[policyID]
	if !ok {
		return AeroPolicySpec{}, false
	}
	return pp.spec, true
}

// SelectToolInto executes zero-allocation pure-Go masked tool routing and FiLM
// argument prediction for policyID, reusing slice capacities in out.
func (m *AeroModel) SelectToolInto(policyID string, state, goal []float64, allowMask []bool, out *AeroToolDecision) error {
	if out == nil {
		return nil
	}
	if m == nil {
		resetDecision(out)
		return ErrAeroUnknownPolicy
	}
	pp, ok := m.policies[policyID]
	if !ok {
		resetDecision(out)
		return fmt.Errorf("%w: %s", ErrAeroUnknownPolicy, policyID)
	}

	numTools := pp.numTools
	useMask := len(allowMask) > 0
	allowedCount := 0
	firstAllowed := -1
	for ti := 0; ti < numTools; ti++ {
		if !useMask || (ti < len(allowMask) && allowMask[ti]) {
			if firstAllowed < 0 {
				firstAllowed = ti
			}
			allowedCount++
		}
	}
	if allowedCount == 0 {
		resetDecision(out)
		return ErrAeroAllToolsMasked
	}

	if allowedCount == 1 && pp.tools[firstAllowed].nArgs == 0 {
		if cap(out.Probs) >= numTools {
			out.Probs = out.Probs[:numTools]
		} else {
			out.Probs = make([]float64, numTools)
		}
		clear(out.Probs)
		out.Probs[firstAllowed] = 1.0
		out.ArgMean = out.ArgMean[:0]
		out.ArgStd = out.ArgStd[:0]
		out.ToolIndex = firstAllowed
		out.ToolName = pp.tools[firstAllowed].spec.ToolName
		out.Confidence = 1.0
		out.Entropy = 0
		out.Disagreement = 0
		out.OODRatio = 0
		out.Abstained = firstAllowed == pp.spec.AbstainIndex
		return nil
	}

	ck := &m.Checkpoint
	inDim := pp.inDim
	stateDim := pp.stateDim
	hDim := ck.HiddenDim
	mCount := len(m.members)
	activeBlocks := pp.activeBlocks
	maxArgs := pp.maxArgs

	need := inDim + 3*hDim + mCount*hDim + pp.maxLoRARank + 4*numTools + 6*maxArgs
	sc := aeroScratchPool.Get().(*aeroScratch)
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]

	off := 0
	xNorm := buf[off : off+inDim]
	off += inDim
	h := buf[off : off+hDim]
	off += hDim
	tmp1 := buf[off : off+hDim]
	off += hDim
	tmp2 := buf[off : off+hDim]
	off += hDim
	feats := buf[off : off+mCount*hDim]
	off += mCount * hDim
	loraBuf := buf[off : off+pp.maxLoRARank]
	off += pp.maxLoRARank
	logits := buf[off : off+numTools]
	off += numTools
	routerSkipOut := buf[off : off+numTools]
	off += numTools
	meanProbs := buf[off : off+numTools]
	off += numTools
	mp := buf[off : off+numTools]
	off += numTools
	argHeadOut := buf[off : off+2*maxArgs]
	off += 2 * maxArgs
	argSkipOut := buf[off : off+maxArgs]
	off += maxArgs
	muNormMean := buf[off : off+maxArgs]
	off += maxArgs
	muNormSqMean := buf[off : off+maxArgs]
	off += maxArgs
	aleaNormVar := buf[off : off+maxArgs]

	clear(meanProbs)

	inScale := pp.spec.InputAsinhScale
	for i := 0; i < inDim; i++ {
		var xv float64
		hasVal := false
		if i < stateDim {
			if i < len(state) {
				xv = state[i]
				hasVal = true
			}
		} else {
			gi := i - stateDim
			if gi < len(goal) {
				xv = goal[gi]
				hasVal = true
			}
		}
		if !hasVal || math.IsNaN(xv) || math.IsInf(xv, 0) {
			xv = pp.spec.XMean[i]
		} else if xv > 1e12 {
			xv = 1e12
		} else if xv < -1e12 {
			xv = -1e12
		}
		if len(inScale) == inDim && inScale[i] > 0 {
			xv = aeroAsinhTransform(xv, inScale[i])
		}
		xn := (xv - pp.spec.XMean[i]) * pp.invXStd[i]
		if math.IsNaN(xn) || math.IsInf(xn, 0) {
			xn = 0
		} else if xn > 1e6 {
			xn = 1e6
		} else if xn < -1e6 {
			xn = -1e6
		}
		xNorm[i] = xn
	}

	invTemp := pp.invRouterTemp
	hMemberAvg := 0.0
	for mi := 0; mi < mCount; mi++ {
		mem := &m.members[mi]
		ad := &pp.adapters[mi]

		linearF32WInto(&ad.inputProj, xNorm, h)
		for bi := 0; bi < activeBlocks; bi++ {
			blk := &mem.blocks[bi]
			layerNormFastInto(&ad.fusedLN[bi], h, tmp1, ck.LayerNormEps)
			linearF32WInto(&blk.fc1, tmp1, tmp2)
			applyAeroActInPlace(tmp2, ck.Activation)
			linearF32WAddInto(&blk.fc2, tmp2, h)
			if ad.hasLoRA {
				lb := loraBuf[:ad.loraRank]
				linearF32WInto(&ad.loraDown[bi], tmp1, lb)
				applyAeroActInPlace(lb, ck.Activation)
				linearF32WAddInto(&ad.loraUp[bi], lb, h)
			}
		}
		feat := feats[mi*hDim : (mi+1)*hDim]
		layerNormFastInto(&mem.finalLN, h, feat, ck.LayerNormEps)

		if allowedCount == 1 {
			continue
		}

		linearF32WInto(&ad.routerHead, feat, logits)
		if ad.hasRouterSkip {
			linearF32WInto(&ad.routerSkip, xNorm, routerSkipOut)
			for ti := 0; ti < numTools; ti++ {
				logits[ti] += routerSkipOut[ti]
			}
		}

		maxLogit := math.Inf(-1)
		for ti := 0; ti < numTools; ti++ {
			if useMask && (ti >= len(allowMask) || !allowMask[ti]) {
				continue
			}
			l := logits[ti]
			if math.IsNaN(l) || math.IsInf(l, 0) {
				l = 0
				logits[ti] = 0
			}
			if l > maxLogit {
				maxLogit = l
			}
		}

		sumE := 0.0
		for ti := 0; ti < numTools; ti++ {
			if useMask && (ti >= len(allowMask) || !allowMask[ti]) {
				mp[ti] = 0
				continue
			}
			scaled := (logits[ti] - maxLogit) * invTemp
			if scaled < -60.0 {
				mp[ti] = 0
				continue
			}
			e := math.Exp(scaled)
			mp[ti] = e
			sumE += e
		}
		hm := 0.0
		if sumE <= 0 || math.IsNaN(sumE) || math.IsInf(sumE, 0) {
			u := 1.0 / float64(allowedCount)
			logU := math.Log(u)
			for ti := 0; ti < numTools; ti++ {
				if useMask && (ti >= len(allowMask) || !allowMask[ti]) {
					continue
				}
				meanProbs[ti] += u
				if u > 1e-15 {
					hm -= u * logU
				}
			}
		} else {
			invSum := 1.0 / sumE
			for ti := 0; ti < numTools; ti++ {
				if useMask && (ti >= len(allowMask) || !allowMask[ti]) {
					continue
				}
				p := mp[ti] * invSum
				meanProbs[ti] += p
				if p > 1e-15 {
					hm -= p * math.Log(p)
				}
			}
		}
		hMemberAvg += hm
	}

	invM := 1.0 / float64(mCount)
	bestIdx := firstAllowed
	hMean := 0.0
	if allowedCount == 1 {
		meanProbs[firstAllowed] = 1.0
	} else {
		bestProb := -1.0
		for ti := 0; ti < numTools; ti++ {
			if useMask && (ti >= len(allowMask) || !allowMask[ti]) {
				meanProbs[ti] = 0
				continue
			}
			p := meanProbs[ti] * invM
			if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 {
				p = 0
			}
			meanProbs[ti] = p
			if p > bestProb {
				bestProb = p
				bestIdx = ti
			}
			if p > 1e-15 {
				hMean -= p * math.Log(p)
			}
		}
		hMemberAvg *= invM
	}

	disagreement := hMean - hMemberAvg
	if disagreement < 0 || math.IsNaN(disagreement) || math.IsInf(disagreement, 0) {
		disagreement = 0
	}
	normEntropy := 0.0
	if allowedCount > 1 {
		normEntropy = hMean / math.Log(float64(allowedCount))
		if normEntropy < 0 || math.IsNaN(normEntropy) {
			normEntropy = 0
		} else if normEntropy > 1 {
			normEntropy = 1
		}
	}
	oodRatio := disagreement / pp.idDisagreeRef
	if math.IsNaN(oodRatio) || math.IsInf(oodRatio, 0) || oodRatio < 0 {
		oodRatio = 0
	}

	// Evaluate winning tool's FiLM-ArgHead across ensemble members.
	pt := &pp.tools[bestIdx]
	nArgs := pt.nArgs
	if cap(out.Probs) >= numTools {
		out.Probs = out.Probs[:numTools]
	} else {
		out.Probs = make([]float64, numTools)
	}
	copy(out.Probs, meanProbs)

	if nArgs == 0 {
		out.ArgMean = out.ArgMean[:0]
		out.ArgStd = out.ArgStd[:0]
	} else {
		if cap(out.ArgMean) >= nArgs {
			out.ArgMean = out.ArgMean[:nArgs]
		} else {
			out.ArgMean = make([]float64, nArgs)
		}
		if cap(out.ArgStd) >= nArgs {
			out.ArgStd = out.ArgStd[:nArgs]
		} else {
			out.ArgStd = make([]float64, nArgs)
		}

		clear(muNormMean[:nArgs])
		clear(muNormSqMean[:nArgs])
		clear(aleaNormVar[:nArgs])

		aHeadOut := argHeadOut[:2*nArgs]
		aSkipOut := argSkipOut[:nArgs]

		for mi := 0; mi < mCount; mi++ {
			ah := &pp.adapters[mi].argHeads[bestIdx]
			srcFeat := feats[mi*hDim : (mi+1)*hDim]
			linearF32WInto(&ah.head, srcFeat, aHeadOut)
			if ah.hasSkip {
				linearF32WInto(&ah.skip, xNorm, aSkipOut)
			}
			for d := 0; d < nArgs; d++ {
				mu := aHeadOut[d]
				if ah.hasSkip {
					mu += aSkipOut[d]
				}
				if math.IsNaN(mu) || math.IsInf(mu, 0) {
					mu = 0
				}
				lv := aHeadOut[nArgs+d]
				if math.IsNaN(lv) || math.IsInf(lv, 0) {
					lv = 0
				} else if lv < -10.0 {
					lv = -10.0
				} else if lv > 4.0 {
					lv = 4.0
				}
				muNormMean[d] += mu
				muNormSqMean[d] += mu * mu
				aleaNormVar[d] += math.Exp(lv)
			}
		}

		asinhScale := pt.spec.ArgAsinhScale
		cal := pt.calibScale
		for d := 0; d < nArgs; d++ {
			muEns := muNormMean[d] * invM
			eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
			aVarNorm := aleaNormVar[d] * invM
			totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

			ys := pt.yStdSafe[d]
			uMean := muEns*ys + pt.yMeanSafe[d]
			tU := math.Sqrt(totVarNorm) * ys * cal

			physMean := uMean
			physStd := tU
			if len(asinhScale) == nArgs && asinhScale[d] > 0 {
				var jac float64
				physMean, jac = aeroAsinhInverse(uMean, asinhScale[d])
				physStd = tU * jac
			}
			if math.IsNaN(physMean) || math.IsInf(physMean, 0) {
				physMean = 0
			}
			if math.IsNaN(physStd) || math.IsInf(physStd, 0) || physStd < 0 {
				physStd = 0
			}
			if d < len(pt.spec.ArgMin) && !math.IsNaN(pt.spec.ArgMin[d]) && !math.IsInf(pt.spec.ArgMin[d], 0) && physMean < pt.spec.ArgMin[d] {
				physMean = pt.spec.ArgMin[d]
			}
			if d < len(pt.spec.ArgMax) && !math.IsNaN(pt.spec.ArgMax[d]) && !math.IsInf(pt.spec.ArgMax[d], 0) && physMean > pt.spec.ArgMax[d] {
				physMean = pt.spec.ArgMax[d]
			}
			out.ArgMean[d] = physMean
			out.ArgStd[d] = physStd
		}
	}

	aeroScratchPool.Put(sc)

	out.ToolIndex = bestIdx
	out.ToolName = pt.spec.ToolName
	out.Confidence = meanProbs[bestIdx]
	out.Entropy = normEntropy
	out.Disagreement = disagreement
	out.OODRatio = oodRatio
	out.Abstained = bestIdx == pp.spec.AbstainIndex
	return nil
}

func resetDecision(out *AeroToolDecision) {
	out.ToolIndex = -1
	out.ToolName = ""
	out.Confidence = 0
	out.Entropy = 0
	out.Disagreement = 0
	out.OODRatio = 0
	out.Abstained = false
	out.Probs = out.Probs[:0]
	out.ArgMean = out.ArgMean[:0]
	out.ArgStd = out.ArgStd[:0]
}
