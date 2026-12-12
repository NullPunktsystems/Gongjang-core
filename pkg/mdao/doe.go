package mdao

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
)

// LatinHypercube generates n stratified samples in [0,1]^dim using a seeded
// deterministic PRNG, optionally refined by maximin swap iterations.
func LatinHypercube(n, dim int, seed uint64, maximinIters int) [][]float64 {
	if n <= 0 || dim <= 0 {
		return nil
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	samples := make([][]float64, n)
	for i := range samples {
		samples[i] = make([]float64, dim)
	}
	for d := 0; d < dim; d++ {
		perm := rng.Perm(n)
		for i := 0; i < n; i++ {
			samples[i][d] = (float64(perm[i]) + rng.Float64()) / float64(n)
		}
	}
	if maximinIters <= 0 || n < 3 {
		return samples
	}
	bestMinDist := minPairwiseDistSq(samples)
	for iter := 0; iter < maximinIters; iter++ {
		d := rng.IntN(dim)
		i := rng.IntN(n)
		j := rng.IntN(n - 1)
		if j >= i {
			j++
		}
		samples[i][d], samples[j][d] = samples[j][d], samples[i][d]
		cand := minPairwiseDistSq(samples)
		if cand >= bestMinDist {
			bestMinDist = cand
		} else {
			samples[i][d], samples[j][d] = samples[j][d], samples[i][d]
		}
	}
	return samples
}

func minPairwiseDistSq(pts [][]float64) float64 {
	minD := math.Inf(1)
	for i := 0; i < len(pts); i++ {
		for j := i + 1; j < len(pts); j++ {
			var d float64
			for k := range pts[i] {
				diff := pts[i][k] - pts[j][k]
				d += diff * diff
			}
			if d < minD {
				minD = d
			}
		}
	}
	return minD
}

// SobolSequence generates n quasi-random Sobol' points in [0,1]^dim using
// Gray-code bitwise recursion with Joe & Kuo primitive polynomials (up to 32D).
func SobolSequence(n, dim int) [][]float64 {
	if n <= 0 || dim <= 0 {
		return nil
	}
	const bits = 32
	const invMax = 1.0 / float64(uint64(1)<<bits)

	// Embedded Joe-Kuo (2010) direction parameters (degree s, polynomial a, initial m_i).
	type sobolParam struct {
		s int
		a uint32
		m []uint32
	}
	params := []sobolParam{
		{1, 0, []uint32{1}},
		{2, 1, []uint32{1, 1}},
		{3, 1, []uint32{1, 3, 7}},
		{3, 2, []uint32{1, 1, 5}},
		{4, 1, []uint32{1, 3, 1, 1}},
		{4, 4, []uint32{1, 1, 3, 7}},
		{5, 2, []uint32{1, 3, 3, 9, 9}},
		{5, 4, []uint32{1, 3, 7, 13, 3}},
		{5, 7, []uint32{1, 1, 5, 11, 27}},
		{5, 11, []uint32{1, 3, 5, 1, 15}},
		{5, 13, []uint32{1, 1, 7, 3, 29}},
		{5, 14, []uint32{1, 3, 7, 7, 21}},
		{6, 1, []uint32{1, 1, 1, 9, 23, 37}},
		{6, 13, []uint32{1, 3, 3, 5, 19, 33}},
		{6, 16, []uint32{1, 1, 3, 13, 11, 7}},
		{6, 19, []uint32{1, 1, 7, 13, 25, 5}},
		{6, 22, []uint32{1, 3, 5, 11, 7, 11}},
		{6, 25, []uint32{1, 1, 1, 3, 13, 39}},
		{7, 1, []uint32{1, 3, 1, 15, 17, 63, 13}},
		{7, 4, []uint32{1, 1, 5, 5, 1, 27, 33}},
		{7, 7, []uint32{1, 3, 3, 3, 25, 17, 115}},
		{7, 8, []uint32{1, 1, 3, 15, 29, 15, 41}},
		{7, 14, []uint32{1, 3, 1, 7, 3, 23, 79}},
		{7, 19, []uint32{1, 3, 7, 9, 31, 29, 17}},
		{7, 21, []uint32{1, 1, 5, 13, 11, 3, 29}},
		{7, 28, []uint32{1, 3, 1, 9, 5, 21, 119}},
		{7, 31, []uint32{1, 1, 3, 1, 23, 13, 75}},
		{7, 32, []uint32{1, 3, 3, 11, 27, 31, 73}},
		{7, 37, []uint32{1, 1, 7, 7, 19, 25, 105}},
		{7, 41, []uint32{1, 3, 5, 5, 21, 9, 7}},
		{7, 42, []uint32{1, 1, 1, 15, 5, 49, 59}},
	}

	dir := make([][bits]uint32, dim)
	// Dimension 0: standard Van der Corput base-2.
	for i := 0; i < bits; i++ {
		dir[0][i] = uint32(1) << (bits - 1 - i)
	}
	for d := 1; d < dim; d++ {
		p := params[(d-1)%len(params)]
		for i := 0; i < p.s && i < bits; i++ {
			dir[d][i] = p.m[i] << (bits - 1 - i)
		}
		for i := p.s; i < bits; i++ {
			v := dir[d][i-p.s] ^ (dir[d][i-p.s] >> p.s)
			for k := 1; k < p.s; k++ {
				if ((p.a >> (p.s - 1 - k)) & 1) != 0 {
					v ^= dir[d][i-k]
				}
			}
			dir[d][i] = v
		}
	}

	out := make([][]float64, n)
	state := make([]uint32, dim)
	for i := 0; i < n; i++ {
		// Skip 0 vector by using index i+1; find rightmost zero bit of i.
		c := 0
		val := uint32(i)
		for (val & 1) != 0 {
			val >>= 1
			c++
		}
		pt := make([]float64, dim)
		for d := 0; d < dim; d++ {
			state[d] ^= dir[d][c]
			pt[d] = float64(state[d]) * invMax
		}
		out[i] = pt
	}
	return out
}

// SensitivityEntry holds local and/or global sensitivity metrics for one variable.
type SensitivityEntry struct {
	Variable             string  `json:"variable"`
	Gradient             float64 `json:"gradient,omitempty"`
	NormalizedElasticity float64 `json:"normalized_elasticity,omitempty"`
	SobolS1              float64 `json:"sobol_s1,omitempty"`
	SobolST              float64 `json:"sobol_st,omitempty"`
}

// LocalSensitivity computes central-difference partial derivatives df/dx_i and
// normalized elasticities (x_i / f) * df/dx_i around baseline u0 in [0,1]^D.
func LocalSensitivity(ctx context.Context, p *Problem, u0 []float64, metric string, stepRel float64) ([]SensitivityEntry, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return nil, err
	}
	if stepRel <= 0 {
		stepRel = 1e-3
	}
	baseRes, err := p.Evaluate(ctx, u0)
	if err != nil {
		return nil, err
	}
	f0, ok := baseRes.Metrics[metric]
	if !ok {
		return nil, fmt.Errorf("mdao: metric %q not found in baseline evaluation", metric)
	}
	uBase := baseRes.U
	batch := make([][]float64, 0, 2*dim)
	deltas := make([]float64, dim)
	for d := 0; d < dim; d++ {
		up := append([]float64(nil), uBase...)
		um := append([]float64(nil), uBase...)
		h := stepRel
		up[d] = math.Min(1.0, uBase[d]+h)
		um[d] = math.Max(0.0, uBase[d]-h)
		v := p.Space.Variables[d]
		deltas[d] = (up[d] - um[d]) * (v.Max - v.Min)
		batch = append(batch, up, um)
	}
	res, err := p.EvaluateBatch(ctx, batch)
	if err != nil {
		return nil, err
	}
	entries := make([]SensitivityEntry, dim)
	for d := 0; d < dim; d++ {
		fp := res[2*d].Metrics[metric]
		fm := res[2*d+1].Metrics[metric]
		grad := 0.0
		if math.Abs(deltas[d]) > 0 {
			grad = (fp - fm) / deltas[d]
		}
		elast := 0.0
		if math.Abs(f0) > 1e-12 {
			elast = (baseRes.X[d] / f0) * grad
		}
		entries[d] = SensitivityEntry{
			Variable:             p.Space.Variables[d].Name,
			Gradient:             grad,
			NormalizedElasticity: elast,
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return math.Abs(entries[i].NormalizedElasticity) > math.Abs(entries[j].NormalizedElasticity)
	})
	return entries, nil
}

