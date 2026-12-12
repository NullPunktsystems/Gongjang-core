package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/loccount"
)

func TestRun_CheckWriteJSONAndTable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n\nBody.\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--dir", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("table mode exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Go") || !strings.Contains(stdout.String(), "Total") {
		t.Errorf("unexpected table output:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--dir", dir, "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("json mode exit = %d, stderr = %s", code, stderr.String())
	}
	var rep loccount.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal json: %v\noutput: %s", err, stdout.String())
	}
	if rep.CodeLines != 2 || rep.Files != 1 {
		t.Errorf("json report = %+v, want files=1 code=2", rep)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--dir", dir, "--check"}, &stdout, &stderr); code == 0 {
		t.Fatalf("expected --check to fail before --write, got exit 0")
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--dir", dir, "--write"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--write exit = %d, stderr = %s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--dir", dir, "--check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--check after --write exit = %d, stderr = %s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--dir", dir, "--write", "--check"}, &stdout, &stderr); code != 2 {
		t.Fatalf("--write --check exit = %d, want 2", code)
	}
}
