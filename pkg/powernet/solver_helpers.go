package powernet

import (
	"fmt"
	"math"
	"sort"
)

func (n *PowerNetwork) buildSnapshot(
	busIDs, batIDs, genIDs, conIDs, brkIDs, cabIDs, loadIDs []string,
) *PowerSnapshot {
	snap := &PowerSnapshot{
		SimTimeSec: n.SimTimeSec,
		Buses:      make(map[string]Bus, len(busIDs)),
		Batteries:  make(map[string]Battery, len(batIDs)),
		Generators: make(map[string]Generator, len(genIDs)),
		Contactors: make(map[string]Contactor, len(conIDs)),
		Breakers:   make(map[string]Breaker, len(brkIDs)),
		Cables:     make(map[string]Cable, len(cabIDs)),
		Loads:      make(map[string]Load, len(loadIDs)),
	}

	for _, id := range busIDs {
		b := *n.Buses[id]
		snap.Buses[id] = b
		if b.UnderVoltage {
			snap.AnyUnderVoltage = true
		}
	}
	for _, id := range batIDs {
		bat := *n.Batteries[id]
		snap.Batteries[id] = bat
		if bat.PowerW > 0 {
			snap.TotalGenerationW += bat.PowerW
		}
	}
	for _, id := range genIDs {
		g := *n.Generators[id]
		snap.Generators[id] = g
		snap.TotalGenerationW += g.PowerW
	}
	for _, id := range conIDs {
		snap.Contactors[id] = *n.Contactors[id]
	}
	for _, id := range brkIDs {
		brk := *n.Breakers[id]
		snap.Breakers[id] = brk
		if brk.Tripped {
			snap.AnyBreakerTripped = true
		}
	}
	for _, id := range cabIDs {
		cab := *n.Cables[id]
		snap.Cables[id] = cab
		snap.TotalCableLossW += cab.PowerLossW
		if cab.AmpacityRatio > 1.0 {
			snap.AnyCableOverAmpacity = true
		}
	}
	for _, id := range loadIDs {
		ld := *n.Loads[id]
		snap.Loads[id] = ld
		snap.TotalLoadW += ld.PowerW
	}
	return snap
}

func batteryMaxDischargeA(bat *Battery) float64 {
	cRate := bat.MaxBurstC
	if cRate <= 0 {
		cRate = bat.MaxContinuousC
	}
	if cRate <= 0 {
		return 0
	}
	return cRate * bat.CapacityAh
}

func batteryMaxChargeA(bat *Battery) float64 {
	cRate := bat.MaxContinuousC
	if cRate <= 0 {
		return 0
	}
	return cRate * bat.CapacityAh
}

// solveLinearSystemInPlace solves the row-major n x n system mat * x = rhs in place
// using Gaussian elimination with partial pivoting, writing the solution into x.
func solveLinearSystemInPlace(n int, mat, rhs, x []float64) error {
	if n == 0 {
		return nil
	}

	for col := range n {
		pivot := col
		maxVal := math.Abs(mat[col*n+col])
		for row := col + 1; row < n; row++ {
			if v := math.Abs(mat[row*n+col]); v > maxVal {
				maxVal = v
				pivot = row
			}
		}
		if maxVal < 1e-18 {
			return fmt.Errorf("%w: singular nodal matrix", ErrInvalidParam)
		}
		if pivot != col {
			colOff, pivOff := col*n, pivot*n
			for k := col; k < n; k++ {
				mat[colOff+k], mat[pivOff+k] = mat[pivOff+k], mat[colOff+k]
			}
			rhs[col], rhs[pivot] = rhs[pivot], rhs[col]
		}
		colOff := col * n
		diag := mat[colOff+col]
		for row := col + 1; row < n; row++ {
			rowOff := row * n
			factor := mat[rowOff+col] / diag
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				mat[rowOff+k] -= factor * mat[colOff+k]
			}
			rhs[row] -= factor * rhs[col]
		}
	}

	for row := n - 1; row >= 0; row-- {
		rowOff := row * n
		sum := rhs[row]
		for k := row + 1; k < n; k++ {
			sum -= mat[rowOff+k] * x[k]
		}
		x[row] = sum / mat[rowOff+row]
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
