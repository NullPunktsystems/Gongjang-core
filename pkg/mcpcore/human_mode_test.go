package mcpcore

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHumanModePolicy(t *testing.T) {
	t.Parallel()
	p := NewHumanModePolicy(false)
	p.Mark("ide_human_interact")

	if !p.IsHumanTool("ide_human_interact") || p.IsHumanTool("inspect") {
		t.Fatal("IsHumanTool mismatch")
	}
	if !p.Allowed("inspect", false) {
		t.Fatal("regular tool gated")
	}
	if p.Allowed("ide_human_interact", false) {
		t.Fatal("human tool allowed while disabled")
	}
	if !p.Allowed("ide_human_interact", true) {
		t.Fatal("per-call override ignored")
	}
	p.SetEnabled(true)
	if !p.Enabled() || !p.Allowed("ide_human_interact", false) {
		t.Fatal("enabled policy still gates")
	}
}

func TestHumanModeFilterTools(t *testing.T) {
	t.Parallel()
	specs := []ToolSpec{{Name: "a"}, {Name: "human"}, {Name: "b"}}
	p := NewHumanModePolicy(false)
	p.Mark("human")
	if got := p.FilterTools(specs); len(got) != 3 {
		t.Fatalf("listed by default: got %d", len(got))
	}
	p.SetHideWhenDisabled(true)
	got := p.FilterTools(specs)
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("hidden filter = %+v", got)
	}
	p.SetEnabled(true)
	if got := p.FilterTools(specs); len(got) != 3 {
		t.Fatal("enabled policy hid tools")
	}
}

func TestHumanModeHelpers(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		`{"human_mode":true}`:  true,
		`{"human_mode":false}`: false,
		`{}`:                   false,
		`[1]`:                  false,
		`{"human_mode":"yes"}`: false,
	} {
		if got := HumanModeRequested(json.RawMessage(raw)); got != want {
			t.Errorf("HumanModeRequested(%s) = %v", raw, got)
		}
	}
	in := map[string]any{"x": 1, HumanModeArg: true, SocketPathArg: "/s"}
	out := StripHumanArgs(in)
	if len(out) != 1 || out["x"] != 1 || len(in) != 3 {
		t.Fatalf("StripHumanArgs = %v (input %v)", out, in)
	}
	de := NewHumanModePolicy(false).DisabledError("trace-mcp")
	if de.Code != ErrInvalidParameter || !strings.Contains(de.Message, "start trace-mcp with --human-mode") {
		t.Fatalf("DisabledError = %+v", de)
	}
}
