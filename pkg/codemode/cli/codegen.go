package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
)

// GenerateArtifacts produces Bash, Zsh, and Fish completions plus Markdown
// CLI documentation deterministically from reg.
func GenerateArtifacts(reg *codemode.Registry, cfg Config) Artifacts {
	cfg = normalizeConfig(cfg)
	bash, _ := GenerateCompletion(reg, cfg, "bash")
	zsh, _ := GenerateCompletion(reg, cfg, "zsh")
	fish, _ := GenerateCompletion(reg, cfg, "fish")
	return Artifacts{
		Bash:     bash,
		Zsh:      zsh,
		Fish:     fish,
		Markdown: GenerateMarkdown(reg, cfg),
	}
}

// GenerateCompletion generates a shell completion script for bash, zsh, or fish.
func GenerateCompletion(reg *codemode.Registry, cfg Config, shell string) (string, error) {
	if reg == nil {
		reg = codemode.NewRegistry()
	}
	cfg = normalizeConfig(cfg)
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "bash":
		return generateBashCompletion(reg, cfg), nil
	case "zsh":
		return generateZshCompletion(reg, cfg), nil
	case "fish":
		return generateFishCompletion(reg, cfg), nil
	default:
		return "", fmt.Errorf("unsupported shell %q (expected bash, zsh, or fish)", shell)
	}
}

// GenerateMarkdown renders deterministic Markdown CLI reference documentation.
func GenerateMarkdown(reg *codemode.Registry, cfg Config) string {
	if reg == nil {
		reg = codemode.NewRegistry()
	}
	cfg = normalizeConfig(cfg)
	spec := reg.Spec(cfg.AppName)

	var b strings.Builder
	fmt.Fprintf(&b, "# %s CLI Reference\n\n", cfg.AppName)
	if strings.TrimSpace(cfg.Description) != "" {
		fmt.Fprintf(&b, "%s\n\n", cfg.Description)
	}
	fmt.Fprintf(&b, "- Version: `%s`\n", cfg.Version)
	fmt.Fprintf(&b, "- Registered tools: `%d`\n\n", spec.ToolCount)

	fmt.Fprintf(&b, "## Built-in Commands\n\n")
	fmt.Fprintf(&b, "- `%s mcp [--mode=codemode|classic] [--read-only]`\n", cfg.AppName)
	fmt.Fprintf(&b, "- `%s completion [bash|zsh|fish]`\n", cfg.AppName)
	fmt.Fprintf(&b, "- `%s docs-md`\n\n", cfg.AppName)

	byCat := make(map[string][]codemode.ToolSpec)
	for _, ts := range spec.Tools {
		byCat[ts.Category] = append(byCat[ts.Category], ts)
	}

	for _, cat := range spec.Categories {
		fmt.Fprintf(&b, "## %s\n\n", cat)
		for _, ts := range byCat[cat] {
			cmd := cfg.AppName + " " + strings.ReplaceAll(ts.Name, ".", " ")
			fmt.Fprintf(&b, "### `%s`\n\n", cmd)
			if ts.Summary != "" {
				fmt.Fprintf(&b, "%s\n\n", ts.Summary)
			}
			if ts.Description != "" && ts.Description != ts.Summary {
				fmt.Fprintf(&b, "%s\n\n", ts.Description)
			}
			fmt.Fprintf(&b, "Usage: `%s`\n\n", ts.CLI)
			if ts.ReadOnly {
				fmt.Fprintf(&b, "- Access: read-only\n")
			} else {
				fmt.Fprintf(&b, "- Access: read-write\n")
			}
			if ts.GateFeature != "" {
				fmt.Fprintf(&b, "- Feature gate: `%s`\n", ts.GateFeature)
			}
			fmt.Fprintln(&b)

			flags := extractFlagSpecs(ts.InputSchema)
			if len(flags) > 0 {
				fmt.Fprintf(&b, "| Flag | Type | Required | Description |\n")
				fmt.Fprintf(&b, "| :--- | :--- | :--- | :--- |\n")
				for _, f := range flags {
					req := "no"
					if f.Required {
						req = "yes"
					}
					desc := f.Description
					if len(f.Enum) > 0 {
						if desc != "" {
							desc += " "
						}
						desc += "(enum: " + strings.Join(f.Enum, ", ") + ")"
					}
					fmt.Fprintf(&b, "| `--%s` | `%s` | %s | %s |\n", f.FlagName, f.Type, req, desc)
				}
				fmt.Fprintln(&b)
			}
		}
	}
	return b.String()
}

