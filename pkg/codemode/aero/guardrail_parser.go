package aero

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

// ApplyUnitBindings matches parsed physical constraints to spec.UnitBindings,
// clamps to [GoalMin, GoalMax], overrides decision.GoalMean[idx] with exact
// user constraints (GoalStd[idx] = 0, ActiveProb[idx] = 1.0), and returns the
// structured list of bound targets.
func ApplyUnitBindings(
	spec neural.AeroIntentSpec,
	decision *neural.AeroIntentDecision,
	parsed []ParsedConstraint,
) []BoundTarget {
	return ApplyUnitBindingsWithPrompt("", spec, decision, parsed)
}

// ApplyUnitBindingsWithPrompt is identical to ApplyUnitBindings but also uses
// the original prompt text around each constraint's [StartPos, EndPos] span to
// score ContextKeywords proximity when multiple goals share a physical dimension.
func ApplyUnitBindingsWithPrompt(
	prompt string,
	spec neural.AeroIntentSpec,
	decision *neural.AeroIntentDecision,
	parsed []ParsedConstraint,
) []BoundTarget {
	if decision == nil || len(parsed) == 0 || len(spec.UnitBindings) == 0 {
		return nil
	}
	goalDim := len(spec.GoalNames)
	if goalDim == 0 {
		goalDim = len(decision.GoalMean)
	}
	if goalDim == 0 {
		return nil
	}

	if len(decision.GoalMean) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalMean)
		decision.GoalMean = buf
	}
	if len(decision.GoalStd) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalStd)
		decision.GoalStd = buf
	}
	if len(decision.ActiveProb) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.ActiveProb)
		decision.ActiveProb = buf
	}

	promptLow := strings.ToLower(prompt)
	usedGoal := make(map[int]bool, len(parsed))
	bounds := make([]BoundTarget, 0, len(parsed))

	for _, c := range parsed {
		bestIdx := -1
		bestScore := -1.0
		target := c.TargetValue()

		for bi, b := range spec.UnitBindings {
			if b.GoalIndex < 0 || b.GoalIndex >= goalDim {
				continue
			}
			if !strings.EqualFold(b.Dimension, c.Dimension) {
				continue
			}

			score := 10.0
			if !usedGoal[b.GoalIndex] {
				score += 3.0
			}
			if b.MaxVal > b.MinVal && target >= b.MinVal && target <= b.MaxVal {
				score += 5.0
			}
			if len(b.ContextKeywords) > 0 {
				score += scoreContextKeywords(promptLow, c, b.ContextKeywords)
			}
			if score > bestScore {
				bestScore = score
				bestIdx = bi
			}
		}

		if bestIdx < 0 {
			continue
		}
		b := spec.UnitBindings[bestIdx]
		gIdx := b.GoalIndex
		usedGoal[gIdx] = true

		priorityGoal := isPriorityWeightGoal(spec, b, gIdx)
		var clampedVal, clampedMax, clampedTarget float64
		if priorityGoal {
			clampedTarget = clampBindingVal(target, b)
			clampedVal = clampBindingVal(c.Value, b)
			if c.Op == "range" {
				clampedMax = clampBindingVal(c.MaxValue, b)
				if clampedVal > clampedMax {
					clampedVal, clampedMax = clampedMax, clampedVal
				}
				clampedTarget = 0.5 * (clampedVal + clampedMax)
			}
			cur := decision.GoalMean[gIdx]
			if !isFinite(cur) || cur < 0.85 {
				cur = 0.85
			}
			if cur > 1.0 {
				cur = 1.0
			}
			decision.GoalMean[gIdx] = cur
		} else {
			clampedTarget = clampGoalVal(target, spec, b, gIdx)
			clampedVal = clampGoalVal(c.Value, spec, b, gIdx)
			if c.Op == "range" {
				clampedMax = clampGoalVal(c.MaxValue, spec, b, gIdx)
				if clampedVal > clampedMax {
					clampedVal, clampedMax = clampedMax, clampedVal
				}
				clampedTarget = 0.5 * (clampedVal + clampedMax)
			}
			decision.GoalMean[gIdx] = clampedTarget
		}
		decision.GoalStd[gIdx] = 0
		decision.ActiveProb[gIdx] = 1.0

		op := c.Op
		if op == "" || op == "=" {
			if b.DefaultOp != "" {
				op = b.DefaultOp
			} else {
				op = "="
			}
		}
		goalName := b.GoalName
		if goalName == "" && gIdx < len(spec.GoalNames) {
			goalName = spec.GoalNames[gIdx]
		}

		bt := BoundTarget{
			GoalIndex:   gIdx,
			GoalName:    goalName,
			Dimension:   c.Dimension,
			Op:          op,
			TargetValue: clampedVal,
			MaxValue:    clampedMax,
			Unit:        c.Unit,
			RawText:     c.RawText,
		}
		if c.Op != "range" {
			bt.TargetValue = clampedTarget
		}
		bounds = append(bounds, bt)
	}
	return bounds
}

