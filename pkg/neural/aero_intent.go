package neural

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"unicode"
	"unicode/utf8"
)

// ErrAeroUnknownIntent is returned when a requested intent encoder ID is absent.
var ErrAeroUnknownIntent = errors.New("neural: unknown aero intent id")

// AeroIntentUnitBinding maps a parsed physical unit/dimension + optional context keywords
// to a specific GoalNames index on the paired AeroPolicySpec.
type AeroIntentUnitBinding struct {
	GoalIndex       int      `json:"goal_index"`
	GoalName        string   `json:"goal_name"`
	Dimension       string   `json:"dimension"`
	ContextKeywords []string `json:"context_keywords,omitempty"`
	MinVal          float64  `json:"min_val"`
	MaxVal          float64  `json:"max_val"`
	DefaultOp       string   `json:"default_op,omitempty"`
}

// AeroIntentSpec defines a fast pure-Go subword/n-gram text-to-goal encoder (~0.5-1.5 MiB, <100 us).
type AeroIntentSpec struct {
	ID            string                  `json:"id"`
	App           string                  `json:"app,omitempty"`
	PolicyID      string                  `json:"policy_id"`
	GoalNames     []string                `json:"goal_names"`
	GoalDefaults  []float64               `json:"goal_defaults"`
	GoalMin       []float64               `json:"goal_min"`
	GoalMax       []float64               `json:"goal_max"`
	YMean         []float64               `json:"y_mean"`
	YStd          []float64               `json:"y_std"`
	CalibScale    float64                 `json:"calib_scale,omitempty"`
	VocabBuckets  int                     `json:"vocab_buckets"`
	EmbedDim      int                     `json:"embed_dim"`
	HiddenDim     int                     `json:"hidden_dim"`
	MinCharN      int                     `json:"min_char_n"`
	MaxCharN      int                     `json:"max_char_n"`
	MaxWordN      int                     `json:"max_word_n"`
	OODThreshold  float64                 `json:"ood_threshold,omitempty"`
	IDDisagreeRef float64                 `json:"id_disagree_ref,omitempty"`
	UnitBindings  []AeroIntentUnitBinding `json:"unit_bindings,omitempty"`
	NumSamples    int                     `json:"num_samples,omitempty"`
	ValGoalR2     float64                 `json:"val_goal_r2,omitempty"`
	ValActiveF1   float64                 `json:"val_active_f1,omitempty"`
	ValOODF1      float64                 `json:"val_ood_f1,omitempty"`
}

// AeroIntentAdapter holds one ensemble member's compact subword/n-gram embedding table + MLP/ResNet head.
// Embedding weights are stored compactly (quantized int8 + per-bucket/per-dim scale or float64)
// and pre-fused to float32 at load time.
type AeroIntentAdapter struct {
	EmbedScale []float64       `json:"embed_scale,omitempty"`
	EmbedQ8B   []byte          `json:"embed_q8b,omitempty"` // preferred: base64-encoded int8 [VocabBuckets * EmbedDim]
	EmbedQ8    []int8          `json:"embed_q8,omitempty"`  // legacy fallback: JSON int8 array
	EmbedW     []float64       `json:"embed_w,omitempty"`
	EmbedLN    LayerNormParams `json:"embed_ln"`
	FC1        DenseParams     `json:"fc1"`
	BlockLN    LayerNormParams `json:"block_ln"`
	BlockFC1   DenseParams     `json:"block_fc1"`
	BlockFC2   DenseParams     `json:"block_fc2"`
	FinalLN    LayerNormParams `json:"final_ln"`
	GoalHead   DenseParams     `json:"goal_head"`
	MaskHead   DenseParams     `json:"mask_head"`
}

// AeroIntentDecision holds zero-alloc reusable inference output from EncodeIntentInto.
type AeroIntentDecision struct {
	IntentID     string
	PolicyID     string
	Confidence   float64
	Disagreement float64
	OODRatio     float64
	Abstained    bool
	GoalMean     []float64
	GoalStd      []float64
	ActiveProb   []float64
}

