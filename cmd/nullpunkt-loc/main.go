// Command nullpunkt-loc counts source lines of code and maintains an
// idempotent README summary header block.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/NullPunktsystems/Gongjang-core/pkg/loccount"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("nullpunkt-loc", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		dir        string
		readmePath string
		writeMode  bool
		checkMode  bool
		jsonMode   bool
	)

	fs.StringVar(&dir, "dir", ".", "root directory to scan")
	fs.StringVar(&readmePath, "readme", "", "path to README.md (default: <dir>/README.md)")
	fs.BoolVar(&writeMode, "write", false, "update README.md in-place with the LOC summary block")
	fs.BoolVar(&checkMode, "check", false, "exit non-zero if README.md LOC summary block is missing or out of date")
	fs.BoolVar(&jsonMode, "json", false, "print structured JSON report to stdout")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if writeMode && checkMode {
		fmt.Fprintln(stderr, "error: --write and --check cannot be used together")
		return 2
	}

	if readmePath == "" {
		readmePath = filepath.Join(dir, "README.md")
	}

	rep, err := loccount.CountDir(dir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if writeMode {
		changed, err := loccount.UpdateReadme(readmePath, rep)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeJSON(stdout, stderr, rep)
		}
		if changed {
			fmt.Fprintf(stdout, "updated %s (%s lines of code across %s files)\n",
				readmePath, formatInt(rep.CodeLines), formatInt(rep.Files))
		} else {
			fmt.Fprintf(stdout, "up to date: %s (%s lines of code across %s files)\n",
				readmePath, formatInt(rep.CodeLines), formatInt(rep.Files))
		}
		return 0
	}

	if checkMode {
		upToDate, err := loccount.CheckReadme(readmePath, rep)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if !upToDate {
			fmt.Fprintf(stderr, "out of date: %s (run nullpunkt-loc --dir %s --write)\n", readmePath, dir)
			return 1
		}
		if jsonMode {
			return writeJSON(stdout, stderr, rep)
		}
		fmt.Fprintf(stdout, "ok: %s is up to date (%s lines of code across %s files)\n",
			readmePath, formatInt(rep.CodeLines), formatInt(rep.Files))
		return 0
	}

	if jsonMode {
		return writeJSON(stdout, stderr, rep)
	}

	printTable(stdout, rep)
	return 0
}

func writeJSON(stdout io.Writer, stderr io.Writer, rep loccount.Report) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fmt.Fprintf(stderr, "error: encode json: %v\n", err)
		return 1
	}
	return 0
}

func printTable(w io.Writer, rep loccount.Report) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "Language\tFiles\tCode\tComment\tBlank\tTotal\t")
	for _, s := range rep.Languages {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t\n",
			s.Language,
			formatInt(s.Files),
			formatInt(s.CodeLines),
			formatInt(s.CommentLines),
			formatInt(s.BlankLines),
			formatInt(s.TotalLines),
		)
	}
	fmt.Fprintf(tw, "Total\t%s\t%s\t%s\t%s\t%s\t\n",
		formatInt(rep.Files),
		formatInt(rep.CodeLines),
		formatInt(rep.CommentLines),
		formatInt(rep.BlankLines),
		formatInt(rep.TotalLines),
	)
	_ = tw.Flush()
}

func formatInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