func collectTopCommands(reg *codemode.Registry) []string {
	set := map[string]struct{}{
		"mcp":        {},
		"completion": {},
		"docs-md":    {},
	}
	for _, def := range reg.List() {
		parts := strings.Split(def.Name, ".")
		if len(parts) > 0 && parts[0] != "" {
			set[parts[0]] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func generateBashCompletion(reg *codemode.Registry, cfg Config) string {
	fnName := "_" + strings.ReplaceAll(cfg.AppName, "-", "_") + "_completions"
	topCmds := collectTopCommands(reg)

	var b strings.Builder
	fmt.Fprintf(&b, "# bash completion for %s\n", cfg.AppName)
	fmt.Fprintf(&b, "%s() {\n", fnName)
	fmt.Fprintf(&b, "  local cur=\"${COMP_WORDS[COMP_CWORD]}\"\n")
	fmt.Fprintf(&b, "  if [[ ${COMP_CWORD} -eq 1 ]]; then\n")
	fmt.Fprintf(&b, "    COMPREPLY=( $(compgen -W \"%s\" -- \"${cur}\") )\n", strings.Join(topCmds, " "))
	fmt.Fprintf(&b, "    return 0\n")
	fmt.Fprintf(&b, "  fi\n")
	fmt.Fprintf(&b, "  case \"${COMP_WORDS[1]}\" in\n")
	fmt.Fprintf(&b, "    mcp)\n      COMPREPLY=( $(compgen -W \"--mode=codemode --mode=classic --read-only --help\" -- \"${cur}\") )\n      return 0\n      ;;\n")
	fmt.Fprintf(&b, "    completion)\n      COMPREPLY=( $(compgen -W \"bash zsh fish\" -- \"${cur}\") )\n      return 0\n      ;;\n")

	byGroup := groupSubcommands(reg)
	groups := sortedKeys(byGroup)
	for _, g := range groups {
		fmt.Fprintf(&b, "    %s)\n      COMPREPLY=( $(compgen -W \"%s\" -- \"${cur}\") )\n      return 0\n      ;;\n", g, strings.Join(byGroup[g], " "))
	}
	fmt.Fprintf(&b, "  esac\n")
	fmt.Fprintf(&b, "}\n")
	fmt.Fprintf(&b, "complete -F %s %s\n", fnName, cfg.AppName)
	return b.String()
}

func generateZshCompletion(reg *codemode.Registry, cfg Config) string {
	fnName := "_" + strings.ReplaceAll(cfg.AppName, "-", "_")
	topCmds := collectTopCommands(reg)

	var b strings.Builder
	fmt.Fprintf(&b, "#compdef %s\n\n", cfg.AppName)
	fmt.Fprintf(&b, "%s() {\n", fnName)
	fmt.Fprintf(&b, "  local -a commands\n")
	fmt.Fprintf(&b, "  commands=(\n")
	for _, cmd := range topCmds {
		fmt.Fprintf(&b, "    '%s'\n", cmd)
	}
	fmt.Fprintf(&b, "  )\n")
	fmt.Fprintf(&b, "  _describe 'command' commands\n")
	fmt.Fprintf(&b, "}\n\n")
	fmt.Fprintf(&b, "compdef %s %s\n", fnName, cfg.AppName)
	return b.String()
}

func generateFishCompletion(reg *codemode.Registry, cfg Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# fish completion for %s\n", cfg.AppName)
	for _, cmd := range collectTopCommands(reg) {
		fmt.Fprintf(&b, "complete -c %s -n '__fish_use_subcommand' -a '%s'\n", cfg.AppName, cmd)
	}
	fmt.Fprintf(&b, "complete -c %s -n '__fish_seen_subcommand_from mcp' -l mode -xa 'codemode classic'\n", cfg.AppName)
	fmt.Fprintf(&b, "complete -c %s -n '__fish_seen_subcommand_from mcp' -l read-only\n", cfg.AppName)
	fmt.Fprintf(&b, "complete -c %s -n '__fish_seen_subcommand_from completion' -xa 'bash zsh fish'\n", cfg.AppName)

	byGroup := groupSubcommands(reg)
	for _, g := range sortedKeys(byGroup) {
		for _, sub := range byGroup[g] {
			fmt.Fprintf(&b, "complete -c %s -n '__fish_seen_subcommand_from %s' -a '%s'\n", cfg.AppName, g, sub)
		}
	}
	return b.String()
}

func groupSubcommands(reg *codemode.Registry) map[string][]string {
	set := make(map[string]map[string]struct{})
	for _, def := range reg.List() {
		parts := strings.Split(def.Name, ".")
		if len(parts) < 2 {
			continue
		}
		g := parts[0]
		sub := parts[1]
		if set[g] == nil {
			set[g] = make(map[string]struct{})
		}
		set[g][sub] = struct{}{}
	}
	out := make(map[string][]string, len(set))
	for g, subs := range set {
		list := make([]string, 0, len(subs))
		for s := range subs {
			list = append(list, s)
		}
		sort.Strings(list)
		out[g] = list
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
