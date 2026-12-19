package optim

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
)

// MAPElitesConfig configures a generic 2D Quality-Diversity MAP-Elites search.
type MAPElitesConfig struct {
	GridRows       int                                `json:"grid_rows"`
	GridCols       int                                `json:"grid_cols"`
	AxisXLabel     string                             `json:"axis_x_label,omitempty"`
	AxisYLabel     string                             `json:"axis_y_label,omitempty"`
	AxisXMin       float64                            `json:"axis_x_min"`
	AxisXMax       float64                            `json:"axis_x_max"`
	AxisYMin       float64                            `json:"axis_y_min"`
	AxisYMax       float64                            `json:"axis_y_max"`
	AutoBounds     bool                               `json:"auto_bounds"`
	InitialSamples int                                `json:"initial_samples"`
	Iterations     int                                `json:"iterations"`
	BatchSize      int                                `json:"batch_size"`
	CrossoverProb  float64                            `json:"crossover_prob"`
	EtaC           float64                            `json:"eta_c"`
	EtaM           float64                            `json:"eta_m"`
	MutationSigma  float64                            `json:"mutation_sigma"`
	Seed           uint64                               `json:"seed"`
	Workers        int                                  `json:"workers,omitempty"` // 0 = auto (all cores), 1 = serial, >1 = bounded parallel workers
	ClassifyNiche  func(row, col, rows, cols int) string `json:"-"`
}

// Normalized fills zero fields with clean deterministic defaults.
func (c MAPElitesConfig) Normalized() MAPElitesConfig {
	if c.GridRows < 2 {
		c.GridRows = 6
	} else if c.GridRows > 32 {
		c.GridRows = 32
	}
	if c.GridCols < 2 {
		c.GridCols = 6
	} else if c.GridCols > 32 {
		c.GridCols = 32
	}
	if c.InitialSamples < 4 {
		c.InitialSamples = 16
	}
	if c.Iterations < 1 {
		c.Iterations = 10
	}
	if c.BatchSize < 2 {
		c.BatchSize = 8
	}
	if c.CrossoverProb <= 0 {
		c.CrossoverProb = 0.9
	}
	if c.EtaC <= 0 {
		c.EtaC = 15.0
	}
	if c.EtaM <= 0 {
		c.EtaM = 20.0
	}
	if c.MutationSigma <= 0 || c.MutationSigma > 1.0 {
		c.MutationSigma = 0.25
	}
	if c.AxisXLabel == "" {
		c.AxisXLabel = "Behavior X"
	}
	if c.AxisYLabel == "" {
		c.AxisYLabel = "Behavior Y"
	}
	if c.AxisXMax <= c.AxisXMin && !c.AutoBounds {
		c.AxisXMin, c.AxisXMax = 0, 1
	}
	if c.AxisYMax <= c.AxisYMin && !c.AutoBounds {
		c.AxisYMin, c.AxisYMax = 0, 1
	}
	return c
}

// Cell represents one occupied niche in a 2D MAP-Elites behavioral archive.
type Cell[T any] struct {
	Row              int          `json:"row"`
	Col              int          `json:"col"`
	BehaviorX        float64      `json:"behavior_x"`
	BehaviorY        float64      `json:"behavior_y"`
	NormX            float64      `json:"norm_x"`
	NormY            float64      `json:"norm_y"`
	Archetype        string       `json:"archetype,omitempty"`
	Candidate        Candidate[T] `json:"candidate"`
	UncertaintySigma float64      `json:"uncertainty_sigma,omitempty"`
	VerifiedExact    bool         `json:"verified_exact"`
	GradRefined      bool         `json:"grad_refined,omitempty"`
}

// Archive holds a 2D quality-diversity grid and optional named niche champions.
type Archive[T any] struct {
	Rows               int                     `json:"rows"`
	Cols               int                     `json:"cols"`
	AxisXLabel         string                  `json:"axis_x_label"`
	AxisYLabel         string                  `json:"axis_y_label"`
	AxisXMin           float64                 `json:"axis_x_min"`
	AxisXMax           float64                 `json:"axis_x_max"`
	AxisYMin           float64                 `json:"axis_y_min"`
	AxisYMax           float64                 `json:"axis_y_max"`
	Cells              []Cell[T]               `json:"cells"`
	ArchetypeChampions map[string]Candidate[T] `json:"archetype_champions,omitempty"`
	CoveragePct        float64                 `json:"coverage_pct"`
	QDScore            float64                 `json:"qd_score"`
	ExactEvals         int                     `json:"exact_evals"`

	classify func(row, col, rows, cols int) string
	grid     [][]*Cell[T]
}