// SobolSensitivity computes global variance-based first-order (S1) and total-
// effect (ST) Sobol' sensitivity indices using Saltelli's N*(D+2) matrix and
// Jansen's low-variance estimators.
func SobolSensitivity(ctx context.Context, p *Problem, baseN int, metric string) ([]SensitivityEntry, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return nil, err
	}
	if baseN < 8 {
		baseN = 8
	}
	seq := SobolSequence(baseN, 2*dim)
	A := make([][]float64, baseN)
	B := make([][]float64, baseN)
	for i := 0; i < baseN; i++ {
		A[i] = append([]float64(nil), seq[i][:dim]...)
		B[i] = append([]float64(nil), seq[i][dim:]...)
	}

	// Build Saltelli batch: [A (N), B (N), AB_0 (N), ..., AB_{D-1} (N)].
	batch := make([][]float64, 0, baseN*(dim+2))
	batch = append(batch, A...)
	batch = append(batch, B...)
	for d := 0; d < dim; d++ {
		for i := 0; i < baseN; i++ {
			ab := append([]float64(nil), A[i]...)
			ab[d] = B[i][d]
			batch = append(batch, ab)
		}
	}
	results, err := p.EvaluateBatch(ctx, batch)
	if err != nil {
		return nil, err
	}
	yA := make([]float64, baseN)
	yB := make([]float64, baseN)
	mean := 0.0
	for i := 0; i < baseN; i++ {
		yA[i] = results[i].Metrics[metric]
		yB[i] = results[baseN+i].Metrics[metric]
		mean += yA[i] + yB[i]
	}
	mean /= float64(2 * baseN)
	varY := 0.0
	for i := 0; i < baseN; i++ {
		da := yA[i] - mean
		db := yB[i] - mean
		varY += da*da + db*db
	}
	varY /= float64(2*baseN - 1)
	if varY <= 1e-18 {
		varY = 1e-18
	}

	entries := make([]SensitivityEntry, dim)
	for d := 0; d < dim; d++ {
		offset := (2 + d) * baseN
		var sumS1, sumST float64
		for i := 0; i < baseN; i++ {
			yAB := results[offset+i].Metrics[metric]
			diffB := yB[i] - yAB
			diffA := yA[i] - yAB
			sumS1 += diffB * diffB
			sumST += diffA * diffA
		}
		// Jansen estimators:
		// S1 = 1 - (1/(2N)) * sum((yB - yAB)^2) / Var(Y)
		// ST = (1/(2N)) * sum((yA - yAB)^2) / Var(Y)
		s1 := 1.0 - (sumS1/float64(2*baseN))/varY
		st := (sumST / float64(2*baseN)) / varY
		entries[d] = SensitivityEntry{
			Variable: p.Space.Variables[d].Name,
			SobolS1:  s1,
			SobolST:  st,
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].SobolST > entries[j].SobolST
	})
	return entries, nil
}
