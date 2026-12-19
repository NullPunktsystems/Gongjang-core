// Package equations implements a deterministic pure-Go parametric expression
// evaluator, topological variable/equation dependency DAG with exact cycle
// reporting, and parameter binding registry.
package equations

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Sentinel errors returned by expression parsing, DAG topological sorting,
// evaluation, and model parameter binding.
var (
	ErrInvalidExpression  = errors.New("equations: invalid expression")
	ErrUndefinedVariable  = errors.New("equations: undefined variable")
	ErrDivisionByZero     = errors.New("equations: division by zero")
	ErrNonFinite          = errors.New("equations: non-finite numeric value")
	ErrReservedIdentifier = errors.New("equations: reserved identifier")
	ErrInvalidBinding     = errors.New("equations: invalid model parameter binding")
)

// CycleError reports an exact directed dependency cycle in the equation graph
// (for example: a -> b -> a).
type CycleError struct {
	Cycle []string
}

func (e *CycleError) Error() string {
	if e == nil || len(e.Cycle) == 0 {
		return "equations: dependency cycle detected"
	}
	return "equations: dependency cycle detected: " + strings.Join(e.Cycle, " -> ")
}

type tokenKind uint8

const (
	tokEOF tokenKind = iota
	tokNumber
	tokIdent
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokCaret
	tokLParen
	tokRParen
	tokComma
)

type token struct {
	kind tokenKind
	text string
	num  float64
	pos  int
}

func lexExpr(src string) ([]token, error) {
	if strings.TrimSpace(src) == "" {
		return nil, fmt.Errorf("%w: empty expression", ErrInvalidExpression)
	}
	toks := make([]token, 0, len(src)/2+2)
	i := 0
	n := len(src)
	for i < n {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		switch ch {
		case '+':
			toks = append(toks, token{kind: tokPlus, text: "+", pos: i})
			i++
		case '-':
			toks = append(toks, token{kind: tokMinus, text: "-", pos: i})
			i++
		case '*':
			toks = append(toks, token{kind: tokStar, text: "*", pos: i})
			i++
		case '/':
			toks = append(toks, token{kind: tokSlash, text: "/", pos: i})
			i++
		case '^':
			toks = append(toks, token{kind: tokCaret, text: "^", pos: i})
			i++
		case '(':
			toks = append(toks, token{kind: tokLParen, text: "(", pos: i})
			i++
		case ')':
			toks = append(toks, token{kind: tokRParen, text: ")", pos: i})
			i++
		case ',':
			toks = append(toks, token{kind: tokComma, text: ",", pos: i})
			i++
		default:
			if (ch >= '0' && ch <= '9') || ch == '.' {
				start := i
				hasDot := ch == '.'
				hasDigit := ch >= '0' && ch <= '9'
				i++
				for i < n {
					c := src[i]
					if c >= '0' && c <= '9' {
						hasDigit = true
						i++
					} else if c == '.' && !hasDot {
						hasDot = true
						i++
					} else {
						break
					}
				}
				if !hasDigit {
					return nil, fmt.Errorf("%w: unexpected '.' at byte %d", ErrInvalidExpression, start)
				}
				if i < n && (src[i] == 'e' || src[i] == 'E') {
					i++
					if i < n && (src[i] == '+' || src[i] == '-') {
						i++
					}
					expStart := i
					for i < n && src[i] >= '0' && src[i] <= '9' {
						i++
					}
					if i == expStart {
						return nil, fmt.Errorf("%w: malformed exponent at byte %d", ErrInvalidExpression, start)
					}
				}
				lit := src[start:i]
				val, err := strconv.ParseFloat(lit, 64)
				if err != nil {
					return nil, fmt.Errorf("%w: bad number %q: %v", ErrInvalidExpression, lit, err)
				}
				if math.IsNaN(val) || math.IsInf(val, 0) {
					return nil, fmt.Errorf("%w: literal %q overflows float64", ErrNonFinite, lit)
				}
				toks = append(toks, token{kind: tokNumber, text: lit, num: val, pos: start})
				continue
			}
			if isIdentStart(rune(ch)) {
				start := i
				i++
				for i < n && isIdentPart(rune(src[i])) {
					i++
				}
				ident := src[start:i]
				toks = append(toks, token{kind: tokIdent, text: ident, pos: start})
				continue
			}
			return nil, fmt.Errorf("%w: unexpected character %q at byte %d", ErrInvalidExpression, ch, i)
		}
	}
	toks = append(toks, token{kind: tokEOF, pos: n})
	return toks, nil
}

