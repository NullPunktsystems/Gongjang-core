// Package mdao implements Gongjang-core's pure-Go Multi-Disciplinary Design
// Analysis and Optimization (MDAO) framework: DesignSpace normalization,
// parallel evaluation, DOE (Maximin LHS, Joe-Kuo Sobol'), sensitivity analysis,
// local & global optimizers (Nelder-Mead, Powell, DE/JADE, NSGA-II), and
// surrogate-assisted Bayesian optimization (RBF, Matérn-5/2 Kriging EGO/EIC).
package mdao

import (
	"errors"
	"fmt"
	"math"
)

// VarType classifies an optimization variable.
type VarType uint8

const (
	VarContinuous VarType = iota
	VarInteger
)

// Variable defines one bounded design variable in a DesignSpace.
type Variable struct {
	Name    string  `json:"name"`
	Path    string  `json:"path,omitempty"`
	Type    VarType `json:"type"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Unit    string  `json:"unit,omitempty"`
	Nominal float64 `json:"nominal,omitempty"`
}

// DesignVar is an alias for Variable for readability in external callers.
type DesignVar = Variable

// Clamp enforces bounds and integer rounding if VarInteger.
//syubil:no_nan
func (v Variable) Clamp(val float64) float64 {
	if math.IsNaN(val) {
		if v.Type == VarInteger {
			return math.Round(v.Min)
		}
		return v.Min
	}
	if val < v.Min {
		val = v.Min
	}
	if val > v.Max {
		val = v.Max
	}
	if v.Type == VarInteger {
		val = math.Round(val)
	}
	return val
}

// DesignSpace holds bounded design variables and maps between normalized
// u in [0,1]^D, physical vectors x, and named parameter maps.
type DesignSpace struct {
	Variables []Variable
}

// NewDesignSpace validates variable definitions and returns a DesignSpace.
func NewDesignSpace(vars []Variable) (*DesignSpace, error) {
	if len(vars) == 0 {
		return nil, errors.New("mdao: design space must have at least one variable")
	}
	seen := make(map[string]struct{}, len(vars))
	cp := make([]Variable, len(vars))
	for i, v := range vars {
		if v.Name == "" {
			v.Name = v.Path
		}
		if v.Name == "" {
			return nil, fmt.Errorf("mdao: variable %d has empty name and path", i)
		}
		if _, dup := seen[v.Name]; dup {
			return nil, fmt.Errorf("mdao: duplicate variable name %q", v.Name)
		}
		seen[v.Name] = struct{}{}
		if math.IsNaN(v.Min) || math.IsNaN(v.Max) || v.Max <= v.Min {
			return nil, fmt.Errorf("mdao: variable %q invalid bounds [%g, %g]", v.Name, v.Min, v.Max)
		}
		cp[i] = v
	}
	return &DesignSpace{Variables: cp}, nil
}

// Dim returns the dimensionality D of the design space.
func (ds *DesignSpace) Dim() int { return len(ds.Variables) }

// Denormalize maps u in [0,1]^D to physical design vector x.
func (ds *DesignSpace) Denormalize(u []float64) []float64 {
	x := make([]float64, len(ds.Variables))
	for i, v := range ds.Variables {
		ui := 0.5
		if i < len(u) {
			ui = u[i]
		}
		if ui < 0 {
			ui = 0
		} else if ui > 1 {
			ui = 1
		}
		x[i] = v.Clamp(v.Min + ui*(v.Max-v.Min))
	}
	return x
}

// Normalize maps physical design vector x to u in [0,1]^D.
func (ds *DesignSpace) Normalize(x []float64) []float64 {
	u := make([]float64, len(ds.Variables))
	for i, v := range ds.Variables {
		xi := v.Nominal
		if i < len(x) {
			xi = x[i]
		}
		ui := (xi - v.Min) / (v.Max - v.Min)
		if ui < 0 {
			ui = 0
		} else if ui > 1 {
			ui = 1
		}
		u[i] = ui
	}
	return u
}

// ToMap converts a physical vector x into a named parameter map keyed by Variable.Name.
func (ds *DesignSpace) ToMap(x []float64) map[string]float64 {
	m := make(map[string]float64, len(ds.Variables))
	for i, v := range ds.Variables {
		val := v.Nominal
		if i < len(x) {
			val = x[i]
		}
		m[v.Name] = v.Clamp(val)
	}
	return m
}

// FromMap converts a named parameter map into a clamped physical vector x.
func (ds *DesignSpace) FromMap(params map[string]float64) []float64 {
	x := make([]float64, len(ds.Variables))
	for i, v := range ds.Variables {
		val := v.Nominal
		if p, ok := params[v.Name]; ok {
			val = p
		} else if v.Path != "" {
			if p, ok := params[v.Path]; ok {
				val = p
			}
		}
		x[i] = v.Clamp(val)
	}
	return x
}
