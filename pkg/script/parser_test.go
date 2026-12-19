package script

import (
	"strings"
	"sync"
	"testing"
)

const sampleMacroScript = `
# Parametric sweep macro
set param.span = 12.5
set param.taper = 0.45
sweep param.angle from -4.0 to 12.0 step 2.0 {
	set param.derived = (param.span * 0.5) + abs(param.angle) * 0.1
	run solver_a(mach = 0.25, alpha = param.angle)
	assert metric.margin >= 1.5
	record
}
`

func TestParseValidAndMalformedScripts(t *testing.T) {
	t.Parallel()

	prog, err := Parse(sampleMacroScript)
	if err != nil {
		t.Fatalf("Parse valid script: %v", err)
	}
	if prog == nil || len(prog.Stmts) != 3 {
		t.Fatalf("unexpected program statements: %+v", prog)
	}

	// Oversized script rejection.
	big := strings.Repeat("set a = 1\n", MaxDefaultScriptBytes/9+10)
	if _, err := Parse(big); err == nil {
		t.Fatal("expected error for script exceeding MaxDefaultScriptBytes")
	}

	// Deeply nested expression rejection (CWE-674 guard).
	deepExpr := "set x = " + strings.Repeat("(", MaxExprNestingDepth+5) + "1" + strings.Repeat(")", MaxExprNestingDepth+5) + "\n"
	if _, err := Parse(deepExpr); err == nil {
		t.Fatal("expected error for expression exceeding MaxExprNestingDepth")
	}

	// Deeply nested sweep rejection.
	var sb strings.Builder
	for i := 0; i < MaxDefaultNestingDepth+3; i++ {
		sb.WriteString("sweep x from 0 to 1 step 1 {\n")
	}
	sb.WriteString("record\n")
	for i := 0; i < MaxDefaultNestingDepth+3; i++ {
		sb.WriteString("}\n")
	}
	if _, err := Parse(sb.String()); err == nil {
		t.Fatal("expected error for sweep nesting exceeding MaxDefaultNestingDepth")
	}

	// Malformed inputs must return errors without panicking.
	badInputs := []string{
		"set = 1",
		"set x = (1 + 2",
		"sweep x from 1 to 2 {",
		"assert x == ",
		"run ()",
		"unknown_cmd 123",
		"set x = 1e9999",
		"@#$%^&*",
	}
	for _, src := range badInputs {
		if _, err := Parse(src); err == nil {
			t.Errorf("expected parse error for %q", src)
		}
	}
}

func TestParseConcurrentRace(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := Parse(sampleMacroScript); err != nil {
					t.Errorf("Parse: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkParseScript(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(sampleMacroScript); err != nil {
			b.Fatal(err)
		}
	}
}