func isIdentStart(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isIdentPart(r rune) bool {
	return isIdentStart(r) || unicode.IsDigit(r)
}

// ValidateIdentifier checks that name is a valid ASCII variable/equation name
// and not a reserved mathematical constant or built-in function name.
func ValidateIdentifier(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty variable name", ErrInvalidExpression)
	}
	for idx, r := range name {
		if idx == 0 && !isIdentStart(r) {
			return fmt.Errorf("%w: invalid identifier %q", ErrInvalidExpression, name)
		}
		if idx > 0 && !isIdentPart(r) {
			return fmt.Errorf("%w: invalid identifier %q", ErrInvalidExpression, name)
		}
	}
	if isReservedName(name) {
		return fmt.Errorf("%w: %q is a built-in math symbol", ErrReservedIdentifier, name)
	}
	return nil
}

func isReservedName(name string) bool {
	switch name {
	case "pi", "NaN", "Inf",
		"sin", "cos", "tan", "asin", "acos", "atan", "atan2",
		"sqrt", "abs", "min", "max", "clamp", "deg2rad", "rad2deg":
		return true
	default:
		return false
	}
}

type astNode interface {
	eval(env map[string]float64) (float64, error)
	collectVars(dst map[string]struct{})
}

type numNode struct {
	val float64
}

func (n numNode) eval(_ map[string]float64) (float64, error) {
	return checkFinite(n.val, "literal")
}

func (n numNode) collectVars(_ map[string]struct{}) {}

type varNode struct {
	name string
}

func (v varNode) eval(env map[string]float64) (float64, error) {
	if v.name == "pi" {
		return math.Pi, nil
	}
	val, ok := env[v.name]
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrUndefinedVariable, v.name)
	}
	return checkFinite(val, v.name)
}

func (v varNode) collectVars(dst map[string]struct{}) {
	if v.name != "pi" {
		dst[v.name] = struct{}{}
	}
}

type unaryNode struct {
	op    tokenKind
	child astNode
}

func (u unaryNode) eval(env map[string]float64) (float64, error) {
	v, err := u.child.eval(env)
	if err != nil {
		return 0, err
	}
	if u.op == tokMinus {
		return checkFinite(-v, "unary -")
	}
	return v, nil
}

func (u unaryNode) collectVars(dst map[string]struct{}) {
	u.child.collectVars(dst)
}

type binaryNode struct {
	op          tokenKind
	left, right astNode
}

func (b binaryNode) eval(env map[string]float64) (float64, error) {
	lv, err := b.left.eval(env)
	if err != nil {
		return 0, err
	}
	rv, err := b.right.eval(env)
	if err != nil {
		return 0, err
	}
	switch b.op {
	case tokPlus:
		return checkFinite(lv+rv, "+")
	case tokMinus:
		return checkFinite(lv-rv, "-")
	case tokStar:
		return checkFinite(lv*rv, "*")
	case tokSlash:
		if rv == 0 {
			return 0, fmt.Errorf("%w: %g / 0", ErrDivisionByZero, lv)
		}
		return checkFinite(lv/rv, "/")
	case tokCaret:
		if lv == 0 && rv < 0 {
			return 0, fmt.Errorf("%w: 0 ^ %g", ErrDivisionByZero, rv)
		}
		return checkFinite(math.Pow(lv, rv), "^")
	default:
		return 0, fmt.Errorf("%w: unknown binary operator", ErrInvalidExpression)
	}
}

func (b binaryNode) collectVars(dst map[string]struct{}) {
	b.left.collectVars(dst)
	b.right.collectVars(dst)
}

type callNode struct {
	fn   string
	args []astNode
}

