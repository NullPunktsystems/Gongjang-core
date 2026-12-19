// Package script implements a sandboxed, deterministic, zero-network,
// zero-filesystem-escape batch macro language and parametric sweep parser.
package script

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const (
	MaxDefaultScriptBytes  = 256 << 10
	MaxDefaultSteps        = 10000
	MaxDefaultSweepPoints  = 2500
	MaxDefaultNestingDepth = 8
	MaxExprNestingDepth    = 64
)

var (
	ErrStepBudgetExceeded  = errors.New("script: instruction step budget exceeded")
	ErrSweepBudgetExceeded = errors.New("script: sweep point budget exceeded")
	ErrNestingDepth        = errors.New("script: maximum sweep nesting depth exceeded")
	ErrAssertionFailed     = errors.New("script: assertion failed")
)

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokNewline
	tokIdent
	tokNumber
	tokAssign // =
	tokLParen // (
	tokRParen // )
	tokLBrace // {
	tokRBrace // }
	tokComma  // ,
	tokPlus   // +
	tokMinus  // -
	tokStar   // *
	tokSlash  // /
	tokLT     // <
	tokLE     // <=
	tokGT     // >
	tokGE     // >=
	tokEQ     // ==
	tokNE     // !=
)

type token struct {
	kind tokenKind
	text string
	num  float64
	line int
}

func tokenize(src string) ([]token, error) {
	var toks []token
	line := 1
	i := 0
	n := len(src)

	for i < n {
		c := src[i]
		if c == '\r' {
			i++
			continue
		}
		if c == '\n' || c == ';' {
			toks = append(toks, token{kind: tokNewline, text: string(c), line: line})
			if c == '\n' {
				line++
			}
			i++
			continue
		}
		if c == ' ' || c == '\t' {
			i++
			continue
		}
		if c == '#' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		switch c {
		case '(':
			toks = append(toks, token{kind: tokLParen, text: "(", line: line})
			i++
			continue
		case ')':
			toks = append(toks, token{kind: tokRParen, text: ")", line: line})
			i++
			continue
		case '{':
			toks = append(toks, token{kind: tokLBrace, text: "{", line: line})
			i++
			continue
		case '}':
			toks = append(toks, token{kind: tokRBrace, text: "}", line: line})
			i++
			continue
		case ',':
			toks = append(toks, token{kind: tokComma, text: ",", line: line})
			i++
			continue
		case '+':
			toks = append(toks, token{kind: tokPlus, text: "+", line: line})
			i++
			continue
		case '-':
			toks = append(toks, token{kind: tokMinus, text: "-", line: line})
			i++
			continue
		case '*':
			toks = append(toks, token{kind: tokStar, text: "*", line: line})
			i++
			continue
		case '/':
			toks = append(toks, token{kind: tokSlash, text: "/", line: line})
			i++
			continue
		case '=':
			if i+1 < n && src[i+1] == '=' {
				toks = append(toks, token{kind: tokEQ, text: "==", line: line})
				i += 2
			} else {
				toks = append(toks, token{kind: tokAssign, text: "=", line: line})
				i++
			}
			continue
		case '!':
			if i+1 < n && src[i+1] == '=' {
				toks = append(toks, token{kind: tokNE, text: "!=", line: line})
				i += 2
				continue
			}
			return nil, fmt.Errorf("script line %d: unexpected '!'", line)
		case '<':
			if i+1 < n && src[i+1] == '=' {
				toks = append(toks, token{kind: tokLE, text: "<=", line: line})
				i += 2
			} else {
				toks = append(toks, token{kind: tokLT, text: "<", line: line})
				i++
			}
			continue
		case '>':
			if i+1 < n && src[i+1] == '=' {
				toks = append(toks, token{kind: tokGE, text: ">=", line: line})
				i += 2
			} else {
				toks = append(toks, token{kind: tokGT, text: ">", line: line})
				i++
			}
			continue
		}

		// Number literal (e.g. 12, 0.65, .5, 1.2e-3)
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			hasDot := false
			for i < n && ((src[i] >= '0' && src[i] <= '9') || (!hasDot && src[i] == '.')) {
				if src[i] == '.' {
					hasDot = true
				}
				i++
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
					return nil, fmt.Errorf("script line %d: malformed exponent in %q", line, src[start:i])
				}
			}
			lit := src[start:i]
			val, err := strconv.ParseFloat(lit, 64)
			if err != nil {
				return nil, fmt.Errorf("script line %d: invalid number %q: %w", line, lit, err)
			}
			toks = append(toks, token{kind: tokNumber, text: lit, num: val, line: line})
			continue
		}

		// Dotted identifier (e.g. part.0.section.1.span_y, metric.ratio, set, sweep)
		if isIdentStart(rune(c)) {
			start := i
			for i < n && isIdentPart(rune(src[i])) {
				i++
			}
			ident := strings.TrimSuffix(src[start:i], ".")
			if ident == "" || strings.Contains(ident, "..") {
				return nil, fmt.Errorf("script line %d: invalid identifier %q", line, src[start:i])
			}
			toks = append(toks, token{kind: tokIdent, text: ident, line: line})
			continue
		}

		return nil, fmt.Errorf("script line %d: unexpected character %q", line, c)
	}

	toks = append(toks, token{kind: tokEOF, line: line})
	return toks, nil
}

func isIdentStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isIdentPart(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.'
}

// AST nodes

// Stmt is a parsed statement node in a batch macro Program.
type Stmt interface {
	StmtLine() int
}

// SetStmt assigns an expression value to a named parameter.
type SetStmt struct {
	Line  int
	Param string
	Val   Expr
}

func (s *SetStmt) StmtLine() int { return s.Line }

// SweepStmt iterates Param from Start to End by Step, executing Body at each point.
type SweepStmt struct {
	Line  int
	Param string
	Start Expr
	End   Expr
	Step  Expr
	Body  []Stmt
}

func (s *SweepStmt) StmtLine() int { return s.Line }

// NamedArg is a key=value argument passed to a RunStmt solver call.
type NamedArg struct {
	Name string
	Val  Expr
}

// RunStmt invokes a named solver with optional named arguments.
type RunStmt struct {
	Line   int
	Solver string
	Args   []NamedArg
}

func (s *RunStmt) StmtLine() int { return s.Line }

// AssertStmt checks a comparison between Left and Right expressions.
type AssertStmt struct {
	Line  int
	Left  Expr
	Op    string
	Right Expr
	Raw   string
}

func (s *AssertStmt) StmtLine() int { return s.Line }

// RecordStmt captures a row in the sweep output table.
type RecordStmt struct {
	Line int
}

func (s *RecordStmt) StmtLine() int { return s.Line }

// Expr is a parsed scalar expression node.
type Expr interface {
	ExprStr() string
}

// NumExpr is a numeric literal expression.
type NumExpr struct {
	Val float64
	Raw string
}

func (e *NumExpr) ExprStr() string { return e.Raw }

// IdentExpr references a parameter or metric identifier.
type IdentExpr struct {
	Name string
}

func (e *IdentExpr) ExprStr() string { return e.Name }

// UnaryExpr applies unary + or - to Sub.
type UnaryExpr struct {
	Op  string
	Sub Expr
}

func (e *UnaryExpr) ExprStr() string { return e.Op + e.Sub.ExprStr() }

// BinaryExpr applies +, -, *, or / to Left and Right.
type BinaryExpr struct {
	Op    string
	Left  Expr
	Right Expr
}

func (e *BinaryExpr) ExprStr() string {
	return "(" + e.Left.ExprStr() + " " + e.Op + " " + e.Right.ExprStr() + ")"
}

// CallExpr invokes a built-in scalar function Fn with Args.
type CallExpr struct {
	Fn   string
	Args []Expr
}

func (e *CallExpr) ExprStr() string {
	parts := make([]string, len(e.Args))
	for i, a := range e.Args {
		parts[i] = a.ExprStr()
	}
	return e.Fn + "(" + strings.Join(parts, ", ") + ")"
}

// Program holds a parsed batch macro AST ready for deterministic execution.
type Program struct {
	Stmts []Stmt
}

// Parse compiles a batch macro script into an immutable AST Program.
func Parse(src string) (*Program, error) {
	if len(src) > MaxDefaultScriptBytes {
		return nil, fmt.Errorf("script: source length %d exceeds %d byte cap", len(src), MaxDefaultScriptBytes)
	}
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	stmts, err := p.parseBlock(false, 0)
	if err != nil {
		return nil, err
	}
	return &Program{Stmts: stmts}, nil
}

type parser struct {
	toks      []token
	pos       int
	exprDepth int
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

func (p *parser) skipNewlines() {
	for p.peek().kind == tokNewline {
		p.next()
	}
}

func (p *parser) expectIdent(want string) (token, error) {
	t := p.next()
	if t.kind != tokIdent || (want != "" && t.text != want) {
		if want != "" {
			return t, fmt.Errorf("script line %d: expected %q, got %q", t.line, want, t.text)
		}
		return t, fmt.Errorf("script line %d: expected identifier, got %q", t.line, t.text)
	}
	return t, nil
}

func (p *parser) expect(k tokenKind, desc string) (token, error) {
	t := p.next()
	if t.kind != k {
		return t, fmt.Errorf("script line %d: expected %s, got %q", t.line, desc, t.text)
	}
	return t, nil
}

func (p *parser) parseBlock(untilRBrace bool, depth int) ([]Stmt, error) {
	if depth > MaxDefaultNestingDepth {
		return nil, ErrNestingDepth
	}
	var stmts []Stmt
	for {
		p.skipNewlines()
		t := p.peek()
		if t.kind == tokEOF {
			if untilRBrace {
				return nil, fmt.Errorf("script line %d: unclosed '{' block", t.line)
			}
			break
		}
		if t.kind == tokRBrace {
			if !untilRBrace {
				return nil, fmt.Errorf("script line %d: unexpected '}'", t.line)
			}
			p.next()
			break
		}
		st, err := p.parseStmt(depth)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, st)
	}
	return stmts, nil
}