func scoreContextKeywords(promptLow string, c ParsedConstraint, keywords []string) float64 {
	const window = 48
	var snippet string
	var anchor int
	if len(promptLow) > 0 && c.StartPos >= 0 && c.EndPos <= len(promptLow) {
		lo := max(0, c.StartPos-window)
		hi := min(len(promptLow), c.EndPos+window)
		snippet = promptLow[lo:hi]
		anchor = c.StartPos - lo
	} else {
		snippet = strings.ToLower(c.RawText)
		anchor = 0
	}
	if snippet == "" {
		return 0
	}

	best := 0.0
	for _, kw := range keywords {
		kwLow := strings.ToLower(strings.TrimSpace(kw))
		if kwLow == "" {
			continue
		}
		pos := strings.Index(snippet, kwLow)
		if pos < 0 {
			continue
		}
		dist := pos - anchor
		if dist < 0 {
			dist = -dist
		}
		s := 20.0 + 10.0/(1.0+float64(dist)/8.0)
		if s > best {
			best = s
		}
	}
	return best
}

func isPriorityWeightGoal(spec neural.AeroIntentSpec, b neural.AeroIntentUnitBinding, idx int) bool {
	if idx < 0 || idx >= len(spec.GoalMin) || idx >= len(spec.GoalMax) {
		return false
	}
	return spec.GoalMin[idx] == 0 && spec.GoalMax[idx] == 1 && (b.MinVal < 0 || b.MaxVal > 1)
}

func clampBindingVal(v float64, b neural.AeroIntentUnitBinding) float64 {
	if b.MaxVal > b.MinVal {
		if v < b.MinVal {
			return b.MinVal
		}
		if v > b.MaxVal {
			return b.MaxVal
		}
	}
	return v
}

func clampGoalVal(v float64, spec neural.AeroIntentSpec, b neural.AeroIntentUnitBinding, idx int) float64 {
	lo := math.Inf(-1)
	hi := math.Inf(1)
	if idx < len(spec.GoalMin) && isFinite(spec.GoalMin[idx]) {
		lo = spec.GoalMin[idx]
	}
	if idx < len(spec.GoalMax) && isFinite(spec.GoalMax[idx]) {
		hi = spec.GoalMax[idx]
	}
	if b.MaxVal > b.MinVal {
		if b.MinVal > lo {
			lo = b.MinVal
		}
		if b.MaxVal < hi {
			hi = b.MaxVal
		}
	}
	if lo <= hi {
		if v < lo {
			v = lo
		}
		if v > hi {
			v = hi
		}
	}
	return v
}

// GuardrailClause represents a natural-language preservation or safety clause
// extracted from a compound engineering prompt (e.g. "without breaking spar margin",
// "maintain clearance", "do not exceed peak temp").
type GuardrailClause struct {
	Phrase   string `json:"phrase"`
	Target   string `json:"target"`
	Mode     string `json:"mode"` // "preserve", "floor", "ceiling"
	StartPos int    `json:"start_pos"`
	EndPos   int    `json:"end_pos"`
}

type guardrailTrigger struct {
	phrase string
	mode   string
}

var guardrailTriggers = []guardrailTrigger{
	{"without breaking", "preserve"},
	{"without violating", "preserve"},
	{"without exceeding", "ceiling"},
	{"without degrading", "preserve"},
	{"without losing", "floor"},
	{"do not exceed", "ceiling"},
	{"don't exceed", "ceiling"},
	{"do not break", "preserve"},
	{"don't break", "preserve"},
	{"do not violate", "preserve"},
	{"don't violate", "preserve"},
	{"maintain", "preserve"},
	{"preserve", "preserve"},
	{"keep", "preserve"},
}

