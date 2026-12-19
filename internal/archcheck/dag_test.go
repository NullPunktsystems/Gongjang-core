package archcheck_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/uicheck"
)

const modulePrefix = "github.com/NullPunktsystems/Gongjang-core/"

func TestGongjangCoreArchitectureInvariants(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	fset := token.NewFileSet()
	pkgImports := map[string]map[string]struct{}{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "vendor" || d.Name() == ".worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if pkgImports[rel] == nil {
			pkgImports[rel] = map[string]struct{}{}
		}
		for _, imp := range f.Imports {
			pkgImports[rel][strings.Trim(imp.Path.Value, `"`)] = struct{}{}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	// 1. Verify zero references to aperture domain repo & strict Gio isolation to pkg/ui and cmd/.
	for pkg, imps := range pkgImports {
		allowUI := strings.HasPrefix(pkg, "pkg/ui") || pkg == "pkg/app" || pkg == "pkg/mcpcore/uiplay" || strings.HasPrefix(pkg, "cmd/")
		for imp := range imps {
			if strings.Contains(imp, "Ingeniumware/aperture") {
				t.Errorf("domain leak: %q imports aperture package %q", pkg, imp)
			}
			if !allowUI && (strings.HasPrefix(imp, "github.com/NullPunktsystems/santokki/") || strings.HasPrefix(imp, "github.com/NullPunktsystems/santokki/")) {
				t.Errorf("headless violation: %q imports UI toolkit %q", pkg, imp)
			}
		}
	}

	// 2. Verify strict DAG acyclicity.
	color := map[string]int{}
	var stack []string
	var dfs func(u string)
	dfs = func(u string) {
		color[u] = 1
		stack = append(stack, u)
		imps := make([]string, 0, len(pkgImports[u]))
		for imp := range pkgImports[u] {
			imps = append(imps, imp)
		}
		sort.Strings(imps)
		for _, imp := range imps {
			if !strings.HasPrefix(imp, modulePrefix) {
				continue
			}
			v := strings.TrimPrefix(imp, modulePrefix)
			switch color[v] {
			case 1:
				t.Errorf("cycle detected: %s -> %s", strings.Join(stack, " -> "), v)
			case 0:
				dfs(v)
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = 2
	}
	pkgs := make([]string, 0, len(pkgImports))
	for p := range pkgImports {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, p := range pkgs {
		if color[p] == 0 {
			dfs(p)
		}
	}
	t.Logf("Verified %d acyclic, domain-free Gongjang Core packages", len(pkgs))

	// 3. Enforce Gio vertical text-alignment hygiene via pkg/ui/uicheck.
	for _, v := range uicheck.CheckDir(root) {
		t.Errorf("uicheck alignment violation: %s", v)
	}
}