func (p *parser) parseStmt(depth int) (Stmt, error) {
	kw := p.next()
	if kw.kind != tokIdent {
		return nil, fmt.Errorf("script line %d: expected statement keyword, got %q", kw.line, kw.text)
	}
	switch kw.text {
	case "set":
		paramTok, err := p.expectIdent("")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokAssign, "'='"); err != nil {
			return nil, err
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &SetStmt{Line: kw.line, Param: paramTok.text, Val: val}, nil

	case "sweep":
		if depth+1 > MaxDefaultNestingDepth {
			return nil, ErrNestingDepth
		}
		paramTok, err := p.expectIdent("")
		if err != nil {
			return nil, err
		}
		if _, err := p.expectIdent("from"); err != nil {
			return nil, err
		}
		startE, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expectIdent("to"); err != nil {
			return nil, err
		}
		endE, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expectIdent("step"); err != nil {
			return nil, err
		}
		stepE, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.skipNewlines()
		if _, err := p.expect(tokLBrace, "'{'"); err != nil {
			return nil, err
		}
		body, err := p.parseBlock(true, depth+1)
		if err != nil {
			return nil, err
		}
		return &SweepStmt{
			Line:  kw.line,
			Param: paramTok.text,
			Start: startE,
			End:   endE,
			Step:  stepE,
			Body:  body,
		}, nil

	case "run":
		solverTok, err := p.expectIdent("")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokLParen, "'('"); err != nil {
			return nil, err
		}
		var args []NamedArg
		if p.peek().kind != tokRParen {
			for {
				argName, err := p.expectIdent("")
				if err != nil {
					return nil, err
				}
				if _, err := p.expect(tokAssign, "'='"); err != nil {
					return nil, err
				}
				val, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				args = append(args, NamedArg{Name: argName.text, Val: val})
				if p.peek().kind == tokComma {
					p.next()
					continue
				}
				break
			}
		}
		if _, err := p.expect(tokRParen, "')'"); err != nil {
			return nil, err
		}
		return &RunStmt{Line: kw.line, Solver: solverTok.text, Args: args}, nil

	case "assert":
		left, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		opTok := p.next()
		switch opTok.kind {
		case tokLT, tokLE, tokGT, tokGE, tokEQ, tokNE:
		default:
			return nil, fmt.Errorf("script line %d: expected comparison operator (<, <=, >, >=, ==, !=), got %q", opTok.line, opTok.text)
		}
		right, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &AssertStmt{
			Line:  kw.line,
			Left:  left,
			Op:    opTok.text,
			Right: right,
			Raw:   fmt.Sprintf("%s %s %s", left.ExprStr(), opTok.text, right.ExprStr()),
		}, nil

	case "record":
		return &RecordStmt{Line: kw.line}, nil

	default:
		return nil, fmt.Errorf("script line %d: unknown statement %q", kw.line, kw.text)
	}
}

func (p *parser) parseExpr() (Expr, error) {
	return p.parseAddSub()
}

func (p *parser) parseAddSub() (Expr, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokPlus && t.kind != tokMinus {
			break
		}
		p.next()
		right, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: t.text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseMulDiv() (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokStar && t.kind != tokSlash {
			break
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: t.text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseUnary() (Expr, error) {
	t := p.peek()
	if t.kind == tokPlus || t.kind == tokMinus {
		p.exprDepth++
		if p.exprDepth > MaxExprNestingDepth {
			p.exprDepth--
			return nil, fmt.Errorf("script line %d: expression nesting depth exceeds %d", t.line, MaxExprNestingDepth)
		}
		defer func() { p.exprDepth-- }()
		p.next()
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: t.text, Sub: sub}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (Expr, error) {
	t := p.next()
	switch t.kind {
	case tokNumber:
		return &NumExpr{Val: t.num, Raw: t.text}, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.exprDepth++
			if p.exprDepth > MaxExprNestingDepth {
				p.exprDepth--
				return nil, fmt.Errorf("script line %d: expression nesting depth exceeds %d", t.line, MaxExprNestingDepth)
			}
			defer func() { p.exprDepth-- }()
			p.next()
			var args []Expr
			if p.peek().kind != tokRParen {
				for {
					a, err := p.parseExpr()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if _, err := p.expect(tokRParen, "')'"); err != nil {
				return nil, err
			}
			return &CallExpr{Fn: t.text, Args: args}, nil
		}
		return &IdentExpr{Name: t.text}, nil
	case tokLParen:
		p.exprDepth++
		if p.exprDepth > MaxExprNestingDepth {
			p.exprDepth--
			return nil, fmt.Errorf("script line %d: expression nesting depth exceeds %d", t.line, MaxExprNestingDepth)
		}
		defer func() { p.exprDepth-- }()
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokRParen, "')'"); err != nil {
			return nil, err
		}
		return inner, nil
	default:
		return nil, fmt.Errorf("script line %d: expected expression, got %q", t.line, t.text)
	}
}