func (c callNode) eval(env map[string]float64) (float64, error) {
	var stackVals [4]float64
	var vals []float64
	if len(c.args) <= len(stackVals) {
		vals = stackVals[:len(c.args)]
	} else {
		vals = make([]float64, len(c.args))
	}
	for i, arg := range c.args {
		v, err := arg.eval(env)
		if err != nil {
			return 0, err
		}
		vals[i] = v
	}
	switch c.fn {
	case "pi":
		return math.Pi, nil
	case "sin":
		return checkFinite(math.Sin(vals[0]), "sin")
	case "cos":
		return checkFinite(math.Cos(vals[0]), "cos")
	case "tan":
		return checkFinite(math.Tan(vals[0]), "tan")
	case "asin":
		if vals[0] < -1.0 || vals[0] > 1.0 {
			return 0, fmt.Errorf("%w: asin(%g) domain [-1, 1]", ErrNonFinite, vals[0])
		}
		return checkFinite(math.Asin(vals[0]), "asin")
	case "acos":
		if vals[0] < -1.0 || vals[0] > 1.0 {
			return 0, fmt.Errorf("%w: acos(%g) domain [-1, 1]", ErrNonFinite, vals[0])
		}
		return checkFinite(math.Acos(vals[0]), "acos")
	case "atan":
		return checkFinite(math.Atan(vals[0]), "atan")
	case "atan2":
		return checkFinite(math.Atan2(vals[0], vals[1]), "atan2")
	case "sqrt":
		if vals[0] < 0 {
			return 0, fmt.Errorf("%w: sqrt(%g) of negative value", ErrNonFinite, vals[0])
		}
		return checkFinite(math.Sqrt(vals[0]), "sqrt")
	case "abs":
		return checkFinite(math.Abs(vals[0]), "abs")
	case "deg2rad":
		return checkFinite(vals[0]*(math.Pi/180.0), "deg2rad")
	case "rad2deg":
		return checkFinite(vals[0]*(180.0/math.Pi), "rad2deg")
	case "min":
		best := vals[0]
		for _, v := range vals[1:] {
			if v < best {
				best = v
			}
		}
		return checkFinite(best, "min")
	case "max":
		best := vals[0]
		for _, v := range vals[1:] {
			if v > best {
				best = v
			}
		}
		return checkFinite(best, "max")
	case "clamp":
		x, lo, hi := vals[0], vals[1], vals[2]
		if lo > hi {
			return 0, fmt.Errorf("%w: clamp lower bound %g exceeds upper bound %g", ErrInvalidExpression, lo, hi)
		}
		if x < lo {
			return lo, nil
		}
		if x > hi {
			return hi, nil
		}
		return x, nil
	default:
		return 0, fmt.Errorf("%w: unknown function %q", ErrInvalidExpression, c.fn)
	}
}

func (c callNode) collectVars(dst map[string]struct{}) {
	for _, arg := range c.args {
		arg.collectVars(dst)
	}
}

func checkFinite(v float64, ctx string) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%w in %s", ErrNonFinite, ctx)
	}
	if v == 0 {
		return 0, nil
	}
	return v, nil
}

// Expr is a compiled, immutable mathematical expression AST.
type Expr struct {
	source string
	root   astNode
	vars   []string
}

// Source returns the raw expression string used to compile Expr.
func (e *Expr) Source() string {
	if e == nil {
		return ""
	}
	return e.source
}

// Variables returns the sorted unique external variable names referenced by Expr.
func (e *Expr) Variables() []string {
	if e == nil || len(e.vars) == 0 {
		return nil
	}
	out := make([]string, len(e.vars))
	copy(out, e.vars)
	return out
}

// Eval evaluates the expression against env, rejecting missing variables,
// division by zero, and NaN/Inf results.
func (e *Expr) Eval(env map[string]float64) (float64, error) {
	if e == nil || e.root == nil {
		return 0, fmt.Errorf("%w: nil compiled expression", ErrInvalidExpression)
	}
	return e.root.eval(env)
}

const (
	// MaxExprBytes caps raw expression source length to bound lexer/AST allocations.
	MaxExprBytes = 16384
	// MaxExprDepth caps parser recursion depth to prevent stack-overflow DoS (CWE-674).
	MaxExprDepth = 64
)

type parser struct {
	toks  []token
	pos   int
	depth int
}