// NewArchive allocates an empty 2D MAP-Elites behavioral archive.
func NewArchive[T any](cfg MAPElitesConfig) *Archive[T] {
	cfg = cfg.Normalized()
	grid := make([][]*Cell[T], cfg.GridRows)
	for r := range grid {
		grid[r] = make([]*Cell[T], cfg.GridCols)
	}
	return &Archive[T]{
		Rows:       cfg.GridRows,
		Cols:       cfg.GridCols,
		AxisXLabel: cfg.AxisXLabel,
		AxisYLabel: cfg.AxisYLabel,
		AxisXMin:   cfg.AxisXMin,
		AxisXMax:   cfg.AxisXMax,
		AxisYMin:   cfg.AxisYMin,
		AxisYMax:   cfg.AxisYMax,
		classify:   cfg.ClassifyNiche,
		grid:       grid,
	}
}

// Insert places candidate c into its behavioral cell if empty or strictly higher-scoring.
// Returns true if the archive was updated.
func (a *Archive[T]) Insert(c Candidate[T], bx, by, sigma float64, gradRefined bool) bool {
	if a == nil || a.Rows <= 0 || a.Cols <= 0 || len(a.grid) < a.Rows {
		return false
	}
	if math.IsNaN(c.ConstraintViol) || c.ConstraintViol > 1e5 ||
		math.IsNaN(c.ScalarScore) || math.IsInf(c.ScalarScore, 0) ||
		math.IsNaN(bx) || math.IsNaN(by) || math.IsInf(bx, 0) || math.IsInf(by, 0) {
		return false
	}
	spanX := a.AxisXMax - a.AxisXMin
	spanY := a.AxisYMax - a.AxisYMin
	if spanX < 1e-12 {
		spanX = 1.0
	}
	if spanY < 1e-12 {
		spanY = 1.0
	}
	nx := clampRange((bx-a.AxisXMin)/spanX, 0.0, 0.999999)
	ny := clampRange((by-a.AxisYMin)/spanY, 0.0, 0.999999)
	row := int(nx * float64(a.Rows))
	col := int(ny * float64(a.Cols))
	if row >= a.Rows {
		row = a.Rows - 1
	}
	if col >= a.Cols {
		col = a.Cols - 1
	}
	cur := a.grid[row][col]
	if cur != nil && c.ScalarScore <= cur.Candidate.ScalarScore {
		return false
	}
	arch := defaultNicheLabel(row, col, a.Rows, a.Cols)
	if a.classify != nil {
		arch = a.classify(row, col, a.Rows, a.Cols)
	}
	a.grid[row][col] = &Cell[T]{
		Row:              row,
		Col:              col,
		BehaviorX:        bx,
		BehaviorY:        by,
		NormX:            nx,
		NormY:            ny,
		Archetype:        arch,
		Candidate:        c,
		UncertaintySigma: sigma,
		VerifiedExact:    true,
		GradRefined:      gradRefined,
	}
	return true
}

// Elites returns all currently occupied cell candidates in row-major order.
func (a *Archive[T]) Elites() []Candidate[T] {
	var out []Candidate[T]
	for r := 0; r < a.Rows; r++ {
		for c := 0; c < a.Cols; c++ {
			if a.grid[r][c] != nil {
				out = append(out, a.grid[r][c].Candidate)
			}
		}
	}
	return out
}

// RebuildSummary refreshes Cells, ArchetypeChampions, CoveragePct, and QDScore.
func (a *Archive[T]) RebuildSummary() {
	if a == nil || a.Rows <= 0 || a.Cols <= 0 {
		return
	}
	cells := make([]Cell[T], 0, a.Rows*a.Cols)
	champions := make(map[string]Candidate[T])
	qd := 0.0
	for r := 0; r < a.Rows; r++ {
		for c := 0; c < a.Cols; c++ {
			cell := a.grid[r][c]
			if cell == nil {
				continue
			}
			cells = append(cells, *cell)
			qd += cell.Candidate.ScalarScore
			if prev, ok := champions[cell.Archetype]; !ok || cell.Candidate.ScalarScore > prev.ScalarScore {
				champions[cell.Archetype] = cell.Candidate
			}
		}
	}
	a.Cells = cells
	a.ArchetypeChampions = champions
	a.CoveragePct = 100.0 * float64(len(cells)) / float64(a.Rows*a.Cols)
	a.QDScore = qd
}

// EvalFunc evaluates a genome vector and returns the Candidate plus its (bx, by) behavior coordinates.
type EvalFunc[T any] func(ctx context.Context, genome []float64, id string, iter int) (Candidate[T], float64, float64, error)

