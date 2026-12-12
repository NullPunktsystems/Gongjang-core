package sexpr

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const sampleKiCadPCB = `(kicad_pcb
  (version 20240108)
  (generator "pcbnew")
  (general
    (thickness 1.6)
  )
  (layers
    (0 "F.Cu" signal)
    (31 "B.Cu" signal)
    (44 "Edge.Cuts" user)
  )
  (net 0 "")
  (net 1 "GND")
  (net 2 "+3V3")
  (footprint "Resistor_SMD:R_0603_1608Metric"
    (layer "F.Cu")
    (at 10.5 20.25 90)
    (property "Reference" "R1"
      (at 0 -1.43 90)
      (layer "F.SilkS")
    )
    (property "Value" "10k \"1%\""
      (at 0 1.43 90)
      (layer "F.Fab")
    )
    (pad "1" smd roundrect
      (at -0.825 0 90)
      (size 0.8 0.95)
      (layers "F.Cu" "F.Paste" "F.Mask")
      (net 1 "GND")
    )
    (pad "2" smd roundrect
      (at 0.825 0 90)
      (size 0.8 0.95)
      (layers "F.Cu" "F.Paste" "F.Mask")
      (net 2 "+3V3")
    )
  )
)
`

const sampleKiCadSym = `(kicad_symbol_lib
  (version 20231120)
  (symbol "R"
    (pin passive line
      (at 0 3.81 270)
      (length 1.27)
      (name "~" (effects (font (size 1.27 1.27))))
      (number "1" (effects (font (size 1.27 1.27))))
    )
    (pin passive line
      (at 0 -3.81 90)
      (length 1.27)
      (name "~" (effects (font (size 1.27 1.27))))
      (number "2" (effects (font (size 1.27 1.27))))
    )
  )
)
`

func TestParseAndAccessors(t *testing.T) {
	root, err := Parse([]byte(sampleKiCadPCB))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := root.Tag(); got != "kicad_pcb" {
		t.Fatalf("root.Tag() = %q, want %q", got, "kicad_pcb")
	}

	ver := root.Find("version")
	if ver == nil {
		t.Fatal("missing version node")
	}
	if got, ok := ver.IntAt(1); !ok || got != 20240108 {
		t.Fatalf("version.IntAt(1) = (%d, %v), want (20240108, true)", got, ok)
	}

	gen := root.Find("generator")
	if got, ok := gen.StringAt(1); !ok || got != "pcbnew" {
		t.Fatalf("generator.StringAt(1) = (%q, %v), want (%q, true)", got, ok, "pcbnew")
	}

	nets := root.FindAll("net")
	if len(nets) != 3 {
		t.Fatalf("len(FindAll(net)) = %d, want 3", len(nets))
	}
	if id, ok := nets[2].IntAt(1); !ok || id != 2 {
		t.Fatalf("nets[2].IntAt(1) = (%d, %v), want (2, true)", id, ok)
	}
	if name, ok := nets[2].StringAt(2); !ok || name != "+3V3" {
		t.Fatalf("nets[2].StringAt(2) = (%q, %v), want (%q, true)", name, ok, "+3V3")
	}

	fp := root.Find("footprint")
	if fp == nil {
		t.Fatal("missing footprint node")
	}
	at := fp.Find("at")
	if x, ok := at.FloatAt(1); !ok || x != 10.5 {
		t.Fatalf("at.FloatAt(1) = (%v, %v), want (10.5, true)", x, ok)
	}
	if y, ok := at.FloatAt(2); !ok || y != 20.25 {
		t.Fatalf("at.FloatAt(2) = (%v, %v), want (20.25, true)", y, ok)
	}
	if rot, ok := at.IntAt(3); !ok || rot != 90 {
		t.Fatalf("at.IntAt(3) = (%v, %v), want (90, true)", rot, ok)
	}

	if pads := fp.FindAll("pad"); len(pads) != 2 {
		t.Fatalf("len(FindAll(pad)) = %d, want 2", len(pads))
	}
	if _, ok := at.StringAt(-1); ok {
		t.Fatal("expected StringAt(-1) to fail")
	}
	if _, ok := at.StringAt(99); ok {
		t.Fatal("expected StringAt(99) to fail")
	}
	if _, ok := fp.StringAt(2); ok {
		t.Fatal("expected StringAt on list element to fail")
	}
	if _, ok := at.FloatAt(0); ok {
		t.Fatal("expected FloatAt on non-numeric atom to fail")
	}
	if _, ok := at.IntAt(1); ok {
		t.Fatal("expected IntAt on float atom to fail")
	}
}

func TestNilNodeAccessors(t *testing.T) {
	var n *Node
	if n.Tag() != "" {
		t.Fatal("nil Tag() must be empty")
	}
	if n.Find("a") != nil {
		t.Fatal("nil Find() must be nil")
	}
	if n.FindAll("a") != nil {
		t.Fatal("nil FindAll() must be nil")
	}
	if _, ok := n.StringAt(0); ok {
		t.Fatal("nil StringAt() must be false")
	}
	if _, ok := n.FloatAt(0); ok {
		t.Fatal("nil FloatAt() must be false")
	}
	if _, ok := n.IntAt(0); ok {
		t.Fatal("nil IntAt() must be false")
	}
	if Format(nil) != "" || FormatCompact(nil) != "" {
		t.Fatal("Format(nil) and FormatCompact(nil) must be empty")
	}
}

