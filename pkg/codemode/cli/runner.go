// Package cli turns a codemode.Registry into a full command-line interface
// with auto-generated flags, shell completions, Markdown docs, and an
// embedded `mcp` stdio subcommand.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	codemodemcp "github.com/NullPunktsystems/Gongjang-core/pkg/codemode/mcp"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/sandbox"
)

const (
	ExitOK     = 0
	ExitError  = 1
	ExitUsage  = 2
	ExitDenied = 3
)

// Config configures a CLI Runner and documentation/completion generators.
type Config struct {
	AppName     string
	Version     string
	Description string
	TierLabel   string
	ReadOnly    bool
	GateChecker codemode.GateChecker
	Limits      sandbox.Limits
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

// Artifacts holds generated shell completions and Markdown reference docs.
type Artifacts struct {
	Bash     string
	Zsh      string
	Fish     string
	Markdown string
}

// Runner executes CLI commands backed by a codemode.Registry.
type Runner struct {
	reg *codemode.Registry
	cfg Config
}

// New creates a Runner for reg with defaults applied to cfg.
func New(reg *codemode.Registry, cfg Config) *Runner {
	if reg == nil {
		reg = codemode.NewRegistry()
	}
	cfg = normalizeConfig(cfg)
	return &Runner{
		reg: reg,
		cfg: cfg,
	}
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = "app"
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "dev"
	}
	if cfg.Stdin == nil {
		cfg.Stdin = os.Stdin
	}
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	if cfg.Stderr == nil {
		cfg.Stderr = os.Stderr
	}
	return cfg
}

// Run dispatches args and returns one of ExitOK, ExitError, ExitUsage, or ExitDenied.
func (r *Runner) Run(ctx context.Context, args []string) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		r.printRootHelp(r.cfg.Stdout)
		return ExitOK
	}
	if args[0] == "-v" || args[0] == "--version" || args[0] == "version" {
		_, _ = fmt.Fprintf(r.cfg.Stdout, "%s %s\n", r.cfg.AppName, r.cfg.Version)
		return ExitOK
	}

	switch args[0] {
	case "mcp":
		return r.runMCP(ctx, args[1:])
	case "completion":
		return r.runCompletion(args[1:])
	case "docs-md":
		return r.runDocsMD(args[1:])
	}

	def, rest, matched := r.resolveToolCommand(args)
	if !matched {
		return r.handleUnmatchedCommand(args)
	}
	return r.runTool(ctx, def, rest)
}

func (r *Runner) runMCP(ctx context.Context, args []string) int {
	mode := codemodemcp.ModeCodeMode
	readOnly := r.cfg.ReadOnly

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			_, _ = fmt.Fprintf(r.cfg.Stdout, "Usage: %s mcp [--mode=codemode|classic] [--read-only]\n", r.cfg.AppName)
			return ExitOK
		case arg == "--read-only":
			readOnly = true
		case strings.HasPrefix(arg, "--read-only="):
			val := strings.TrimPrefix(arg, "--read-only=")
			switch strings.ToLower(val) {
			case "true", "1":
				readOnly = true
			case "false", "0":
				readOnly = r.cfg.ReadOnly
			default:
				_, _ = fmt.Fprintf(r.cfg.Stderr, "invalid --read-only value %q\n", val)
				return ExitUsage
			}
		case arg == "--mode":
			if i+1 >= len(args) {
				_, _ = fmt.Fprintln(r.cfg.Stderr, "missing value for --mode")
				return ExitUsage
			}
			i++
			mode = codemodemcp.Mode(args[i])
		case strings.HasPrefix(arg, "--mode="):
			mode = codemodemcp.Mode(strings.TrimPrefix(arg, "--mode="))
		default:
			_, _ = fmt.Fprintf(r.cfg.Stderr, "unknown flag for mcp: %s\n", arg)
			return ExitUsage
		}
	}

	if mode != codemodemcp.ModeCodeMode && mode != codemodemcp.ModeClassic {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "invalid --mode %q (expected codemode or classic)\n", mode)
		return ExitUsage
	}

	srv := codemodemcp.NewServer(r.reg, codemodemcp.ServerConfig{
		AppName:     r.cfg.AppName,
		Version:     r.cfg.Version,
		Mode:        mode,
		ReadOnly:    readOnly,
		TierLabel:   r.cfg.TierLabel,
		GateChecker: r.cfg.GateChecker,
		Limits:      r.cfg.Limits,
	})
	if err := srv.ServeStdio(ctx, r.cfg.Stdin, r.cfg.Stdout); err != nil {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "mcp server error: %v\n", err)
		return ExitError
	}
	return ExitOK
}

