// Command nullpunkt-lineguard fails the build or push when a source file
// exceeds the line cap.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/NullPunktsystems/Gongjang-core/pkg/archguard"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("nullpunkt-lineguard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "root directory to check")
	maxLines := fs.Int("max-lines", archguard.DefaultMaxLines, "maximum lines per file")
	budget := fs.String("budget", "", "high-water ratchet JSON (ignored with --strict)")
	strict := fs.Bool("strict", false, "no exceptions: every file must be <= --max-lines")
	writeBudget := fs.String("write-budget", "", "write current over-limit files to this JSON path and exit")
	asJSON := fs.Bool("json", false, "emit a JSON report on stdout")
	skipTests := fs.Bool("skip-tests", false, "do not enforce the cap on test files")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg := archguard.DefaultConfig()
	cfg.MaxLines = *maxLines
	cfg.IncludeTests = !*skipTests

	if *writeBudget != "" {
		if err := archguard.WriteBudget(*writeBudget, *dir, cfg); err != nil {
			fmt.Fprintln(stderr, "nullpunkt-lineguard:", err)
			return 2
		}
		return 0
	}
	if *budget != "" && !*strict {
		b, err := archguard.LoadBudget(*budget)
		if err != nil {
			fmt.Fprintln(stderr, "nullpunkt-lineguard:", err)
			return 2
		}
		cfg.Budget = b
	}

	vs, err := archguard.CheckDir(*dir, cfg)
	if err != nil {
		fmt.Fprintln(stderr, "nullpunkt-lineguard:", err)
		return 2
	}
	if *asJSON {
		if vs == nil {
			vs = []archguard.Violation{}
		}
		report := struct {
			OK         bool                  `json:"ok"`
			MaxLines   int                   `json:"max_lines"`
			Violations []archguard.Violation `json:"violations"`
		}{len(vs) == 0, cfg.MaxLines, vs}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintln(stderr, "nullpunkt-lineguard:", err)
			return 2
		}
	}
	if len(vs) > 0 {
		fmt.Fprint(stderr, archguard.FormatViolations(vs))
		return 1
	}
	return 0
}