func TestEscapedStrings(t *testing.T) {
	input := `(note "line1\nline2\t\"quoted\"\\slash\rend")`
	node, err := Parse([]byte(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	want := "line1\nline2\t\"quoted\"\\slash\rend"
	got, ok := node.StringAt(1)
	if !ok || got != want {
		t.Fatalf("got %q (ok=%v), want %q", got, ok, want)
	}
	if !node.List[1].Quoted {
		t.Fatal("expected Quoted to be true")
	}

	formatted := FormatCompact(node)
	if formatted != input {
		t.Fatalf("FormatCompact = %q, want %q", formatted, input)
	}
}

func TestRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{name: "kicad_pcb", src: sampleKiCadPCB},
		{name: "kicad_sym", src: sampleKiCadSym},
		{name: "empty_list", src: `()`},
		{name: "nested_empty", src: `(a () (b "") ())`},
		{name: "hash_atom", src: `(ref #PWR01)`},
		{name: "list_headed_list", src: `((a 1) (b 2))`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n1, err := Parse([]byte(tc.src))
			if err != nil {
				t.Fatalf("initial Parse failed: %v", err)
			}

			pretty := Format(n1)
			n2, err := Parse([]byte(pretty))
			if err != nil {
				t.Fatalf("Parse(Format) failed: %v\npretty:\n%s", err, pretty)
			}
			if !reflect.DeepEqual(n1, n2) {
				t.Fatalf("pretty round-trip mismatch:\npretty:\n%s", pretty)
			}

			compact := FormatCompact(n1)
			n3, err := Parse([]byte(compact))
			if err != nil {
				t.Fatalf("Parse(FormatCompact) failed: %v\ncompact: %s", err, compact)
			}
			if !reflect.DeepEqual(n1, n3) {
				t.Fatalf("compact round-trip mismatch:\ncompact: %s", compact)
			}
		})
	}
}

func TestParseAll(t *testing.T) {
	input := "(a 1)\n(b 2)\n  \"hello\"  \natom\n"
	roots, err := ParseAll([]byte(input))
	if err != nil {
		t.Fatalf("ParseAll failed: %v", err)
	}
	if len(roots) != 4 {
		t.Fatalf("len(roots) = %d, want 4", len(roots))
	}
	if roots[0].Tag() != "a" || roots[1].Tag() != "b" {
		t.Fatalf("unexpected tags: %q, %q", roots[0].Tag(), roots[1].Tag())
	}
	if roots[2].Atom != "hello" || !roots[2].Quoted {
		t.Fatalf("unexpected third node: %+v", roots[2])
	}
	if roots[3].Atom != "atom" || roots[3].Quoted {
		t.Fatalf("unexpected fourth node: %+v", roots[3])
	}

	empty, err := ParseAll([]byte("  \n\t  "))
	if err != nil {
		t.Fatalf("ParseAll(whitespace) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("len(empty) = %d, want 0", len(empty))
	}
}

func TestHostileInputs(t *testing.T) {
	cases := []struct {
		name     string
		input    []byte
		wantLine int
		wantCol  int
	}{
		{name: "empty", input: []byte("   "), wantLine: 1, wantCol: 4},
		{name: "unterminated_string", input: []byte("(a\n  \"unterminated)"), wantLine: 2, wantCol: 3},
		{name: "unterminated_escape", input: []byte(`"abc\`), wantLine: 1, wantCol: 1},
		{name: "invalid_escape", input: []byte(`"abc\q"`), wantLine: 1, wantCol: 7},
		{name: "unmatched_open", input: []byte("(a\n  (b 1)"), wantLine: 1, wantCol: 1},
		{name: "unexpected_close", input: []byte(")"), wantLine: 1, wantCol: 1},
		{name: "trailing_token", input: []byte("(a 1) (b 2)"), wantLine: 1, wantCol: 7},
		{name: "depth_overflow", input: bytes.Repeat([]byte("("), MaxDepth+1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.input)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("expected *ParseError, got %T: %v", err, err)
			}
			if tc.wantLine > 0 && (pe.Line != tc.wantLine || pe.Col != tc.wantCol) {
				t.Fatalf("error pos = (%d, %d), want (%d, %d); err=%v", pe.Line, pe.Col, tc.wantLine, tc.wantCol, err)
			}
		})
	}

	t.Run("oversized_input", func(t *testing.T) {
		big := make([]byte, MaxInputBytes+1)
		if _, err := Parse(big); err == nil {
			t.Fatal("expected error for oversized Parse input")
		}
		if _, err := ParseAll(big); err == nil {
			t.Fatal("expected error for oversized ParseAll input")
		}
	})
}

func buildBenchPCB(footprints int) []byte {
	var b strings.Builder
	b.WriteString("(kicad_pcb\n  (version 20240108)\n  (generator \"pcbnew\")\n")
	for i := range footprints {
		fmt.Fprintf(&b, `  (footprint "Resistor_SMD:R_0603_1608Metric"
    (layer "F.Cu")
    (at %.2f %.2f 0)
    (property "Reference" "R%d" (at 0 -1.43 0) (layer "F.SilkS"))
    (property "Value" "10k" (at 0 1.43 0) (layer "F.Fab"))
    (pad "1" smd roundrect (at -0.825 0) (size 0.8 0.95) (layers "F.Cu" "F.Paste" "F.Mask") (net 1 "GND"))
    (pad "2" smd roundrect (at 0.825 0) (size 0.8 0.95) (layers "F.Cu" "F.Paste" "F.Mask") (net 2 "+3V3"))
  )
`, float64(i%16)*4.0, float64(i/16)*4.0, i+1)
	}
	b.WriteString(")\n")
	return []byte(b.String())
}

func BenchmarkSExprParse(b *testing.B) {
	data := buildBenchPCB(24)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSExprFormat(b *testing.B) {
	data := buildBenchPCB(24)
	root, err := Parse(data)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if out := Format(root); len(out) == 0 {
			b.Fatal("empty format output")
		}
	}
}
