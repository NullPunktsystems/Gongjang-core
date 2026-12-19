// Package optim implements domain-agnostic multi-objective evolutionary
// algorithms (NSGA-II Pareto sorting, crowding distance, SBX crossover,
// polynomial mutation) and Quality-Diversity MAP-Elites archives over
// generic Candidate[T] designs.
package optim

import (
	"math"
	"math/rand/v2"
	"sort"
)

// Candidate represents one evaluated design in a multi-objective or
// quality-diversity optimization run.
type Candidate[T any] struct {
	ID             string             `json:"id"`
	Generation     int                `json:"generation"`
	Genome         []float64          `json:"genome"`
	Objectives     []float64          `json:"objectives"`      // Minimization sense
	ScalarScore    float64            `json:"scalar_score"`    // Higher is better
	ConstraintViol float64            `json:"constraint_viol"` // 0 means feasible
	Metrics        map[string]float64 `json:"metrics,omitempty"`
	Payload        T                  `json:"payload,omitempty"`
	Rank           int                `json:"rank"`
	CrowdingDist   float64            `json:"crowding_dist"`
}

// Feasible reports whether the candidate satisfies all hard constraints.
func (c Candidate[T]) Feasible() bool {
	return c.ConstraintViol <= 1e-12
}

// Dominates returns true if a constrained-Pareto-dominates b (Deb's rules).
func Dominates[T any](a, b Candidate[T]) bool {
	aFeas := a.Feasible()
	bFeas := b.Feasible()
	if aFeas && !bFeas {
		return true
	}
	if !aFeas && bFeas {
		return false
	}
	if !aFeas && !bFeas {
		return a.ConstraintViol < b.ConstraintViol
	}
	if len(a.Objectives) == 0 || len(a.Objectives) != len(b.Objectives) {
		return a.ScalarScore > b.ScalarScore
	}
	strictlyBetter := false
	for i := range a.Objectives {
		if a.Objectives[i] > b.Objectives[i] {
			return false
		}
		if a.Objectives[i] < b.Objectives[i] {
			strictlyBetter = true
		}
	}
	return strictlyBetter
}

// FastNonDominatedSort partitions pop indices into Pareto fronts (front 0 is non-dominated).
func FastNonDominatedSort[T any](pop []Candidate[T]) [][]int {
	n := len(pop)
	if n == 0 {
		return nil
	}
	domSet := make([][]int, n)
	domCount := make([]int, n)
	var f0 []int

	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i == j {
				continue
			}
			if Dominates(pop[i], pop[j]) {
				domSet[i] = append(domSet[i], j)
			} else if Dominates(pop[j], pop[i]) {
				domCount[i]++
			}
		}
		if domCount[i] == 0 {
			f0 = append(f0, i)
		}
	}
	if len(f0) == 0 {
		f0 = append(f0, 0)
	}
	fronts := [][]int{f0}
	for fi := 0; fi < len(fronts); fi++ {
		var next []int
		for _, pIdx := range fronts[fi] {
			for _, qIdx := range domSet[pIdx] {
				domCount[qIdx]--
				if domCount[qIdx] == 0 {
					next = append(next, qIdx)
				}
			}
		}
		if len(next) > 0 {
			fronts = append(fronts, next)
		}
	}
	return fronts
}

// CrowdingDistance computes NSGA-II crowding distance for indices in a single front.
func CrowdingDistance[T any](pop []Candidate[T], front []int) map[int]float64 {
	dist := make(map[int]float64, len(front))
	if len(front) <= 2 {
		for _, idx := range front {
			dist[idx] = math.Inf(1)
		}
		return dist
	}
	m := len(pop[front[0]].Objectives)
	if m == 0 {
		for _, idx := range front {
			dist[idx] = math.Inf(1)
		}
		return dist
	}
	order := append([]int(nil), front...)
	for obj := 0; obj < m; obj++ {
		sort.Slice(order, func(i, j int) bool {
			return pop[order[i]].Objectives[obj] < pop[order[j]].Objectives[obj]
		})
		dist[order[0]] = math.Inf(1)
		dist[order[len(order)-1]] = math.Inf(1)
		span := pop[order[len(order)-1]].Objectives[obj] - pop[order[0]].Objectives[obj]
		if span < 1e-12 {
			continue
		}
		for i := 1; i < len(order)-1; i++ {
			if !math.IsInf(dist[order[i]], 1) {
				dist[order[i]] += (pop[order[i+1]].Objectives[obj] - pop[order[i-1]].Objectives[obj]) / span
			}
		}
	}
	return dist
}

// AssignNSGA2Ranks populates Rank and CrowdingDist on every candidate in pop.
func AssignNSGA2Ranks[T any](pop []Candidate[T]) {
	fronts := FastNonDominatedSort(pop)
	for r, f := range fronts {
		cd := CrowdingDistance(pop, f)
		for _, idx := range f {
			pop[idx].Rank = r
			pop[idx].CrowdingDist = cd[idx]
		}
	}
}

