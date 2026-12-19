package equations

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Binding maps a resolved graph variable or equation output onto a canonical
// parameter target path on a parametric model.
type Binding struct {
	Variable string `json:"variable"`
	Target   string `json:"target"`
}

// ValidateTargetPath validates a generic dot-separated parameter target path.
func ValidateTargetPath(targetPath string) error {
	t := strings.TrimSpace(targetPath)
	if t == "" {
		return fmt.Errorf("%w: empty target path", ErrInvalidBinding)
	}
	for _, seg := range strings.Split(t, ".") {
		if strings.TrimSpace(seg) == "" {
			return fmt.Errorf("%w: malformed target path %q", ErrInvalidBinding, targetPath)
		}
	}
	return nil
}

// Graph manages a thread-safe parametric design variable and live equation
// dependency DAG with topological evaluation and cycle detection.
type Graph struct {
	mu              sync.RWMutex
	variables       map[string]float64
	equations       map[string]*Expr
	values          map[string]float64
	bindings        []Binding
	targetValidator func(string) error
	topoOrder       []string
	topoDirty       bool
}

// NewGraph constructs an empty parametric variable and equation graph.
func NewGraph() *Graph {
	return &Graph{
		variables: make(map[string]float64),
		equations: make(map[string]*Expr),
		values:    make(map[string]float64),
		topoDirty: true,
	}
}

// SetTargetValidator configures an optional domain-specific validator invoked by Bind.
func (g *Graph) SetTargetValidator(fn func(string) error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.targetValidator = fn
}

// SetVariable defines or updates an independent numeric design variable.
// If name previously held an equation, it is replaced by the variable.
func (g *Graph) SetVariable(name string, val float64) error {
	if err := ValidateIdentifier(name); err != nil {
		return err
	}
	cleanVal, err := checkFinite(val, name)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, wasEq := g.equations[name]; wasEq {
		delete(g.equations, name)
		g.topoDirty = true
	} else if _, existed := g.variables[name]; !existed {
		g.topoDirty = true
	}
	g.variables[name] = cleanVal
	g.values[name] = cleanVal
	return nil
}

// UpdateVariable atomically updates an independent variable and immediately
// re-evaluates all downstream equations in topological order, returning a
// snapshot of all resolved variable and equation values.
func (g *Graph) UpdateVariable(name string, val float64) (map[string]float64, error) {
	if err := ValidateIdentifier(name); err != nil {
		return nil, err
	}
	cleanVal, err := checkFinite(val, name)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, wasEq := g.equations[name]; wasEq {
		delete(g.equations, name)
		g.topoDirty = true
	} else if _, existed := g.variables[name]; !existed {
		g.topoDirty = true
	}
	g.variables[name] = cleanVal
	g.values[name] = cleanVal
	return g.evaluateLocked()
}

// SetEquation compiles exprSrc and registers name as a derived equation node.
// If name previously held an independent variable, it becomes derived.
func (g *Graph) SetEquation(name, exprSrc string) error {
	if err := ValidateIdentifier(name); err != nil {
		return err
	}
	compiled, err := ParseExpr(exprSrc)
	if err != nil {
		return fmt.Errorf("equation %q: %w", name, err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.variables, name)
	g.equations[name] = compiled
	g.topoDirty = true
	return nil
}

// Remove deletes a variable or equation node (and any bindings from it).
func (g *Graph) Remove(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.variables, name)
	delete(g.equations, name)
	delete(g.values, name)
	g.topoDirty = true
	kept := g.bindings[:0]
	for _, b := range g.bindings {
		if b.Variable != name {
			kept = append(kept, b)
		}
	}
	g.bindings = kept
}

// Bind associates variable/equation name with a canonical model target path.
func (g *Graph) Bind(varName, targetPath string) error {
	if err := ValidateIdentifier(varName); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	validator := g.targetValidator
	if validator == nil {
		validator = ValidateTargetPath
	}
	if err := validator(targetPath); err != nil {
		return err
	}
	for i := range g.bindings {
		if g.bindings[i].Target == targetPath {
			g.bindings[i].Variable = varName
			return nil
		}
	}
	g.bindings = append(g.bindings, Binding{
		Variable: varName,
		Target:   targetPath,
	})
	return nil
}

// Bindings returns a deterministic copy of registered model parameter bindings.
func (g *Graph) Bindings() []Binding {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]Binding, len(g.bindings))
	copy(out, g.bindings)
	return out
}

// Value returns the most recently evaluated value of name.
func (g *Graph) Value(name string) (float64, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	v, ok := g.values[name]
	return v, ok
}

// TopologicalOrder computes a deterministic topological evaluation order over
// all equation nodes using Kahn's in-degree algorithm, falling back to exact
// 3-color DFS cycle extraction to return a structured *CycleError on cycles.
func (g *Graph) TopologicalOrder() ([]string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.topologicalOrderLocked()
}

