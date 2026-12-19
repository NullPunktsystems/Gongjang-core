package step3d

import (
	"fmt"
	"strings"
	"testing"
)

func makeBenchSTEP3DBoxes(n int) []byte {
	var sb strings.Builder
	sb.WriteString("ISO-10303-21;\nHEADER;\nFILE_SCHEMA(('AUTOMOTIVE_DESIGN'));\nENDSEC;\nDATA;\n")
	id := 1
	var faceIDs []string
	for k := range n {
		dx := float64(k) * 10.0
		p1, p2, p3 := id, id+1, id+2
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('',(%.2f,0.,0.));\n", p1, dx)
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('',(%.2f,5.,0.));\n", p2, dx+5.0)
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('',(%.2f,0.,5.));\n", p3, dx)
		pl, fb, af := id+3, id+4, id+5
		fmt.Fprintf(&sb, "#%d=POLY_LOOP('',(#%d,#%d,#%d));\n", pl, p1, p2, p3)
		fmt.Fprintf(&sb, "#%d=FACE_OUTER_BOUND('',#%d,.T.);\n", fb, pl)
		fmt.Fprintf(&sb, "#%d=ADVANCED_FACE('',(#%d),$,.T.);\n", af, fb)
		faceIDs = append(faceIDs, fmt.Sprintf("#%d", af))
		id += 6
	}
	sh, ms := id, id+1
	fmt.Fprintf(&sb, "#%d=OPEN_SHELL('',(%s));\n", sh, strings.Join(faceIDs, ","))
	fmt.Fprintf(&sb, "#%d=MANIFOLD_SOLID_BREP('bench',#%d);\n", ms, sh)
	sb.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")
	return []byte(sb.String())
}

func TestParseSTEP3DAdversarial(t *testing.T) {
	cases := []string{
		"ISO-10303-21;HEADER;ENDSEC;DATA;#1=CARTESIAN_POINT('a',(1.,2.,3.;ENDSEC;END-ISO-10303-21;",
		"ISO-10303-21;HEADER;ENDSEC;DATA;#1=FOO(" + strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200) + ");ENDSEC;END-ISO-10303-21;",
		"ISO-10303-21;HEADER;ENDSEC;DATA;#1=CARTESIAN_POINT('a',(NaN,Inf,-Inf));ENDSEC;END-ISO-10303-21;",
		"ISO-10303-21;HEADER;ENDSEC;DATA;/* unclosed comment",
		"ISO-10303-21;DATA;#99999999999999999999=CARTESIAN_POINT('',(0.,0.,0.));ENDSEC;",
	}
	for i, raw := range cases {
		// Must never panic on malformed input.
		_, _ = ParseSTEP([]byte(raw))
		_ = i
	}
}

func BenchmarkParseSTEP3D_128Faces(b *testing.B) {
	data := makeBenchSTEP3DBoxes(128)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m, err := ParseSTEP(data)
		if err != nil || len(m.Triangles) != 128 {
			b.Fatalf("ParseSTEP failed: tris=%d err=%v", len(m.Triangles), err)
		}
	}
}