// ParseGuardrailClauses extracts preservation/safety guardrail clauses from
// compound engineering prompts in linear time without domain-specific words.
func ParseGuardrailClauses(prompt string) []GuardrailClause {
	n := len(prompt)
	if n == 0 {
		return nil
	}

	var out []GuardrailClause
	i := 0
	for i < n {
		if !isWordBoundary(prompt, i) {
			i++
			continue
		}
		matched := false
		for _, trig := range guardrailTriggers {
			end, ok := matchPhraseCI(prompt, i, trig.phrase)
			if !ok {
				continue
			}
			tStart := skipSpaces(prompt, end)
			if tStart >= n {
				i = end
				matched = true
				break
			}
			tEnd, mode := scanGuardrailTarget(prompt, tStart, trig.mode)
			target := strings.TrimSpace(prompt[tStart:tEnd])
			if target != "" {
				out = append(out, GuardrailClause{
					Phrase:   trig.phrase,
					Target:   target,
					Mode:     mode,
					StartPos: i,
					EndPos:   tEnd,
				})
			}
			i = tEnd
			matched = true
			break
		}
		if !matched {
			i = advanceToken(prompt, i)
		}
	}
	return out
}

func scanGuardrailTarget(s string, start int, defaultMode string) (int, string) {
	n := len(s)
	mode := defaultMode
	j := start
	words := 0
	const maxTargetWords = 5

	for j < n && words < maxTargetWords {
		if s[j] == ',' || s[j] == ';' || s[j] == '.' || s[j] == '\n' || s[j] == '\r' || s[j] == '(' || s[j] == ')' {
			break
		}
		if s[j] == '<' || s[j] == '>' || s[j] == '=' {
			if s[j] == '<' {
				mode = "ceiling"
			} else if s[j] == '>' {
				mode = "floor"
			}
			break
		}
		if strings.HasPrefix(s[j:], "≤") {
			mode = "ceiling"
			break
		}
		if strings.HasPrefix(s[j:], "≥") {
			mode = "floor"
			break
		}

		if words > 0 && isWordBoundary(s, j) {
			if _, ok := matchPhraseCI(s, j, "above"); ok {
				mode = "floor"
				break
			}
			if _, ok := matchPhraseCI(s, j, "over"); ok {
				mode = "floor"
				break
			}
			if _, ok := matchPhraseCI(s, j, "at least"); ok {
				mode = "floor"
				break
			}
			if _, ok := matchPhraseCI(s, j, "below"); ok {
				mode = "ceiling"
				break
			}
			if _, ok := matchPhraseCI(s, j, "under"); ok {
				mode = "ceiling"
				break
			}
			if _, ok := matchPhraseCI(s, j, "at most"); ok {
				mode = "ceiling"
				break
			}
			if _, ok := matchPhraseCI(s, j, "within"); ok {
				mode = "ceiling"
				break
			}
			if _, ok := matchPhraseCI(s, j, "without"); ok {
				break
			}
			if _, ok := matchPhraseCI(s, j, "and"); ok {
				break
			}
			if _, ok := matchPhraseCI(s, j, "while"); ok {
				break
			}
			if _, ok := matchPhraseCI(s, j, "at"); ok {
				break
			}
		}

		if isNumStart(s, j) {
			break
		}

		nxt := advanceToken(s, j)
		if nxt == j {
			j++
			continue
		}
		words++
		j = skipSpaces(s, nxt)
	}

	for j > start && (s[j-1] == ' ' || s[j-1] == '\t') {
		j--
	}
	return j, mode
}

