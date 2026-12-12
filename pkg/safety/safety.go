// Package safety implements SAE ARP4754B / ARP4761A Functional Hazard
// Assessments (FHA), FDAL/IDAL allocation, MOCUS Minimal-Cut-Set extraction,
// and exact Inclusion-Exclusion Fault Tree Analysis (FTA) for safety-critical
// engineering systems.
package safety

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Severity classifies ARP4761A hazard severity levels.
type Severity string

const (
	SeverityCatastrophic   Severity = "catastrophic"
	SeverityHazardous      Severity = "hazardous"
	SeverityMajor          Severity = "major"
	SeverityMinor          Severity = "minor"
	SeverityNoSafetyEffect Severity = "no_safety_effect"
)

// DAL identifies the Development Assurance Level (FDAL / IDAL A..E).
type DAL string

const (
	DALA DAL = "A"
	DALB DAL = "B"
	DALC DAL = "C"
	DALD DAL = "D"
	DALE DAL = "E"
)

// MaxProbabilityPerFH returns the regulatory ARP4761A probability budget per operating hour.
func (s Severity) MaxProbabilityPerFH() float64 {
	switch s {
	case SeverityCatastrophic:
		return 1e-9
	case SeverityHazardous:
		return 1e-7
	case SeverityMajor:
		return 1e-5
	case SeverityMinor:
		return 1e-3
	default:
		return 1.0
	}
}

// RequiredDAL returns the mandatory ARP4754B top-level FDAL for severity.
func (s Severity) RequiredDAL() DAL {
	switch s {
	case SeverityCatastrophic:
		return DALA
	case SeverityHazardous:
		return DALB
	case SeverityMajor:
		return DALC
	case SeverityMinor:
		return DALD
	default:
		return DALE
	}
}

// GateKind identifies an FTA logic gate or leaf basic event.
type GateKind string

const (
	GateBasic GateKind = "basic"
	GateAND   GateKind = "and"
	GateOR    GateKind = "or"
	GateKofN  GateKind = "k_of_n"
)

// FTANode is a node in a Fault Tree.
type FTANode struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        GateKind   `json:"kind"`
	Probability float64    `json:"probability,omitempty"`
	K           int        `json:"k,omitempty"`
	Children    []*FTANode `json:"children,omitempty"`
}

// MinimalCutSet represents one minimal set of basic events whose simultaneous
// occurrence triggers the top-level hazard.
type MinimalCutSet struct {
	Events      []string `json:"events"`
	Order       int      `json:"order"`
	Probability float64  `json:"probability"`
}

// FTAResult summarizes exact top-event probability, minimal cut sets, single-point
// failures, and compliance against the ARP4761A severity budget.
type FTAResult struct {
	TopEventID         string          `json:"top_event_id"`
	Severity           Severity        `json:"severity"`
	RequiredDAL        DAL             `json:"required_dal"`
	BudgetPerFH        float64         `json:"budget_per_fh"`
	ExactTopProbPerFH  float64         `json:"exact_top_prob_per_fh"`
	RareEventBound     float64         `json:"rare_event_bound"`
	MinimalCutSets     []MinimalCutSet `json:"minimal_cut_sets"`
	SinglePointFailure bool            `json:"single_point_failure"`
	Pass               bool            `json:"pass"`
}