type aeroFusedIntentAdapter struct {
	embedW   []float32 // [VocabBuckets * EmbedDim]
	embedLN  LayerNormParams
	fc1      denseF32W
	blockLN  LayerNormParams
	blockFC1 denseF32W
	blockFC2 denseF32W
	finalLN  LayerNormParams
	goalHead denseF32W
	maskHead denseF32W
}

type aeroPreparedIntent struct {
	spec          AeroIntentSpec
	goalDim       int
	vocabBuckets  int
	embedDim      int
	hiddenDim     int
	minCharN      int
	maxCharN      int
	maxWordN      int
	yMeanSafe     []float64
	yStdSafe      []float64
	goalDefaults  []float64
	calibScale    float64
	oodThreshold  float64
	idDisagreeRef float64
	adapters      []aeroFusedIntentAdapter
}

func prepareAeroIntents(ck *AeroCheckpoint) (map[string]*aeroPreparedIntent, []string, error) {
	if len(ck.Intents) == 0 {
		return nil, nil, nil
	}
	intentIDs := make([]string, 0, len(ck.Intents))
	for id := range ck.Intents {
		intentIDs = append(intentIDs, id)
	}
	sort.Strings(intentIDs)

	mCount := len(ck.Members)
	prepared := make(map[string]*aeroPreparedIntent, len(ck.Intents))

	for _, id := range intentIDs {
		spec := ck.Intents[id]
		if spec.ID == "" {
			spec.ID = id
		}
		goalDim := len(spec.GoalNames)
		if goalDim <= 0 || spec.VocabBuckets <= 0 || spec.EmbedDim <= 0 || spec.HiddenDim <= 0 {
			return nil, nil, fmt.Errorf("neural: aero intent %q invalid dimensions", id)
		}
		if len(spec.YMean) != 0 && len(spec.YMean) != goalDim {
			return nil, nil, fmt.Errorf("neural: aero intent %q y_mean length mismatch", id)
		}
		if len(spec.YStd) != 0 && len(spec.YStd) != goalDim {
			return nil, nil, fmt.Errorf("neural: aero intent %q y_std length mismatch", id)
		}
		if len(spec.GoalDefaults) != 0 && len(spec.GoalDefaults) != goalDim {
			return nil, nil, fmt.Errorf("neural: aero intent %q goal_defaults length mismatch", id)
		}

		minCharN := spec.MinCharN
		if minCharN <= 0 {
			minCharN = 3
		}
		maxCharN := spec.MaxCharN
		if maxCharN < minCharN {
			maxCharN = 5
			if maxCharN < minCharN {
				maxCharN = minCharN
			}
		}
		maxWordN := spec.MaxWordN
		if maxWordN <= 0 {
			maxWordN = 2
		}

		yMean := make([]float64, goalDim)
		yStd := make([]float64, goalDim)
		defaults := make([]float64, goalDim)
		for g := 0; g < goalDim; g++ {
			if g < len(spec.YMean) && !math.IsNaN(spec.YMean[g]) && !math.IsInf(spec.YMean[g], 0) {
				yMean[g] = spec.YMean[g]
			}
			s := 1.0
			if g < len(spec.YStd) {
				s = spec.YStd[g]
			}
			if s < 1e-8 || math.IsNaN(s) || math.IsInf(s, 0) {
				s = 1.0
			}
			yStd[g] = s
			if g < len(spec.GoalDefaults) && !math.IsNaN(spec.GoalDefaults[g]) && !math.IsInf(spec.GoalDefaults[g], 0) {
				defaults[g] = spec.GoalDefaults[g]
			} else {
				defaults[g] = yMean[g]
			}
		}

		cal := spec.CalibScale
		if cal <= 0 || math.IsNaN(cal) || math.IsInf(cal, 0) {
			cal = 1.0
		}
		oodThresh := spec.OODThreshold
		if oodThresh <= 0 || math.IsNaN(oodThresh) || math.IsInf(oodThresh, 0) {
			oodThresh = 0.5
		}
		idRef := spec.IDDisagreeRef
		if idRef < 1e-6 || math.IsNaN(idRef) || math.IsInf(idRef, 0) {
			idRef = 1e-6
		}

		eDim := spec.EmbedDim
		hDim := spec.HiddenDim
		buckets := spec.VocabBuckets
		embTotal := buckets * eDim

		adapters := make([]aeroFusedIntentAdapter, mCount)
		for mi := 0; mi < mCount; mi++ {
			mem := &ck.Members[mi]
			ad, ok := mem.Intents[id]
			if !ok {
				return nil, nil, fmt.Errorf("neural: aero member %d missing adapter for intent %q", mi, id)
			}

			embedW := make([]float32, embTotal)
			if len(ad.EmbedQ8B) > 0 {
				if len(ad.EmbedQ8B) != embTotal {
					return nil, nil, fmt.Errorf("neural: aero member %d intent %q embed_q8b length %d != %d", mi, id, len(ad.EmbedQ8B), embTotal)
				}
				if err := dequantEmbedQ8Bytes(ad.EmbedQ8B, ad.EmbedScale, buckets, eDim, embedW); err != nil {
					return nil, nil, fmt.Errorf("neural: aero member %d intent %q: %w", mi, id, err)
				}
			} else if len(ad.EmbedQ8) > 0 {
				if len(ad.EmbedQ8) != embTotal {
					return nil, nil, fmt.Errorf("neural: aero member %d intent %q embed_q8 length %d != %d", mi, id, len(ad.EmbedQ8), embTotal)
				}
				if err := dequantEmbedQ8Int8(ad.EmbedQ8, ad.EmbedScale, buckets, eDim, embedW); err != nil {
					return nil, nil, fmt.Errorf("neural: aero member %d intent %q: %w", mi, id, err)
				}
			} else if len(ad.EmbedW) == embTotal {
				for i, v := range ad.EmbedW {
					embedW[i] = float32(v)
				}
			} else {
				return nil, nil, fmt.Errorf("neural: aero member %d intent %q embedding shape mismatch", mi, id)
			}

			if len(ad.EmbedLN.Gamma) != eDim || len(ad.EmbedLN.Beta) != eDim ||
				ad.FC1.InDim != eDim || ad.FC1.OutDim != hDim ||
				len(ad.FC1.W) != eDim*hDim || len(ad.FC1.B) != hDim ||
				len(ad.BlockLN.Gamma) != hDim || len(ad.BlockLN.Beta) != hDim ||
				ad.BlockFC1.InDim != hDim || ad.BlockFC1.OutDim != hDim ||
				len(ad.BlockFC1.W) != hDim*hDim || len(ad.BlockFC1.B) != hDim ||
				ad.BlockFC2.InDim != hDim || ad.BlockFC2.OutDim != hDim ||
				len(ad.BlockFC2.W) != hDim*hDim || len(ad.BlockFC2.B) != hDim ||
				len(ad.FinalLN.Gamma) != hDim || len(ad.FinalLN.Beta) != hDim ||
				ad.GoalHead.InDim != hDim || ad.GoalHead.OutDim != 2*goalDim ||
				len(ad.GoalHead.W) != hDim*2*goalDim || len(ad.GoalHead.B) != 2*goalDim ||
				ad.MaskHead.InDim != hDim || ad.MaskHead.OutDim != goalDim+1 ||
				len(ad.MaskHead.W) != hDim*(goalDim+1) || len(ad.MaskHead.B) != goalDim+1 {
				return nil, nil, fmt.Errorf("neural: aero member %d intent %q layer shape mismatch", mi, id)
			}

			adapters[mi] = aeroFusedIntentAdapter{
				embedW:   embedW,
				embedLN:  ad.EmbedLN,
				fc1:      makeDenseF32W(&ad.FC1),
				blockLN:  ad.BlockLN,
				blockFC1: makeDenseF32W(&ad.BlockFC1),
				blockFC2: makeDenseF32W(&ad.BlockFC2),
				finalLN:  ad.FinalLN,
				goalHead: makeDenseF32W(&ad.GoalHead),
				maskHead: makeDenseF32W(&ad.MaskHead),
			}
		}

		prepared[id] = &aeroPreparedIntent{
			spec:          spec,
			goalDim:       goalDim,
			vocabBuckets:  buckets,
			embedDim:      eDim,
			hiddenDim:     hDim,
			minCharN:      minCharN,
			maxCharN:      maxCharN,
			maxWordN:      maxWordN,
			yMeanSafe:     yMean,
			yStdSafe:      yStd,
			goalDefaults:  defaults,
			calibScale:    cal,
			oodThreshold:  oodThresh,
			idDisagreeRef: idRef,
			adapters:      adapters,
		}
	}

	return prepared, intentIDs, nil
}