// ParseExpr lexes and parses a deterministic arithmetic expression AST.
func ParseExpr(src string) (*Expr, error) {
	if len(src) > MaxExprBytes {
		return nil, fmt.Errorf("%w: expression exceeds %d byte limit", ErrInvalidExpression, MaxExprBytes)
	}
	toks, err := lexExpr(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	root, err := p.parseAddSub()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		tok := p.peek()
		return nil, fmt.Errorf("%w: unexpected token %q at byte %d", ErrInvalidExpression, tok.text, tok.pos)
	}
	vset := make(map[string]struct{})
	root.collectVars(vset)
	vars := make([]string, 0, len(vset))
	for v := range vset {
		vars = append(vars, v)
	}
	sort.Strings(vars)
	return &Expr{
		source: strings.TrimSpace(src),
		root:   root,
		vars:   vars,
	}, nil
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{kind: tokEOF}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *parser) parseAddSub() (astNode, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for {
		k := p.peek().kind
		if k != tokPlus && k != tokMinus {
			return left, nil
		}
		op := p.next().kind
		right, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: op, left: left, right: right}
	}
}

func (p *parser) parseMulDiv() (astNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		k := p.peek().kind
		if k != tokStar && k != tokSlash {
			return left, nil
		}
		op := p.next().kind
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: op, left: left, right: right}
	}
}

func (p *parser) enterDepth() error {
	p.depth++
	if p.depth > MaxExprDepth {
		return fmt.Errorf("%w: expression nesting depth exceeds %d", ErrInvalidExpression, MaxExprDepth)
	}
	return nil
}

func (p *parser) leaveDepth() {
	p.depth--
}

func (p *parser) parseUnary() (astNode, error) {
	k := p.peek().kind
	if k == tokPlus || k == tokMinus {
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		op := p.next().kind
		child, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryNode{op: op, child: child}, nil
	}
	return p.parsePower()
}

func (p *parser) parsePower() (astNode, error) {
	base, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	if p.peek().kind == tokCaret {
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		p.next()
		exp, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return binaryNode{op: tokCaret, left: base, right: exp}, nil
	}
	return base, nil
}

func (p *parser) parsePrimary() (astNode, error) {
	tok := p.peek()
	switch tok.kind {
	case tokNumber:
		p.next()
		return numNode{val: tok.num}, nil
	case tokLParen:
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		p.next()
		inner, err := p.parseAddSub()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("%w: unclosed '(' from byte %d", ErrInvalidExpression, tok.pos)
		}
		p.next()
		return inner, nil
	case tokIdent:
		p.next()
		if p.peek().kind == tokLParen {
			if err := p.enterDepth(); err != nil {
				return nil, err
			}
			defer p.leaveDepth()
			p.next()
			var args []astNode
			if p.peek().kind != tokRParen {
				for {
					arg, err := p.parseAddSub()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.peek().kind != tokRParen {
				return nil, fmt.Errorf("%w: expected ')' closing call to %s", ErrInvalidExpression, tok.text)
			}
			p.next()
			if err := validateCallArity(tok.text, len(args)); err != nil {
				return nil, err
			}
			return callNode{fn: tok.text, args: args}, nil
		}
		if tok.text == "NaN" || tok.text == "Inf" {
			return nil, fmt.Errorf("%w: non-finite symbol %q", ErrNonFinite, tok.text)
		}
		if tok.text != "pi" && isReservedName(tok.text) {
			return nil, fmt.Errorf("%w: function %q requires argument parentheses", ErrInvalidExpression, tok.text)
		}
		return varNode{name: tok.text}, nil
	default:
		return nil, fmt.Errorf("%w: unexpected token %q at byte %d", ErrInvalidExpression, tok.text, tok.pos)
	}
}

func validateCallArity(fn string, argc int) error {
	switch fn {
	case "pi":
		if argc != 0 {
			return fmt.Errorf("%w: pi() takes 0 arguments, got %d", ErrInvalidExpression, argc)
		}
	case "sin", "cos", "tan", "asin", "acos", "atan", "sqrt", "abs", "deg2rad", "rad2deg":
		if argc != 1 {
			return fmt.Errorf("%w: %s() takes 1 argument, got %d", ErrInvalidExpression, fn, argc)
		}
	case "atan2":
		if argc != 2 {
			return fmt.Errorf("%w: atan2() takes 2 arguments, got %d", ErrInvalidExpression, argc)
		}
	case "min", "max":
		if argc < 2 {
			return fmt.Errorf("%w: %s() takes at least 2 arguments, got %d", ErrInvalidExpression, fn, argc)
		}
	case "clamp":
		if argc != 3 {
			return fmt.Errorf("%w: clamp() takes 3 arguments, got %d", ErrInvalidExpression, argc)
		}
	default:
		return fmt.Errorf("%w: unknown function %q", ErrInvalidExpression, fn)
	}
	return nil
}
