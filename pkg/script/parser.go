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

type stmt interface {
	stmtLine() int
}

type setStmt struct {
	line  int
	param string
	val   expr
}

func (s *setStmt) stmtLine() int { return s.line }

type sweepStmt struct {
	line  int
	param string
	start expr
	end   expr
	step  expr
	body  []stmt
}

func (s *sweepStmt) stmtLine() int { return s.line }

type namedArg struct {
	name string
	val  expr
}

type runStmt struct {
	line   int
	solver string
	args   []namedArg
}

func (s *runStmt) stmtLine() int { return s.line }

type assertStmt struct {
	line  int
	left  expr
	op    string
	right expr
	raw   string
}

func (s *assertStmt) stmtLine() int { return s.line }

type recordStmt struct {
	line int
}

func (s *recordStmt) stmtLine() int { return s.line }

type expr interface {
	exprStr() string
}

type numExpr struct {
	val float64
	raw string
}

func (e *numExpr) exprStr() string { return e.raw }

type identExpr struct {
	name string
}

func (e *identExpr) exprStr() string { return e.name }

type unaryExpr struct {
	op  string
	sub expr
}

func (e *unaryExpr) exprStr() string { return e.op + e.sub.exprStr() }

type binaryExpr struct {
	op    string
	left  expr
	right expr
}

func (e *binaryExpr) exprStr() string {
	return "(" + e.left.exprStr() + " " + e.op + " " + e.right.exprStr() + ")"
}

type callExpr struct {
	fn   string
	args []expr
}

func (e *callExpr) exprStr() string {
	parts := make([]string, len(e.args))
	for i, a := range e.args {
		parts[i] = a.exprStr()
	}
	return e.fn + "(" + strings.Join(parts, ", ") + ")"
}

// Program holds a parsed batch macro AST ready for deterministic execution.
type Program struct {
	stmts []stmt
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
	return &Program{stmts: stmts}, nil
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

func (p *parser) parseBlock(untilRBrace bool, depth int) ([]stmt, error) {
	if depth > MaxDefaultNestingDepth {
		return nil, ErrNestingDepth
	}
	var stmts []stmt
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

func (p *parser) parseStmt(depth int) (stmt, error) {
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
		return &setStmt{line: kw.line, param: paramTok.text, val: val}, nil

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
		return &sweepStmt{
			line:  kw.line,
			param: paramTok.text,
			start: startE,
			end:   endE,
			step:  stepE,
			body:  body,
		}, nil

	case "run":
		solverTok, err := p.expectIdent("")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokLParen, "'('"); err != nil {
			return nil, err
		}
		var args []namedArg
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
				args = append(args, namedArg{name: argName.text, val: val})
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
		return &runStmt{line: kw.line, solver: solverTok.text, args: args}, nil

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
		return &assertStmt{
			line:  kw.line,
			left:  left,
			op:    opTok.text,
			right: right,
			raw:   fmt.Sprintf("%s %s %s", left.exprStr(), opTok.text, right.exprStr()),
		}, nil

	case "record":
		return &recordStmt{line: kw.line}, nil

	default:
		return nil, fmt.Errorf("script line %d: unknown statement %q", kw.line, kw.text)
	}
}

func (p *parser) parseExpr() (expr, error) {
	return p.parseAddSub()
}

func (p *parser) parseAddSub() (expr, error) {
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
		left = &binaryExpr{op: t.text, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseMulDiv() (expr, error) {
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
		left = &binaryExpr{op: t.text, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseUnary() (expr, error) {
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
		return &unaryExpr{op: t.text, sub: sub}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (expr, error) {
	t := p.next()
	switch t.kind {
	case tokNumber:
		return &numExpr{val: t.num, raw: t.text}, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.exprDepth++
			if p.exprDepth > MaxExprNestingDepth {
				p.exprDepth--
				return nil, fmt.Errorf("script line %d: expression nesting depth exceeds %d", t.line, MaxExprNestingDepth)
			}
			defer func() { p.exprDepth-- }()
			p.next()
			var args []expr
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
			return &callExpr{fn: t.text, args: args}, nil
		}
		return &identExpr{name: t.text}, nil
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