func (g *Graph) topologicalOrderLocked() ([]string, error) {
	if len(g.equations) == 0 {
		return nil, nil
	}

	// Verify all referenced symbols exist either as variables or equations,
	// after first checking for dependency cycles among equation nodes so
	// self/mutual cycles report CycleError even before external vars are set.
	if cycle := g.detectCycleLocked(); len(cycle) > 0 {
		return nil, &CycleError{Cycle: cycle}
	}

	eqNames := make([]string, 0, len(g.equations))
	for name := range g.equations {
		eqNames = append(eqNames, name)
	}
	sort.Strings(eqNames)

	// Check undefined variables deterministically.
	for _, name := range eqNames {
		for _, dep := range g.equations[name].Variables() {
			_, isVar := g.variables[dep]
			_, isEq := g.equations[dep]
			if !isVar && !isEq {
				return nil, fmt.Errorf("equation %q: %w: %q", name, ErrUndefinedVariable, dep)
			}
		}
	}

	// Kahn's topological sort over equation-to-equation dependencies:
	// edge dep -> name means dep must be evaluated before name.
	inDegree := make(map[string]int, len(eqNames))
	dependents := make(map[string][]string, len(eqNames))
	for _, name := range eqNames {
		inDegree[name] = 0
	}
	for _, name := range eqNames {
		for _, dep := range g.equations[name].Variables() {
			if _, isEq := g.equations[dep]; isEq {
				inDegree[name]++
				dependents[dep] = append(dependents[dep], name)
			}
		}
	}
	for k := range dependents {
		sort.Strings(dependents[k])
	}

	ready := make([]string, 0, len(eqNames))
	for _, name := range eqNames {
		if inDegree[name] == 0 {
			ready = append(ready, name)
		}
	}

	order := make([]string, 0, len(eqNames))
	for len(ready) > 0 {
		u := ready[0]
		ready = ready[1:]
		order = append(order, u)
		for _, v := range dependents[u] {
			inDegree[v]--
			if inDegree[v] == 0 {
				ready = insertSorted(ready, v)
			}
		}
	}

	if len(order) != len(eqNames) {
		cycle := g.detectCycleLocked()
		return nil, &CycleError{Cycle: cycle}
	}
	return order, nil
}

func insertSorted(list []string, item string) []string {
	idx := sort.SearchStrings(list, item)
	list = append(list, "")
	copy(list[idx+1:], list[idx:])
	list[idx] = item
	return list
}

func (g *Graph) detectCycleLocked() []string {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	names := make([]string, 0, len(g.equations))
	for name := range g.equations {
		names = append(names, name)
	}
	sort.Strings(names)

	color := make(map[string]int, len(names))
	stack := make([]string, 0, len(names))

	var found []string
	var dfs func(u string) bool
	dfs = func(u string) bool {
		color[u] = visiting
		stack = append(stack, u)
		for _, dep := range g.equations[u].Variables() {
			if _, isEq := g.equations[dep]; !isEq {
				continue
			}
			switch color[dep] {
			case visiting:
				start := 0
				for i, s := range stack {
					if s == dep {
						start = i
						break
					}
				}
				found = canonicalizeCycle(stack[start:])
				return true
			case unvisited:
				if dfs(dep) {
					return true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = visited
		return false
	}

	for _, name := range names {
		if color[name] == unvisited {
			if dfs(name) {
				return found
			}
		}
	}
	return nil
}

func canonicalizeCycle(loop []string) []string {
	if len(loop) == 0 {
		return nil
	}
	minIdx := 0
	for i := 1; i < len(loop); i++ {
		if loop[i] < loop[minIdx] {
			minIdx = i
		}
	}
	out := make([]string, 0, len(loop)+1)
	for i := 0; i < len(loop); i++ {
		out = append(out, loop[(minIdx+i)%len(loop)])
	}
	out = append(out, out[0])
	return out
}

// Evaluate topologically sorts and evaluates the entire variable + equation DAG,
// caching and returning a fresh map of all resolved finite float64 values.
func (g *Graph) Evaluate() (map[string]float64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.evaluateLocked()
}

func (g *Graph) evaluateLocked() (map[string]float64, error) {
	var order []string
	if !g.topoDirty {
		order = g.topoOrder
	} else {
		var err error
		order, err = g.topologicalOrderLocked()
		if err != nil {
			return nil, err
		}
		g.topoOrder = order
		g.topoDirty = false
	}

	env := make(map[string]float64, len(g.variables)+len(g.equations))
	for k, v := range g.variables {
		cv, err := checkFinite(v, k)
		if err != nil {
			return nil, err
		}
		env[k] = cv
	}
	for _, eqName := range order {
		val, err := g.equations[eqName].Eval(env)
		if err != nil {
			return nil, fmt.Errorf("equation %q: %w", eqName, err)
		}
		env[eqName] = val
	}

	g.values = make(map[string]float64, len(env))
	out := make(map[string]float64, len(env))
	for k, v := range env {
		g.values[k] = v
		out[k] = v
	}
	return out, nil
}