func (r *Runner) runCompletion(args []string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "Usage: %s completion [bash|zsh|fish]\n", r.cfg.AppName)
		return ExitUsage
	}
	if args[0] == "-h" || args[0] == "--help" {
		_, _ = fmt.Fprintf(r.cfg.Stdout, "Usage: %s completion [bash|zsh|fish]\n", r.cfg.AppName)
		return ExitOK
	}
	if len(args) > 1 {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "unexpected argument %q\n", args[1])
		return ExitUsage
	}
	script, err := GenerateCompletion(r.reg, r.cfg, args[0])
	if err != nil {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "%v\n", err)
		return ExitUsage
	}
	_, _ = io.WriteString(r.cfg.Stdout, script)
	return ExitOK
}

func (r *Runner) runDocsMD(args []string) int {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			_, _ = fmt.Fprintf(r.cfg.Stdout, "Usage: %s docs-md\n", r.cfg.AppName)
			return ExitOK
		}
		_, _ = fmt.Fprintf(r.cfg.Stderr, "unknown argument for docs-md: %s\n", arg)
		return ExitUsage
	}
	_, _ = io.WriteString(r.cfg.Stdout, GenerateMarkdown(r.reg, r.cfg))
	return ExitOK
}

func (r *Runner) resolveToolCommand(args []string) (codemode.ToolDef, []string, bool) {
	// Collect leading positional tokens before the first flag.
	posEnd := 0
	for posEnd < len(args) && !strings.HasPrefix(args[posEnd], "-") {
		posEnd++
	}
	if posEnd == 0 {
		return codemode.ToolDef{}, nil, false
	}

	// Longest prefix match for multi-segment dotted tool names (a.b.c, a.b).
	for n := posEnd; n >= 1; n-- {
		candidate := strings.Join(args[:n], ".")
		if def, ok := r.reg.Get(candidate); ok {
			return def, args[n:], true
		}
	}
	return codemode.ToolDef{}, nil, false
}

func (r *Runner) handleUnmatchedCommand(args []string) int {
	posEnd := 0
	for posEnd < len(args) && !strings.HasPrefix(args[posEnd], "-") {
		posEnd++
	}
	wantHelp := false
	for _, a := range args[posEnd:] {
		if a == "-h" || a == "--help" {
			wantHelp = true
			break
		}
	}

	if posEnd > 0 {
		prefix := strings.Join(args[:posEnd], ".") + "."
		var matches []codemode.ToolDef
		for _, def := range r.reg.List() {
			if strings.HasPrefix(def.Name, prefix) {
				matches = append(matches, def)
			}
		}
		if len(matches) > 0 {
			out := r.cfg.Stderr
			code := ExitUsage
			if wantHelp {
				out = r.cfg.Stdout
				code = ExitOK
			}
			_, _ = fmt.Fprintf(out, "Commands under %s %s:\n", r.cfg.AppName, strings.Join(args[:posEnd], " "))
			for _, def := range matches {
				cmd := strings.ReplaceAll(def.Name, ".", " ")
				desc := def.Summary
				if desc == "" {
					desc = def.Description
				}
				_, _ = fmt.Fprintf(out, "  %-28s %s\n", cmd, desc)
			}
			return code
		}
	}

	_, _ = fmt.Fprintf(r.cfg.Stderr, "unknown command: %s\nRun '%s --help' for usage.\n", strings.Join(args[:max(1, posEnd)], " "), r.cfg.AppName)
	return ExitUsage
}

func (r *Runner) runTool(ctx context.Context, def codemode.ToolDef, flagArgs []string) int {
	parsed, err := parseToolFlags(def, flagArgs, r.cfg.Stdin)
	if err != nil {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "error: %v\n", err)
		return ExitUsage
	}
	if parsed.Help {
		r.printToolHelp(r.cfg.Stdout, def)
		return ExitOK
	}

	opts := codemode.CallOptions{
		ReadOnly:    r.cfg.ReadOnly,
		GateChecker: r.cfg.GateChecker,
	}
	out, err := r.reg.Call(ctx, opts, def.Name, parsed.RawJSON)
	if err != nil {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "error: %v\n", err)
		return classifyExitCode(err)
	}

	var encoded []byte
	if parsed.CompactJSON {
		encoded, err = json.Marshal(out)
	} else {
		encoded, err = json.MarshalIndent(out, "", "  ")
	}
	if err != nil {
		_, _ = fmt.Fprintf(r.cfg.Stderr, "error: marshal output: %v\n", err)
		return ExitError
	}
	_, _ = fmt.Fprintln(r.cfg.Stdout, string(encoded))
	return ExitOK
}