// RunMAPElites executes a deterministic 2D MAP-Elites quality-diversity search over [lo, hi].
func RunMAPElites[T any](
	ctx context.Context,
	lo, hi, baseline []float64,
	cfg MAPElitesConfig,
	eval EvalFunc[T],
	onIter func(iter, total, filled int, best Candidate[T]),
) (*Archive[T], error) {
	if len(lo) == 0 || len(lo) != len(hi) {
		return nil, errors.New("optim: invalid genome bounds")
	}
	if eval == nil {
		return nil, errors.New("optim: nil EvalFunc")
	}
	cfg = cfg.Normalized()
	rng := rand.New(rand.NewPCG(cfg.Seed+2026, cfg.Seed^0x6c62272e07bb0142))
	nVars := len(lo)

	type sample struct {
		cand   Candidate[T]
		bx, by float64
	}
	initSamples := make([]sample, 0, cfg.InitialSamples)

	if len(baseline) == nVars {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, bx, by, err := eval(ctx, append([]float64(nil), baseline...), "map-baseline", 0)
		if err != nil {
			return nil, err
		}
		initSamples = append(initSamples, sample{cand: c, bx: bx, by: by})
	}

	nLHS := cfg.InitialSamples - len(initSamples)
	if nLHS > 0 {
		lhs := LatinHypercube(nLHS, lo, hi, rng)
		for i, g := range lhs {
			if ctx != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c, bx, by, err := eval(ctx, g, fmt.Sprintf("map-init-%d", i+1), 0)
			if err != nil {
				return nil, err
			}
			initSamples = append(initSamples, sample{cand: c, bx: bx, by: by})
		}
	}

	if cfg.AutoBounds {
		bxMin, bxMax := math.Inf(1), math.Inf(-1)
		byMin, byMax := math.Inf(1), math.Inf(-1)
		for _, s := range initSamples {
			if !math.IsNaN(s.bx) && !math.IsInf(s.bx, 0) {
				bxMin = math.Min(bxMin, s.bx)
				bxMax = math.Max(bxMax, s.bx)
			}
			if !math.IsNaN(s.by) && !math.IsInf(s.by, 0) {
				byMin = math.Min(byMin, s.by)
				byMax = math.Max(byMax, s.by)
			}
		}
		if math.IsInf(bxMin, 1) || bxMax-bxMin < 1e-6 {
			bxMin, bxMax = 0, 1
		}
		if math.IsInf(byMin, 1) || byMax-byMin < 1e-6 {
			byMin, byMax = 0, 1
		}
		cfg.AxisXMin, cfg.AxisXMax = bxMin, bxMax
		cfg.AxisYMin, cfg.AxisYMax = byMin, byMax
	}

	arch := NewArchive[T](cfg)
	for _, s := range initSamples {
		arch.Insert(s.cand, s.bx, s.by, 0, false)
	}
	arch.ExactEvals = len(initSamples)

	mutProb := 1.0 / float64(nVars)
	for iter := 1; iter <= cfg.Iterations; iter++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		elites := arch.Elites()
		if len(elites) == 0 && len(initSamples) > 0 {
			elites = []Candidate[T]{initSamples[0].cand}
		}
		for b := 0; b < cfg.BatchSize; b++ {
			if ctx != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			p1 := elites[rng.IntN(len(elites))]
			p2 := elites[rng.IntN(len(elites))]
			c1, _ := SBXCrossover(rng, p1.Genome, p2.Genome, lo, hi, cfg.CrossoverProb, cfg.EtaC)
			PolyMutate(rng, c1, lo, hi, mutProb, cfg.EtaM, cfg.MutationSigma)
			cand, bx, by, err := eval(ctx, c1, fmt.Sprintf("map-i%d-b%d", iter, b), iter)
			if err != nil {
				return nil, err
			}
			arch.ExactEvals++
			arch.Insert(cand, bx, by, 0, false)
		}
		if onIter != nil {
			curElites := arch.Elites()
			onIter(iter, cfg.Iterations, len(curElites), BestCandidate(curElites))
		}
	}

	arch.RebuildSummary()
	return arch, nil
}

func defaultNicheLabel(row, col, rows, cols int) string {
	highX := row >= rows/2
	highY := col >= cols/2
	switch {
	case highX && highY:
		return "High-X / High-Y"
	case highX && !highY:
		return "High-X / Low-Y"
	case !highX && highY:
		return "Low-X / High-Y"
	default:
		return "Balanced"
	}
}