// ParetoFront returns the Rank-0 non-dominated candidates from pop.
func ParetoFront[T any](pop []Candidate[T]) []Candidate[T] {
	fronts := FastNonDominatedSort(pop)
	if len(fronts) == 0 {
		return nil
	}
	out := make([]Candidate[T], 0, len(fronts[0]))
	for _, idx := range fronts[0] {
		out = append(out, pop[idx])
	}
	return out
}

// EnvironmentalSelect selects target survivors using NSGA-II rank + crowding distance.
func EnvironmentalSelect[T any](combined []Candidate[T], target int) []Candidate[T] {
	if target <= 0 || len(combined) == 0 {
		return nil
	}
	fronts := FastNonDominatedSort(combined)
	next := make([]Candidate[T], 0, target)
	for r, f := range fronts {
		cd := CrowdingDistance(combined, f)
		if len(next)+len(f) <= target {
			for _, idx := range f {
				c := combined[idx]
				c.Rank = r
				c.CrowdingDist = cd[idx]
				next = append(next, c)
			}
		} else {
			order := append([]int(nil), f...)
			sort.Slice(order, func(i, j int) bool {
				return cd[order[i]] > cd[order[j]]
			})
			for i := 0; len(next) < target && i < len(order); i++ {
				c := combined[order[i]]
				c.Rank = r
				c.CrowdingDist = cd[order[i]]
				next = append(next, c)
			}
			break
		}
	}
	return next
}

// TournamentSelect picks an index from pop using binary NSGA-II tournament selection.
func TournamentSelect[T any](rng *rand.Rand, pop []Candidate[T]) int {
	n := len(pop)
	if n <= 0 {
		return -1
	}
	if n == 1 {
		return 0
	}
	a, b := rng.IntN(n), rng.IntN(n)
	if pop[a].Rank < pop[b].Rank {
		return a
	}
	if pop[b].Rank < pop[a].Rank {
		return b
	}
	if pop[a].CrowdingDist >= pop[b].CrowdingDist {
		return a
	}
	return b
}

// BestCandidate returns the feasibility-first candidate with highest ScalarScore.
func BestCandidate[T any](pop []Candidate[T]) Candidate[T] {
	if len(pop) == 0 {
		var zero Candidate[T]
		return zero
	}
	best := pop[0]
	for _, c := range pop[1:] {
		if c.Feasible() && !best.Feasible() {
			best = c
			continue
		}
		if !c.Feasible() && best.Feasible() {
			continue
		}
		if !c.Feasible() && !best.Feasible() {
			if c.ConstraintViol < best.ConstraintViol {
				best = c
			}
			continue
		}
		if c.ScalarScore > best.ScalarScore {
			best = c
		}
	}
	return best
}

// SBXCrossover performs Simulated Binary Crossover bounded to [lo, hi].
func SBXCrossover(rng *rand.Rand, p1, p2, lo, hi []float64, prob, eta float64) ([]float64, []float64) {
	dim := len(p1)
	c1 := append([]float64(nil), p1...)
	c2 := append([]float64(nil), p2...)
	if rng.Float64() > prob {
		return c1, c2
	}
	for d := 0; d < dim; d++ {
		if rng.Float64() > 0.5 || math.Abs(p1[d]-p2[d]) < 1e-12 {
			continue
		}
		u := rng.Float64()
		var beta float64
		if u <= 0.5 {
			beta = math.Pow(2.0*u, 1.0/(eta+1.0))
		} else {
			beta = math.Pow(1.0/(2.0*(1.0-u)), 1.0/(eta+1.0))
		}
		c1[d] = clampRange(0.5*((1+beta)*p1[d]+(1-beta)*p2[d]), lo[d], hi[d])
		c2[d] = clampRange(0.5*((1-beta)*p1[d]+(1+beta)*p2[d]), lo[d], hi[d])
	}
	return c1, c2
}

// PolyMutate applies bounded polynomial mutation scaled by sigma in (0, 1].
func PolyMutate(rng *rand.Rand, genome, lo, hi []float64, prob, eta, sigma float64) {
	if sigma <= 0 {
		sigma = 1.0
	}
	for d := range genome {
		if rng.Float64() > prob {
			continue
		}
		span := hi[d] - lo[d]
		if span <= 1e-12 {
			continue
		}
		r := rng.Float64()
		var delta float64
		if r < 0.5 {
			delta = math.Pow(2.0*r, 1.0/(eta+1.0)) - 1.0
		} else {
			delta = 1.0 - math.Pow(2.0*(1.0-r), 1.0/(eta+1.0))
		}
		genome[d] = clampRange(genome[d]+delta*span*sigma, lo[d], hi[d])
	}
}

// LatinHypercube generates n stratified samples inside [lo, hi].
func LatinHypercube(n int, lo, hi []float64, rng *rand.Rand) [][]float64 {
	if n <= 0 || len(lo) == 0 {
		return nil
	}
	d := len(lo)
	out := make([][]float64, n)
	for i := range out {
		out[i] = make([]float64, d)
	}
	for dim := 0; dim < d; dim++ {
		perm := rng.Perm(n)
		span := hi[dim] - lo[dim]
		for i := 0; i < n; i++ {
			u := (float64(perm[i]) + rng.Float64()) / float64(n)
			out[i][dim] = lo[dim] + u*span
		}
	}
	return out
}

//syubil:no_nan
func clampRange(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