// ApplyGuardrails matches parsed guardrail clauses against spec.UnitBindings
// (via ContextKeywords and GoalName), locks the guarded goal dimension to its
// safe baseline/bound (ActiveProb=1, GoalStd=0), and appends or tags BoundTargets
// with Guardrail=true.
func ApplyGuardrails(
	spec neural.AeroIntentSpec,
	decision *neural.AeroIntentDecision,
	clauses []GuardrailClause,
	existingBounds []BoundTarget,
	baselineFn func(goalIndex int) (float64, bool),
) []BoundTarget {
	if decision == nil || len(clauses) == 0 || len(spec.UnitBindings) == 0 {
		return existingBounds
	}
	goalDim := len(spec.GoalNames)
	if goalDim == 0 {
		goalDim = len(decision.GoalMean)
	}
	if goalDim == 0 {
		return existingBounds
	}

	if len(decision.GoalMean) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalMean)
		decision.GoalMean = buf
	}
	if len(decision.GoalStd) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalStd)
		decision.GoalStd = buf
	}
	if len(decision.ActiveProb) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.ActiveProb)
		decision.ActiveProb = buf
	}

	out := existingBounds
	boundIdxByGoal := make(map[int]int, len(out))
	for i, bt := range out {
		boundIdxByGoal[bt.GoalIndex] = i
	}

	for _, cl := range clauses {
		targetLow := strings.ToLower(cl.Target)
		bestBI := -1
		bestScore := 0.0

		for bi, b := range spec.UnitBindings {
			if b.GoalIndex < 0 || b.GoalIndex >= goalDim {
				continue
			}
			score := matchGuardrailBinding(targetLow, b, spec.GoalNames)
			if score > bestScore {
				bestScore = score
				bestBI = bi
			}
		}
		if bestBI < 0 {
			continue
		}

		b := spec.UnitBindings[bestBI]
		gIdx := b.GoalIndex

		if idx, exists := boundIdxByGoal[gIdx]; exists {
			out[idx].Guardrail = true
			continue
		}

		op := b.DefaultOp
		if op == "" || op == "=" {
			switch cl.Mode {
			case "ceiling":
				op = "<="
			default:
				op = ">="
			}
		}

		val := 0.0
		hasVal := false
		if baselineFn != nil {
			if bv, ok := baselineFn(gIdx); ok && isFinite(bv) {
				val = bv
				hasVal = true
			}
		}
		if !hasVal && gIdx < len(spec.GoalDefaults) && isFinite(spec.GoalDefaults[gIdx]) {
			val = spec.GoalDefaults[gIdx]
			hasVal = true
		}
		if !hasVal && gIdx < len(decision.GoalMean) && isFinite(decision.GoalMean[gIdx]) {
			val = decision.GoalMean[gIdx]
		}
		priorityGoal := isPriorityWeightGoal(spec, b, gIdx)
		if priorityGoal {
			val = clampBindingVal(val, b)
			cur := decision.GoalMean[gIdx]
			if !isFinite(cur) || cur < 0.85 {
				cur = 0.85
			}
			if cur > 1.0 {
				cur = 1.0
			}
			decision.GoalMean[gIdx] = cur
		} else {
			val = clampGoalVal(val, spec, b, gIdx)
			decision.GoalMean[gIdx] = val
		}
		decision.GoalStd[gIdx] = 0
		decision.ActiveProb[gIdx] = 1.0

		goalName := b.GoalName
		if goalName == "" && gIdx < len(spec.GoalNames) {
			goalName = spec.GoalNames[gIdx]
		}

		boundIdxByGoal[gIdx] = len(out)
		out = append(out, BoundTarget{
			GoalIndex:   gIdx,
			GoalName:    goalName,
			Dimension:   b.Dimension,
			Op:          op,
			TargetValue: val,
			Unit:        canonicalUnitForDimension(b.Dimension),
			RawText:     cl.Phrase + " " + cl.Target,
			Guardrail:   true,
		})
	}
	return out
}

func matchGuardrailBinding(targetLow string, b neural.AeroIntentUnitBinding, goalNames []string) float64 {
	score := 0.0
	for _, kw := range b.ContextKeywords {
		kwLow := strings.ToLower(strings.TrimSpace(kw))
		if kwLow != "" && strings.Contains(targetLow, kwLow) {
			score += 20.0 + float64(len(kwLow))
		}
	}
	gName := b.GoalName
	if gName == "" && b.GoalIndex >= 0 && b.GoalIndex < len(goalNames) {
		gName = goalNames[b.GoalIndex]
	}
	if gName != "" {
		normName := strings.ReplaceAll(strings.ToLower(gName), "_", " ")
		if strings.Contains(targetLow, normName) {
			score += 30.0
		} else {
			for _, tok := range strings.Fields(normName) {
				if len(tok) >= 3 && strings.Contains(targetLow, tok) {
					score += 10.0
				}
			}
		}
	}
	return score
}

func canonicalUnitForDimension(dim string) string {
	switch strings.ToLower(dim) {
	case "mach":
		return "Mach"
	case "temperature_c":
		return "C"
	case "length_mm":
		return "mm"
	case "copper_oz":
		return "oz"
	case "rcs_dbsm":
		return "dBsm"
	case "angle_deg":
		return "deg"
	case "voltage_v":
		return "V"
	case "current_a":
		return "A"
	case "frequency_hz":
		return "Hz"
	case "percent":
		return "%"
	case "ratio":
		return "x"
	case "power_w":
		return "W"
	case "resistance_ohm":
		return "ohm"
	case "force_n":
		return "N"
	case "mass_kg":
		return "kg"
	case "pressure_pa":
		return "Pa"
	case "time_s":
		return "s"
	default:
		return ""
	}
}
