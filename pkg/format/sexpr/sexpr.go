package sexpr

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	MaxInputBytes = 32 << 20
	MaxDepth      = 128
	MaxNodes      = 2_000_000
)

// Node represents an S-expression atom or list.
// For list nodes, List is non-nil (empty lists use a non-nil zero-length slice).
// For atom nodes, List is nil.
type Node struct {
	Atom   string
	Quoted bool
	List   []*Node
}

// ParseError reports a syntax or limit violation with 1-based line and column positions.
type ParseError struct {
	Line int
	Col  int
	Msg  string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("sexpr: line %d, col %d: %s", e.Line, e.Col, e.Msg)
}

// Tag returns the unquoted or quoted atom value of the first element of a list node.
// Returns "" if n is nil, not a list, empty, or its first element is a list.
func (n *Node) Tag() string {
	if n == nil || len(n.List) == 0 || n.List[0] == nil || n.List[0].List != nil {
		return ""
	}
	return n.List[0].Atom
}

// Find returns the first direct child list whose Tag matches tag, or nil if not found.
func (n *Node) Find(tag string) *Node {
	if n == nil {
		return nil
	}
	for _, child := range n.List {
		if child != nil && child.Tag() == tag {
			return child
		}
	}
	return nil
}

// FindAll returns all direct child lists whose Tag matches tag.
func (n *Node) FindAll(tag string) []*Node {
	if n == nil {
		return nil
	}
	var matches []*Node
	for _, child := range n.List {
		if child != nil && child.Tag() == tag {
			matches = append(matches, child)
		}
	}
	return matches
}

// StringAt returns the atom string at index i in n.List.
func (n *Node) StringAt(i int) (string, bool) {
	if n == nil || i < 0 || i >= len(n.List) || n.List[i] == nil || n.List[i].List != nil {
		return "", false
	}
	return n.List[i].Atom, true
}