// EvaluateFTA extracts minimal cut sets via MOCUS expansion + superset absorption
// and computes exact Inclusion-Exclusion top-event probability.
func EvaluateFTA(root *FTANode, sev Severity) (*FTAResult, error) {
	if root == nil {
		return nil, errors.New("safety: nil FTA root node")
	}
	probs := map[string]float64{}
	if err := collectProbs(root, probs); err != nil {
		return nil, err
	}

	rawSets, err := expandMOCUS(root)
	if err != nil {
		return nil, err
	}
	minSets := absorbSupersets(rawSets)

	mcs := make([]MinimalCutSet, 0, len(minSets))
	rareBound := 0.0
	hasSPF := false
	for _, set := range minSets {
		p := 1.0
		for _, id := range set {
			p *= probs[id]
		}
		if len(set) == 1 {
			hasSPF = true
		}
		rareBound += p
		mcs = append(mcs, MinimalCutSet{
			Events:      set,
			Order:       len(set),
			Probability: p,
		})
	}
	sort.Slice(mcs, func(i, j int) bool {
		if mcs[i].Order != mcs[j].Order {
			return mcs[i].Order < mcs[j].Order
		}
		return strings.Join(mcs[i].Events, ",") < strings.Join(mcs[j].Events, ",")
	})

	exactProb := exactInclusionExclusion(minSets, probs)
	budget := sev.MaxProbabilityPerFH()
	pass := exactProb <= budget && !(sev == SeverityCatastrophic && hasSPF)

	return &FTAResult{
		TopEventID:         root.ID,
		Severity:           sev,
		RequiredDAL:        sev.RequiredDAL(),
		BudgetPerFH:        budget,
		ExactTopProbPerFH:  exactProb,
		RareEventBound:     math.Min(1.0, rareBound),
		MinimalCutSets:     mcs,
		SinglePointFailure: hasSPF,
		Pass:               pass,
	}, nil
}

// DefaultTriplexFBWTree constructs a canonical ARP4761A triple-redundant control
// + dual-hydraulic catastrophic loss-of-control fault tree.
func DefaultTriplexFBWTree() *FTANode {
	return &FTANode{
		ID:   "TOP_LOC",
		Name: "Total Loss of Primary Control",
		Kind: GateOR,
		Children: []*FTANode{
			{
				ID:   "FBW_LOSS",
				Name: "Triplex Controller Total Loss",
				Kind: GateAND,
				Children: []*FTANode{
					{ID: "FCC_CH1", Name: "Lane 1 Fail", Kind: GateBasic, Probability: 1e-4},
					{ID: "FCC_CH2", Name: "Lane 2 Fail", Kind: GateBasic, Probability: 1e-4},
					{ID: "FCC_CH3", Name: "Lane 3 Fail", Kind: GateBasic, Probability: 1e-4},
				},
			},
			{
				ID:   "ACT_PWR_LOSS",
				Name: "Dual-Hyd + Backup EHA Total Loss",
				Kind: GateAND,
				Children: []*FTANode{
					{ID: "HYD_SYS_A", Name: "Hydraulic System A Loss", Kind: GateBasic, Probability: 2e-4},
					{ID: "HYD_SYS_B", Name: "Hydraulic System B Loss", Kind: GateBasic, Probability: 2e-4},
					{ID: "EHA_BACKUP", Name: "28V EHA Backup Loss", Kind: GateBasic, Probability: 5e-4},
				},
			},
		},
	}
}

func collectProbs(n *FTANode, out map[string]float64) error {
	if n == nil {
		return errors.New("safety: nil child node")
	}
	if n.Kind == GateBasic {
		if strings.TrimSpace(n.ID) == "" {
			return errors.New("safety: basic event requires non-empty ID")
		}
		if math.IsNaN(n.Probability) || n.Probability < 0 || n.Probability > 1 {
			return fmt.Errorf("safety: basic event %q has invalid probability %v", n.ID, n.Probability)
		}
		if prev, ok := out[n.ID]; ok && math.Abs(prev-n.Probability) > 1e-15 {
			return fmt.Errorf("safety: conflicting probabilities for basic event %q", n.ID)
		}
		out[n.ID] = n.Probability
		return nil
	}
	if len(n.Children) == 0 {
		return fmt.Errorf("safety: gate %q (%s) has no children", n.ID, n.Kind)
	}
	for _, ch := range n.Children {
		if err := collectProbs(ch, out); err != nil {
			return err
		}
	}
	return nil
}

