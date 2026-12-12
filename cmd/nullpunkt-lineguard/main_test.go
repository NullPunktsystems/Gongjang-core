package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, lines int) string {
	t.Helper()
	root := t.TempDir()
	body := strings.Repeat("x\n", lines)
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRunPassAndFail(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--dir", fixture(t, 10)}, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	errb.Reset()
	if code := run([]string{"--dir", fixture(t, 1500)}, &out, &errb); code != 1 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(errb.String(), "big.go:1001: exceeds max 1000 lines (got 1500)") {
		t.Fatalf("stderr: %q", errb.String())
	}
}

func TestRunMaxLinesFlag(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--dir", fixture(t, 20), "--max-lines", "10"}, &out, &errb); code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestRunBudgetAndStrict(t *testing.T) {
	root := fixture(t, 1500)
	bp := filepath.Join(t.TempDir(), "b.json")
	var out, errb bytes.Buffer
	if code := run([]string{"--dir", root, "--write-budget", bp}, &out, &errb); code != 0 {
		t.Fatalf("write-budget code %d: %s", code, errb.String())
	}
	if code := run([]string{"--dir", root, "--budget", bp}, &out, &errb); code != 0 {
		t.Fatalf("budget should pass, code %d: %s", code, errb.String())
	}
	if code := run([]string{"--dir", root, "--budget", bp, "--strict"}, &out, &errb); code != 1 {
		t.Fatalf("strict should fail, code %d", code)
	}
}

func TestRunJSON(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"--dir", fixture(t, 1500), "--json"}, &out, &errb)
	if code != 1 {
		t.Fatalf("code %d", code)
	}
	var r struct {
		OK         bool `json:"ok"`
		Violations []struct {
			Path  string `json:"path"`
			Lines int    `json:"lines"`
		} `json:"violations"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.OK || len(r.Violations) != 1 || r.Violations[0].Lines != 1500 {
		t.Fatalf("report: %+v", r)
	}
}

func TestRunBadArgs(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--nope"}, &out, &errb); code != 2 {
		t.Fatalf("code %d", code)
	}
	if code := run([]string{"--dir", t.TempDir(), "--budget", "/missing.json"}, &out, &errb); code != 2 {
		t.Fatalf("code %d", code)
	}
}