func classifyExitCode(err error) int {
	switch {
	case errors.Is(err, codemode.ErrReadOnly), errors.Is(err, codemode.ErrGateDenied):
		return ExitDenied
	case errors.Is(err, codemode.ErrNotFound), errors.Is(err, codemode.ErrValidation):
		return ExitUsage
	default:
		return ExitError
	}
}

func (r *Runner) printRootHelp(w io.Writer) {
	_, _ = fmt.Fprintf(w, "%s (%s)\n", r.cfg.AppName, r.cfg.Version)
	if strings.TrimSpace(r.cfg.Description) != "" {
		_, _ = fmt.Fprintf(w, "%s\n", r.cfg.Description)
	}
	_, _ = fmt.Fprintf(w, "\nUsage:\n  %s <command> [flags]\n", r.cfg.AppName)
	_, _ = fmt.Fprintf(w, "\nBuilt-in Commands:\n")
	_, _ = fmt.Fprintf(w, "  %-28s Start MCP server over stdio\n", "mcp")
	_, _ = fmt.Fprintf(w, "  %-28s Generate shell completion script (bash|zsh|fish)\n", "completion <shell>")
	_, _ = fmt.Fprintf(w, "  %-28s Generate Markdown CLI reference\n", "docs-md")

	defs := r.reg.List()
	if len(defs) == 0 {
		return
	}
	byCat := make(map[string][]codemode.ToolDef)
	var cats []string
	for _, def := range defs {
		if _, ok := byCat[def.Category]; !ok {
			cats = append(cats, def.Category)
		}
		byCat[def.Category] = append(byCat[def.Category], def)
	}
	sort.Strings(cats)

	for _, cat := range cats {
		_, _ = fmt.Fprintf(w, "\n%s:\n", cat)
		for _, def := range byCat[cat] {
			cmd := strings.ReplaceAll(def.Name, ".", " ")
			desc := def.Summary
			if desc == "" {
				desc = def.Description
			}
			_, _ = fmt.Fprintf(w, "  %-28s %s\n", cmd, desc)
		}
	}
}

func (r *Runner) printToolHelp(w io.Writer, def codemode.ToolDef) {
	cmd := r.cfg.AppName + " " + strings.ReplaceAll(def.Name, ".", " ")
	_, _ = fmt.Fprintf(w, "Usage:\n  %s [flags]\n", cmd)
	if def.Summary != "" {
		_, _ = fmt.Fprintf(w, "\n%s\n", def.Summary)
	}
	if def.Description != "" && def.Description != def.Summary {
		_, _ = fmt.Fprintf(w, "\n%s\n", def.Description)
	}
	flags := extractFlagSpecs(def.InputSchema)
	if len(flags) > 0 {
		_, _ = fmt.Fprintf(w, "\nFlags:\n")
		for _, f := range flags {
			req := ""
			if f.Required {
				req = " (required)"
			}
			enumInfo := ""
			if len(f.Enum) > 0 {
				enumInfo = " [enum: " + strings.Join(f.Enum, "|") + "]"
			}
			_, _ = fmt.Fprintf(w, "  --%-22s %-8s %s%s%s\n", f.FlagName, f.Type, f.Description, req, enumInfo)
		}
	}
	_, _ = fmt.Fprintf(w, "\nUniversal Flags:\n")
	_, _ = fmt.Fprintf(w, "  --input-json <file|->    Read JSON input from file or stdin ('-')\n")
	_, _ = fmt.Fprintf(w, "  --json                   Emit compact JSON output\n")
	_, _ = fmt.Fprintf(w, "  -h, --help               Show this help\n")
	if len(def.Examples) > 0 {
		_, _ = fmt.Fprintf(w, "\nExamples:\n")
		for _, ex := range def.Examples {
			_, _ = fmt.Fprintf(w, "  %s\n", ex)
		}
	}
}