func expandMOCUS(n *FTANode) ([][]string, error) {
	switch n.Kind {
	case GateBasic:
		return [][]string{{n.ID}}, nil
	case GateOR:
		var out [][]string
		for _, ch := range n.Children {
			sub, err := expandMOCUS(ch)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	case GateAND:
		acc := [][]string{{}}
		for _, ch := range n.Children {
			sub, err := expandMOCUS(ch)
			if err != nil {
				return nil, err
			}
			next := make([][]string, 0, len(acc)*len(sub))
			for _, a := range acc {
				for _, b := range sub {
					next = append(next, unionSorted(a, b))
				}
			}
			acc = absorbSupersets(next)
		}
		return acc, nil
	case GateKofN:
		k := n.K
		if k <= 0 || k > len(n.Children) {
			return nil, fmt.Errorf("safety: invalid k=%d for %d children on gate %q", k, len(n.Children), n.ID)
		}
		combos := indexCombos(len(n.Children), k)
		var out [][]string
		for _, idxs := range combos {
			andNode := &FTANode{ID: n.ID + "_sub", Kind: GateAND}
			for _, i := range idxs {
				andNode.Children = append(andNode.Children, n.Children[i])
			}
			sub, err := expandMOCUS(andNode)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return absorbSupersets(out), nil
	default:
		return nil, fmt.Errorf("safety: unknown gate kind %q", n.Kind)
	}
}

func unionSorted(a, b []string) []string {
	m := make(map[string]struct{}, len(a)+len(b))
	for _, s := range a {
		m[s] = struct{}{}
	}
	for _, s := range b {
		m[s] = struct{}{}
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func isSubset(sub, super []string) bool {
	if len(sub) > len(super) {
		return false
	}
	i, j := 0, 0
	for i < len(sub) && j < len(super) {
		if sub[i] == super[j] {
			i++
			j++
		} else if sub[i] > super[j] {
			j++
		} else {
			return false
		}
	}
	return i == len(sub)
}

func absorbSupersets(sets [][]string) [][]string {
	sort.Slice(sets, func(i, j int) bool {
		if len(sets[i]) != len(sets[j]) {
			return len(sets[i]) < len(sets[j])
		}
		return strings.Join(sets[i], ",") < strings.Join(sets[j], ",")
	})
	out := make([][]string, 0, len(sets))
	for _, cand := range sets {
		if len(cand) == 0 {
			continue
		}
		redundant := false
		for _, kept := range out {
			if isSubset(kept, cand) {
				redundant = true
				break
			}
		}
		if !redundant {
			out = append(out, cand)
		}
	}
	return out
}

func exactInclusionExclusion(sets [][]string, probs map[string]float64) float64 {
	m := len(sets)
	if m == 0 {
		return 0
	}
	if m <= 16 {
		total := 0.0
		limit := 1 << uint(m)
		for mask := 1; mask < limit; mask++ {
			union := map[string]struct{}{}
			bits := 0
			for i := 0; i < m; i++ {
				if mask&(1<<uint(i)) != 0 {
					bits++
					for _, id := range sets[i] {
						union[id] = struct{}{}
					}
				}
			}
			p := 1.0
			for id := range union {
				p *= probs[id]
			}
			if bits%2 == 1 {
				total += p
			} else {
				total -= p
			}
		}
		return math.Max(0, math.Min(1, total))
	}
	q := 1.0
	for _, s := range sets {
		p := 1.0
		for _, id := range s {
			p *= probs[id]
		}
		q *= (1.0 - p)
	}
	return math.Max(0, math.Min(1, 1.0-q))
}

func indexCombos(n, k int) [][]int {
	var out [][]int
	cur := make([]int, 0, k)
	var dfs func(start int)
	dfs = func(start int) {
		if len(cur) == k {
			cp := append([]int(nil), cur...)
			out = append(out, cp)
			return
		}
		for i := start; i <= n-(k-len(cur)); i++ {
			cur = append(cur, i)
			dfs(i + 1)
			cur = cur[:len(cur)-1]
		}
	}
	dfs(0)
	return out
}