func dequantEmbedQ8Bytes(q8b []byte, scales []float64, buckets, eDim int, out []float32) error {
	switch len(scales) {
	case 0:
		const inv127 = 1.0 / 127.0
		for i, b := range q8b {
			out[i] = float32(float64(int8(b)) * inv127)
		}
	case 1:
		sc := scales[0]
		for i, b := range q8b {
			out[i] = float32(float64(int8(b)) * sc)
		}
	case buckets:
		for bk := 0; bk < buckets; bk++ {
			sc := scales[bk]
			base := bk * eDim
			for j := 0; j < eDim; j++ {
				out[base+j] = float32(float64(int8(q8b[base+j])) * sc)
			}
		}
	case eDim:
		for bk := 0; bk < buckets; bk++ {
			base := bk * eDim
			for j := 0; j < eDim; j++ {
				out[base+j] = float32(float64(int8(q8b[base+j])) * scales[j])
			}
		}
	default:
		return fmt.Errorf("embed_scale length %d invalid", len(scales))
	}
	return nil
}

func dequantEmbedQ8Int8(q8 []int8, scales []float64, buckets, eDim int, out []float32) error {
	switch len(scales) {
	case 0:
		const inv127 = 1.0 / 127.0
		for i, q := range q8 {
			out[i] = float32(float64(q) * inv127)
		}
	case 1:
		sc := scales[0]
		for i, q := range q8 {
			out[i] = float32(float64(q) * sc)
		}
	case buckets:
		for bk := 0; bk < buckets; bk++ {
			sc := scales[bk]
			base := bk * eDim
			for j := 0; j < eDim; j++ {
				out[base+j] = float32(float64(q8[base+j]) * sc)
			}
		}
	case eDim:
		for bk := 0; bk < buckets; bk++ {
			base := bk * eDim
			for j := 0; j < eDim; j++ {
				out[base+j] = float32(float64(q8[base+j]) * scales[j])
			}
		}
	default:
		return fmt.Errorf("embed_scale length %d invalid", len(scales))
	}
	return nil
}