// FloatAt parses the atom at index i in n.List as a float64.
func (n *Node) FloatAt(i int) (float64, bool) {
	s, ok := n.StringAt(i)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// IntAt parses the atom at index i in n.List as an int.
func (n *Node) IntAt(i int) (int, bool) {
	s, ok := n.StringAt(i)
	if !ok {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return v, true
}

// Parse parses a single S-expression from data.
func Parse(data []byte) (*Node, error) {
	if len(data) > MaxInputBytes {
		return nil, &ParseError{
			Line: 1,
			Col:  1,
			Msg:  fmt.Sprintf("input size %d exceeds limit %d", len(data), MaxInputBytes),
		}
	}
	p := parser{data: data, line: 1, col: 1}
	p.skipWS()
	if p.eof() {
		return nil, p.err("unexpected EOF")
	}
	node, err := p.parseNode()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if !p.eof() {
		return nil, p.err("unexpected trailing token")
	}
	return node, nil
}

// ParseAll parses zero or more top-level S-expressions from data.
func ParseAll(data []byte) ([]*Node, error) {
	if len(data) > MaxInputBytes {
		return nil, &ParseError{
			Line: 1,
			Col:  1,
			Msg:  fmt.Sprintf("input size %d exceeds limit %d", len(data), MaxInputBytes),
		}
	}
	p := parser{data: data, line: 1, col: 1}
	var roots []*Node
	for {
		p.skipWS()
		if p.eof() {
			break
		}
		node, err := p.parseNode()
		if err != nil {
			return nil, err
		}
		roots = append(roots, node)
	}
	return roots, nil
}

type parser struct {
	data  []byte
	pos   int
	line  int
	col   int
	nodes int
	depth int
}

func (p *parser) eof() bool {
	return p.pos >= len(p.data)
}

func (p *parser) err(msg string) error {
	return &ParseError{Line: p.line, Col: p.col, Msg: msg}
}

func (p *parser) errAt(line, col int, msg string) error {
	return &ParseError{Line: line, Col: col, Msg: msg}
}

func (p *parser) advance() byte {
	b := p.data[p.pos]
	p.pos++
	if b == '\n' {
		p.line++
		p.col = 1
	} else {
		p.col++
	}
	return b
}

func isWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isDelim(b byte) bool {
	return isWS(b) || b == '(' || b == ')' || b == '"'
}

func (p *parser) skipWS() {
	for p.pos < len(p.data) && isWS(p.data[p.pos]) {
		p.advance()
	}
}

func (p *parser) incNodes() error {
	p.nodes++
	if p.nodes > MaxNodes {
		return p.err(fmt.Sprintf("node count exceeds limit %d", MaxNodes))
	}
	return nil
}

func (p *parser) parseNode() (*Node, error) {
	if p.eof() {
		return nil, p.err("unexpected EOF")
	}
	switch p.data[p.pos] {
	case '(':
		return p.parseList()
	case ')':
		return nil, p.err("unexpected ')'")
	case '"':
		return p.parseQuoted()
	default:
		return p.parseAtom()
	}
}

func (p *parser) parseList() (*Node, error) {
	if err := p.incNodes(); err != nil {
		return nil, err
	}
	p.depth++
	if p.depth > MaxDepth {
		return nil, p.err(fmt.Sprintf("nesting depth exceeds limit %d", MaxDepth))
	}
	openLine, openCol := p.line, p.col
	p.advance() // consume '('

	list := []*Node{}
	for {
		p.skipWS()
		if p.eof() {
			return nil, p.errAt(openLine, openCol, "unmatched '('")
		}
		if p.data[p.pos] == ')' {
			p.advance() // consume ')'
			p.depth--
			return &Node{List: list}, nil
		}
		child, err := p.parseNode()
		if err != nil {
			return nil, err
		}
		list = append(list, child)
	}
}

func (p *parser) parseQuoted() (*Node, error) {
	if err := p.incNodes(); err != nil {
		return nil, err
	}
	startLine, startCol := p.line, p.col
	p.advance() // consume opening '"'

	contentStart := p.pos
	var buf []byte
	for {
		if p.eof() {
			return nil, p.errAt(startLine, startCol, "unterminated quoted string")
		}
		b := p.advance()
		if b == '"' {
			if buf == nil {
				return &Node{Atom: string(p.data[contentStart : p.pos-1]), Quoted: true}, nil
			}
			return &Node{Atom: string(buf), Quoted: true}, nil
		}
		if b == '\\' {
			if buf == nil {
				buf = make([]byte, 0, p.pos-contentStart)
				buf = append(buf, p.data[contentStart:p.pos-1]...)
			}
			if p.eof() {
				return nil, p.errAt(startLine, startCol, "unterminated escape sequence")
			}
			esc := p.advance()
			switch esc {
			case '"', '\\':
				buf = append(buf, esc)
			case 'n':
				buf = append(buf, '\n')
			case 't':
				buf = append(buf, '\t')
			case 'r':
				buf = append(buf, '\r')
			default:
				return nil, p.err(fmt.Sprintf("invalid escape sequence '\\%c'", esc))
			}
			continue
		}
		if buf != nil {
			buf = append(buf, b)
		}
	}
}

func (p *parser) parseAtom() (*Node, error) {
	if err := p.incNodes(); err != nil {
		return nil, err
	}
	start := p.pos
	for p.pos < len(p.data) && !isDelim(p.data[p.pos]) {
		p.advance()
	}
	return &Node{Atom: string(p.data[start:p.pos])}, nil
}

// Format returns a deterministic, indented pretty-printed S-expression.
func Format(n *Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	formatPretty(&b, n, 0)
	return b.String()
}

// FormatCompact returns a deterministic single-line S-expression with minimal whitespace.
func FormatCompact(n *Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	formatCompact(&b, n)
	return b.String()
}

func formatCompact(b *strings.Builder, n *Node) {
	if n == nil {
		return
	}
	if n.List == nil {
		writeAtom(b, n)
		return
	}
	b.WriteByte('(')
	for i, child := range n.List {
		if i > 0 {
			b.WriteByte(' ')
		}
		formatCompact(b, child)
	}
	b.WriteByte(')')
}

func hasChildList(n *Node) bool {
	for _, child := range n.List {
		if child != nil && child.List != nil {
			return true
		}
	}
	return false
}

func writeIndent(b *strings.Builder, depth int) {
	for range depth {
		b.WriteString("  ")
	}
}

func formatPretty(b *strings.Builder, n *Node, depth int) {
	if n == nil {
		return
	}
	if n.List == nil {
		writeAtom(b, n)
		return
	}
	if len(n.List) == 0 {
		b.WriteString("()")
		return
	}
	if !hasChildList(n) {
		formatCompact(b, n)
		return
	}

	b.WriteByte('(')
	seenList := false
	for i, child := range n.List {
		if child != nil && child.List != nil {
			seenList = true
		}
		if !seenList {
			if i > 0 {
				b.WriteByte(' ')
			}
			formatPretty(b, child, depth)
			continue
		}
		b.WriteByte('\n')
		writeIndent(b, depth+1)
		formatPretty(b, child, depth+1)
	}
	b.WriteByte('\n')
	writeIndent(b, depth)
	b.WriteByte(')')
}

func needsQuote(s string) bool {
	if s == "" {
		return true
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '(', ')', '"', '\\':
			return true
		}
	}
	return false
}

func writeAtom(b *strings.Builder, n *Node) {
	if n.Quoted || needsQuote(n.Atom) {
		b.WriteByte('"')
		for i := 0; i < len(n.Atom); i++ {
			switch n.Atom[i] {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\n':
				b.WriteString(`\n`)
			case '\t':
				b.WriteString(`\t`)
			case '\r':
				b.WriteString(`\r`)
			default:
				b.WriteByte(n.Atom[i])
			}
		}
		b.WriteByte('"')
		return
	}
	b.WriteString(n.Atom)
}
