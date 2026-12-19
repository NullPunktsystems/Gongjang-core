package stepimport

import (
	"fmt"
	"strings"
	"testing"
)

func makeBenchSTEP(nPoints int) []byte {
	var sb strings.Builder
	sb.WriteString("ISO-10303-21;\nHEADER;\nFILE_SCHEMA(('AP214_AUTOMOTIVE_DESIGN'));\nENDSEC;\nDATA;\n")
	for i := 1; i <= nPoints; i++ {
		fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('p%d',(%.3f,%.3f,%.3f));\n", i, i, float64(i), float64(i%17)*2.5, float64(i%7)*1.25)
	}
	sb.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")
	return []byte(sb.String())
}

func TestInspectSTEPBytesAdversarial(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"unclosed_paren", "ISO-10303-21;HEADER;ENDSEC;DATA;#1=CARTESIAN_POINT('a',(1.0,2.0,3.0;ENDSEC;END-ISO-10303-21;"},
		{"deep_nesting", "ISO-10303-21;HEADER;ENDSEC;DATA;#1=FOO(" + strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200) + ");ENDSEC;END-ISO-10303-21;"},
		{"nan_inf_coords", "ISO-10303-21;HEADER;ENDSEC;DATA;#1=CARTESIAN_POINT('a',(NaN,Inf,-Inf));ENDSEC;END-ISO-10303-21;"},
		{"huge_entity_id", "ISO-10303-21;HEADER;ENDSEC;DATA;#99999999999999999999=CARTESIAN_POINT('a',(1.,2.,3.));ENDSEC;END-ISO-10303-21;"},
		{"truncated", "ISO-10303-21;HEADER;DATA;#1=CARTESIAN_POINT("},
		{"unclosed_comment", "ISO-10303-21;HEADER;ENDSEC;DATA;/* never closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Must never panic on malformed input.
			_, _ = InspectSTEPBytes([]byte(tc.raw))
		})
	}
}

func BenchmarkInspectSTEPBytes_512Pts(b *testing.B) {
	data := makeBenchSTEP(512)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sum, err := InspectSTEPBytes(data)
		if err != nil || sum.PointCount != 512 {
			b.Fatalf("InspectSTEPBytes failed: sum=%+v err=%v", sum, err)
		}
	}
}