// IntentIDs returns the sorted list of intent encoder IDs supported by this AeroModel.
func (m *AeroModel) IntentIDs() []string {
	if m == nil || len(m.intentIDs) == 0 {
		return nil
	}
	out := make([]string, len(m.intentIDs))
	copy(out, m.intentIDs)
	return out
}

// IntentSpec returns the metadata for one intent encoder ID.
func (m *AeroModel) IntentSpec(intentID string) (AeroIntentSpec, bool) {
	if m == nil {
		return AeroIntentSpec{}, false
	}
	pi, ok := m.intents[intentID]
	if !ok {
		return AeroIntentSpec{}, false
	}
	return pi.spec, true
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func fnvHashBytes(seed uint64, b []byte) uint64 {
	h := seed
	for _, c := range b {
		h ^= uint64(c)
		h *= fnvPrime64
	}
	return h
}

func emitFeatureHash(h uint64, buckets uint64, idxOut []int32, signOut []float32, count int) int {
	idxOut[count] = int32(h % buckets)
	if (h>>63)&1 == 0 {
		signOut[count] = 1.0
	} else {
		signOut[count] = -1.0
	}
	return count + 1
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

// TokenizeSubwordHashInto performs zero-allocation deterministic ASCII/UTF-8 lowercase
// normalization, engineering punctuation handling (e.g., "l/d" -> "l_per_d", preserving
// comparator operators <=, >=, <, >, =), and FNV-1a 64-bit signed feature hashing of word
// unigrams, word bigrams, and boundary-wrapped <word> char n-grams into (bucket, +/-1 sign).
func TokenizeSubwordHashInto(text string, minCharN, maxCharN, maxWordN, buckets int, idxOut []int32, signOut []float32) int {
	maxOut := len(idxOut)
	if len(signOut) < maxOut {
		maxOut = len(signOut)
	}
	if buckets <= 0 || maxOut <= 0 || len(text) == 0 {
		return 0
	}
	if minCharN <= 0 {
		minCharN = 3
	}
	if maxCharN < minCharN {
		maxCharN = 5
		if maxCharN < minCharN {
			maxCharN = minCharN
		}
	}
	if maxWordN <= 0 {
		maxWordN = 2
	}

	// Normalize text into stack buffer (zero heap allocations).
	var normBuf [512]byte
	nLen := 0
	appendByte := func(b byte) {
		if nLen < len(normBuf) {
			normBuf[nLen] = b
			nLen++
		}
	}
	appendBytes := func(s string) {
		for i := 0; i < len(s) && nLen < len(normBuf); i++ {
			normBuf[nLen] = s[i]
			nLen++
		}
	}

	for i := 0; i < len(text) && nLen < len(normBuf)-8; {
		c := text[i]
		if c < utf8.RuneSelf {
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			// Engineering ratio shorthand: single-letter "/" single-letter (e.g. l/d -> l_per_d)
			if c == '/' && nLen > 0 && isASCIIAlpha(normBuf[nLen-1]) &&
				(nLen == 1 || !isWordByte(normBuf[nLen-2])) &&
				i+1 < len(text) && isASCIIAlpha(text[i+1]) &&
				(i+2 >= len(text) || !isASCIIAlpha(text[i+2]) && !isASCIIDigit(text[i+2])) {
				nextC := text[i+1]
				if nextC >= 'A' && nextC <= 'Z' {
					nextC += 'a' - 'A'
				}
				appendBytes("_per_")
				appendByte(nextC)
				i += 2
				continue
			}
			// Preserve comparator operators as space-delimited tokens.
			if (c == '<' || c == '>' || c == '!') && i+1 < len(text) && text[i+1] == '=' {
				appendByte(' ')
				appendByte(c)
				appendByte('=')
				appendByte(' ')
				i += 2
				continue
			}
			if c == '<' || c == '>' || c == '=' || c == '%' {
				appendByte(' ')
				appendByte(c)
				appendByte(' ')
				i++
				continue
			}
			appendByte(c)
			i++
		} else {
			r, sz := utf8.DecodeRuneInString(text[i:])
			i += sz
			if r == '°' {
				appendBytes(" deg ")
				continue
			}
			if r == '≤' {
				appendBytes(" <= ")
				continue
			}
			if r == '≥' {
				appendBytes(" >= ")
				continue
			}
			if r == 'µ' || r == 'μ' {
				appendByte('u')
				continue
			}
			lr := unicode.ToLower(r)
			if lr < utf8.RuneSelf {
				appendByte(byte(lr))
			} else if nLen+utf8.UTFMax <= len(normBuf) {
				nLen += utf8.EncodeRune(normBuf[nLen:], lr)
			}
		}
	}

	// Tokenize normalized buffer into up to 64 spans on stack.
	var tokStart [64]int
	var tokEnd [64]int
	nToks := 0
	for i := 0; i < nLen && nToks < len(tokStart); {
		c := normBuf[i]
		// Operator tokens
		if (c == '<' || c == '>' || c == '!') && i+1 < nLen && normBuf[i+1] == '=' {
			tokStart[nToks] = i
			tokEnd[nToks] = i + 2
			nToks++
			i += 2
			continue
		}
		if c == '<' || c == '>' || c == '=' || c == '%' {
			tokStart[nToks] = i
			tokEnd[nToks] = i + 1
			nToks++
			i++
			continue
		}
		// Signed or unsigned number / alphanumeric word
		if isWordByte(c) || c >= utf8.RuneSelf || (c == '-' && i+1 < nLen && isASCIIDigit(normBuf[i+1])) {
			start := i
			i++
			for i < nLen {
				b := normBuf[i]
				if isWordByte(b) || b >= utf8.RuneSelf {
					i++
					continue
				}
				if b == '.' && i+1 < nLen && isASCIIDigit(normBuf[i+1]) && isASCIIDigit(normBuf[i-1]) {
					i++
					continue
				}
				break
			}
			tokStart[nToks] = start
			tokEnd[nToks] = i
			nToks++
			continue
		}
		i++
	}

	if nToks == 0 {
		return 0
	}

	const (
		w1Prefix = "w1:"
		w2Prefix = "w2:"
		cPrefix  = "c:"
	)
	seedW1 := fnvHashBytes(fnvOffset64, []byte(w1Prefix))
	seedW2 := fnvHashBytes(fnvOffset64, []byte(w2Prefix))
	seedC := fnvHashBytes(fnvOffset64, []byte(cPrefix))
	uBuckets := uint64(buckets)
	count := 0

	// 1. Word unigrams
	for t := 0; t < nToks && count < maxOut; t++ {
		tok := normBuf[tokStart[t]:tokEnd[t]]
		h := fnvHashBytes(seedW1, tok)
		count = emitFeatureHash(h, uBuckets, idxOut, signOut, count)
	}

	// 2. Word bigrams
	if maxWordN >= 2 {
		for t := 0; t+1 < nToks && count < maxOut; t++ {
			tokA := normBuf[tokStart[t]:tokEnd[t]]
			tokB := normBuf[tokStart[t+1]:tokEnd[t+1]]
			h := fnvHashBytes(seedW2, tokA)
			h ^= uint64(' ')
			h *= fnvPrime64
			h = fnvHashBytes(h, tokB)
			count = emitFeatureHash(h, uBuckets, idxOut, signOut, count)
		}
	}

	// 3. Boundary-wrapped <word> char n-grams
	var wrap [68]byte
	for t := 0; t < nToks && count < maxOut; t++ {
		tok := normBuf[tokStart[t]:tokEnd[t]]
		tLen := len(tok)
		if tLen < 2 {
			continue
		}
		if tLen > len(wrap)-2 {
			tLen = len(wrap) - 2
		}
		wrap[0] = '<'
		copy(wrap[1:1+tLen], tok[:tLen])
		wrap[1+tLen] = '>'
		wLen := tLen + 2
		for n := minCharN; n <= maxCharN && count < maxOut; n++ {
			if n > wLen {
				break
			}
			for pos := 0; pos+n <= wLen && count < maxOut; pos++ {
				h := fnvHashBytes(seedC, wrap[pos:pos+n])
				count = emitFeatureHash(h, uBuckets, idxOut, signOut, count)
			}
		}
	}

	return count
}

func sigmoid64(x float64) float64 {
	if x < -40.0 {
		return 0.0
	}
	if x > 40.0 {
		return 1.0
	}
	return 1.0 / (1.0 + math.Exp(-x))
}

func resetIntentDecision(out *AeroIntentDecision) {
	out.IntentID = ""
	out.PolicyID = ""
	out.Confidence = 0
	out.Disagreement = 0
	out.OODRatio = 0
	out.Abstained = false
	out.GoalMean = out.GoalMean[:0]
	out.GoalStd = out.GoalStd[:0]
	out.ActiveProb = out.ActiveProb[:0]
}

// EncodeIntentInto runs zero-allocation pure-Go subword feature hashing and ensemble
// intent encoding for intentID, writing calibrated goal means, +/- 1 sigma std, active
// probabilities, and OOD abstention into out.
func (m *AeroModel) EncodeIntentInto(intentID string, prompt string, out *AeroIntentDecision) error {
	if out == nil {
		return nil
	}
	if m == nil {
		resetIntentDecision(out)
		return ErrAeroUnknownIntent
	}
	pi, ok := m.intents[intentID]
	if !ok {
		resetIntentDecision(out)
		return fmt.Errorf("%w: %s", ErrAeroUnknownIntent, intentID)
	}

	goalDim := pi.goalDim
	if cap(out.GoalMean) >= goalDim {
		out.GoalMean = out.GoalMean[:goalDim]
	} else {
		out.GoalMean = make([]float64, goalDim)
	}
	if cap(out.GoalStd) >= goalDim {
		out.GoalStd = out.GoalStd[:goalDim]
	} else {
		out.GoalStd = make([]float64, goalDim)
	}
	if cap(out.ActiveProb) >= goalDim {
		out.ActiveProb = out.ActiveProb[:goalDim]
	} else {
		out.ActiveProb = make([]float64, goalDim)
	}

	out.IntentID = pi.spec.ID
	out.PolicyID = pi.spec.PolicyID

	var idxBuf [512]int32
	var signBuf [512]float32
	nFeat := TokenizeSubwordHashInto(prompt, pi.minCharN, pi.maxCharN, pi.maxWordN, pi.vocabBuckets, idxBuf[:], signBuf[:])
	if nFeat == 0 {
		copy(out.GoalMean, pi.goalDefaults)
		clear(out.GoalStd)
		clear(out.ActiveProb)
		out.Confidence = 0
		out.Disagreement = 0
		out.OODRatio = 0
		out.Abstained = true
		return nil
	}

	ck := &m.Checkpoint
	eDim := pi.embedDim
	hDim := pi.hiddenDim
	mCount := len(pi.adapters)

	need := 2*eDim + 4*hDim + 7*goalDim + 1
	sc := aeroScratchPool.Get().(*aeroScratch)
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]

	off := 0
	embed := buf[off : off+eDim]
	off += eDim
	embedNorm := buf[off : off+eDim]
	off += eDim
	h := buf[off : off+hDim]
	off += hDim
	tmp1 := buf[off : off+hDim]
	off += hDim
	tmp2 := buf[off : off+hDim]
	off += hDim
	feat := buf[off : off+hDim]
	off += hDim
	goalOut := buf[off : off+2*goalDim]
	off += 2 * goalDim
	maskOut := buf[off : off+goalDim+1]
	off += goalDim + 1
	muNormMean := buf[off : off+goalDim]
	off += goalDim
	muNormSqMean := buf[off : off+goalDim]
	off += goalDim
	aleaNormVar := buf[off : off+goalDim]
	off += goalDim
	activeProbSum := buf[off : off+goalDim]

	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)
	clear(activeProbSum)

	inDomSum := 0.0
	inDomSqSum := 0.0

	for mi := 0; mi < mCount; mi++ {
		ad := &pi.adapters[mi]
		embedBagInto(ad.embedW, idxBuf[:nFeat], signBuf[:nFeat], embed, nFeat, eDim)

		// L2-normalized bag pooling
		sqNorm := 0.0
		for j := 0; j < eDim; j++ {
			sqNorm += embed[j] * embed[j]
		}
		if sqNorm > 1e-16 {
			invNorm := 1.0 / math.Sqrt(sqNorm)
			for j := 0; j < eDim; j++ {
				embed[j] *= invNorm
			}
		}

		layerNormFastInto(&ad.embedLN, embed, embedNorm, ck.LayerNormEps)
		linearF32WInto(&ad.fc1, embedNorm, h)
		applyAeroActInPlace(h, ck.Activation)

		layerNormFastInto(&ad.blockLN, h, tmp1, ck.LayerNormEps)
		linearF32WInto(&ad.blockFC1, tmp1, tmp2)
		applyAeroActInPlace(tmp2, ck.Activation)
		linearF32WAddInto(&ad.blockFC2, tmp2, h)

		layerNormFastInto(&ad.finalLN, h, feat, ck.LayerNormEps)
		linearF32WInto(&ad.goalHead, feat, goalOut)
		linearF32WInto(&ad.maskHead, feat, maskOut)

		for g := 0; g < goalDim; g++ {
			mu := goalOut[g]
			if math.IsNaN(mu) || math.IsInf(mu, 0) {
				mu = 0
			}
			lv := goalOut[goalDim+g]
			if math.IsNaN(lv) || math.IsInf(lv, 0) {
				lv = 0
			} else if lv < -10.0 {
				lv = -10.0
			} else if lv > 4.0 {
				lv = 4.0
			}
			muNormMean[g] += mu
			muNormSqMean[g] += mu * mu
			aleaNormVar[g] += math.Exp(lv)
			activeProbSum[g] += sigmoid64(maskOut[g])
		}

		pIn := sigmoid64(maskOut[goalDim])
		inDomSum += pIn
		inDomSqSum += pIn * pIn
	}

	invM := 1.0 / float64(mCount)
	cal := pi.calibScale
	goalEpiVarSum := 0.0

	for g := 0; g < goalDim; g++ {
		muEns := muNormMean[g] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[g]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[g] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)
		goalEpiVarSum += eVarNorm

		ys := pi.yStdSafe[g]
		physMean := muEns*ys + pi.yMeanSafe[g]
		physStd := math.Sqrt(totVarNorm) * ys * cal

		if math.IsNaN(physMean) || math.IsInf(physMean, 0) {
			physMean = pi.goalDefaults[g]
		}
		if g < len(pi.spec.GoalMin) && !math.IsNaN(pi.spec.GoalMin[g]) && !math.IsInf(pi.spec.GoalMin[g], 0) && physMean < pi.spec.GoalMin[g] {
			physMean = pi.spec.GoalMin[g]
		}
		if g < len(pi.spec.GoalMax) && !math.IsNaN(pi.spec.GoalMax[g]) && !math.IsInf(pi.spec.GoalMax[g], 0) && physMean > pi.spec.GoalMax[g] {
			physMean = pi.spec.GoalMax[g]
		}
		if math.IsNaN(physStd) || math.IsInf(physStd, 0) || physStd < 0 {
			physStd = 0
		}
		ap := activeProbSum[g] * invM
		if math.IsNaN(ap) || math.IsInf(ap, 0) || ap < 0 {
			ap = 0
		} else if ap > 1 {
			ap = 1
		}

		out.GoalMean[g] = physMean
		out.GoalStd[g] = physStd
		out.ActiveProb[g] = ap
	}

	conf := inDomSum * invM
	if math.IsNaN(conf) || math.IsInf(conf, 0) || conf < 0 {
		conf = 0
	} else if conf > 1 {
		conf = 1
	}
	inDomVar := math.Max(0.0, inDomSqSum*invM-conf*conf)
	disagreement := math.Sqrt(inDomVar + goalEpiVarSum/float64(goalDim))
	if math.IsNaN(disagreement) || math.IsInf(disagreement, 0) || disagreement < 0 {
		disagreement = 0
	}
	oodRatio := disagreement / pi.idDisagreeRef
	if math.IsNaN(oodRatio) || math.IsInf(oodRatio, 0) || oodRatio < 0 {
		oodRatio = 0
	}

	abstained := false
	if pi.oodThreshold < 1.0 {
		abstained = conf < pi.oodThreshold
	} else {
		abstained = conf < 0.5 || oodRatio > pi.oodThreshold
	}

	aeroScratchPool.Put(sc)

	out.Confidence = conf
	out.Disagreement = disagreement
	out.OODRatio = oodRatio
	out.Abstained = abstained
	return nil
}
