// Package uicheck provides pure-Go AST static checks enforcing Nullpunkt / Gio
// vertical text-alignment invariants across UI packages.
package uicheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// Violation describes a single Gio alignment-bug hazard detected by CheckDir.
type Violation struct {
	File    string
	Line    int
	Func    string
	Message string
}

// String formats v as "file:line (func): message".
func (v Violation) String() string {
	if v.Func != "" {
		return fmt.Sprintf("%s:%d (%s): %s", v.File, v.Line, v.Func, v.Message)
	}
	return fmt.Sprintf("%s:%d: %s", v.File, v.Line, v.Message)
}

var materialLabelConstructors = map[string]bool{
	"Body1":   true,
	"Body2":   true,
	"Caption": true,
	"H6":      true,
	"Label":   true,
}

// CheckDir walks all non-test .go files under root and flags any function body
// that sets fixed-height Min.Y constraints (via layout.Exact or direct
// Constraints.Min assignment) and invokes layout.Flex{...}.Layout(...) with a
// direct material.{Body1,Body2,Caption,H6,Label} layout call without resetting
// Constraints.Min.Y = 0 / Constraints.Min = image.Point{} or delegating to
// components.HRow / components.CenteredLabel.
func CheckDir(root string) []Violation {
	fset := token.NewFileSet()
	violations := []Violation{}

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == ".worktrees" || name == "node_modules" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		rel := path
		if r, err := filepath.Rel(root, path); err == nil {
			rel = filepath.ToSlash(r)
		}
		violations = append(violations, checkFileAST(fset, f, rel)...)
		return nil
	})

	sort.Slice(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		return violations[i].Line < violations[j].Line
	})
	return violations
}

// CheckSource parses a single Go source buffer (useful for tests) and returns
// any alignment violations found.
func CheckSource(filename string, src any) ([]Violation, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", filename, err)
	}
	return checkFileAST(fset, f, filename), nil
}

func checkFileAST(fset *token.FileSet, f *ast.File, relPath string) []Violation {
	out := []Violation{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		out = append(out, checkFuncBody(fset, relPath, fn.Name.Name, fn.Body)...)
	}
	return out
}

func checkFuncBody(fset *token.FileSet, relPath, funcName string, body *ast.BlockStmt) []Violation {
	out := []Violation{}
	checkBlock(fset, relPath, funcName, body, false, &out)
	return out
}

// checkBlock walks statements in lexical order, tracking whether fixed-height
// Min.Y constraints (layout.Exact or non-zero Constraints.Min.Y) are active in
// the current scope without having been reset to 0.
func checkBlock(
	fset *token.FileSet,
	relPath, funcName string,
	block *ast.BlockStmt,
	exactActive bool,
	out *[]Violation,
) {
	if block == nil {
		return
	}
	active := exactActive
	for _, stmt := range block.List {
		if stmtSetsMinYReset(stmt) {
			active = false
		} else if stmtSetsExactOrNonZeroMinY(stmt) {
			active = true
		}

		// Inspect expressions/closures within this statement with the current
		// lexical active state.
		inspectNodeWithScope(fset, relPath, funcName, stmt, active, out)
	}
}

func inspectNodeWithScope(
	fset *token.FileSet,
	relPath, funcName string,
	node ast.Node,
	exactActive bool,
	out *[]Violation,
) {
	if node == nil {
		return
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			checkBlock(fset, relPath, funcName, x.Body, exactActive, out)
			return false
		case *ast.CallExpr:
			// layout.Flex{Axis: layout.Vertical} clears Min.Y on each child
			// (vertical main-axis layout), so children start with exactActive=false.
			if isVerticalFlexLayoutCall(x) {
				for _, arg := range x.Args[1:] {
					inspectNodeWithScope(fset, relPath, funcName, arg, false, out)
				}
				return false
			}
			if exactActive && isLayoutFlexLayoutCall(x) {
				if badPos := findUnsafeMaterialLabelInFlex(x); badPos.IsValid() {
					pos := fset.Position(badPos)
					*out = append(*out, Violation{
						File:    relPath,
						Line:    pos.Line,
						Func:    funcName,
						Message: "layout.Exact / non-zero Constraints.Min.Y combined with layout.Flex and direct material label without resetting Constraints.Min.Y = 0 or using components.HRow / components.CenteredLabel",
					})
					return false
				}
			}
		}
		return true
	})
}

func stmtSetsExactOrNonZeroMinY(stmt ast.Stmt) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		// Do not bleed assignments inside nested closures outward to sibling statements.
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if isSelectorCall(x, "layout", "Exact") {
				found = true
				return false
			}
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				if i >= len(x.Rhs) {
					continue
				}
				rhs := x.Rhs[i]
				if isConstraintsMinYExpr(lhs) && !isZeroIntLit(rhs) {
					found = true
					return false
				}
				if isConstraintsMinExpr(lhs) && isNonZeroMinPoint(rhs) {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func stmtSetsMinYReset(stmt ast.Stmt) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			return false
		}
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range assign.Lhs {
			if i >= len(assign.Rhs) {
				continue
			}
			rhs := assign.Rhs[i]
			if isConstraintsMinYExpr(lhs) && isZeroIntLit(rhs) {
				found = true
				return false
			}
			if isConstraintsMinExpr(lhs) && isZeroMinYPoint(rhs) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isVerticalFlexLayoutCall(call *ast.CallExpr) bool {
	if !isLayoutFlexLayoutCall(call) {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	comp, ok := sel.X.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Axis" {
			continue
		}
		val, ok := kv.Value.(*ast.SelectorExpr)
		if ok && val.Sel.Name == "Vertical" {
			return true
		}
	}
	return false
}

// hasMinYReset reports whether node resets Constraints.Min = image.Point{},
// Constraints.Min.Y = 0, or Constraints.Min = image.Pt(..., 0).
func hasMinYReset(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range assign.Lhs {
			if i >= len(assign.Rhs) {
				continue
			}
			rhs := assign.Rhs[i]
			if isConstraintsMinYExpr(lhs) && isZeroIntLit(rhs) {
				found = true
				return false
			}
			if isConstraintsMinExpr(lhs) && isZeroMinYPoint(rhs) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isLayoutFlexLayoutCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Layout" {
		return false
	}
	comp, ok := sel.X.(*ast.CompositeLit)
	if !ok {
		return false
	}
	tSel, ok := comp.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := tSel.X.(*ast.Ident)
	return ok && pkg.Name == "layout" && tSel.Sel.Name == "Flex"
}

func findUnsafeMaterialLabelInFlex(flexCall *ast.CallExpr) token.Pos {
	// Check each FlexChild argument independently so a safe child using
	// CenteredLabel does not mask an unsafe sibling child.
	for _, arg := range flexCall.Args[1:] {
		if hasMinYReset(arg) || callsCenteredHelper(arg) {
			continue
		}
		var badPos token.Pos
		ast.Inspect(arg, func(n ast.Node) bool {
			if badPos.IsValid() {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if isMaterialLabelCall(call) {
				badPos = call.Pos()
				return false
			}
			return true
		})
		if badPos.IsValid() {
			return badPos
		}
	}
	return token.NoPos
}

func isMaterialLabelCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "material" && materialLabelConstructors[sel.Sel.Name]
}

func callsCenteredHelper(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "CenteredLabel" || fn.Name == "HRow" {
				found = true
				return false
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == "CenteredLabel" || fn.Sel.Name == "HRow" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isSelectorCall(call *ast.CallExpr, pkgName, fnName string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != fnName {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkgName
}

func isConstraintsMinYExpr(expr ast.Expr) bool {
	selY, ok := expr.(*ast.SelectorExpr)
	if !ok || selY.Sel.Name != "Y" {
		return false
	}
	return isConstraintsMinExpr(selY.X)
}

func isConstraintsMinExpr(expr ast.Expr) bool {
	selMin, ok := expr.(*ast.SelectorExpr)
	if !ok || selMin.Sel.Name != "Min" {
		return false
	}
	selC, ok := selMin.X.(*ast.SelectorExpr)
	return ok && selC.Sel.Name == "Constraints"
}

func isZeroIntLit(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "0"
}

func isZeroMinYPoint(expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.CompositeLit:
		sel, ok := x.Type.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "image" || sel.Sel.Name != "Point" {
			return false
		}
		if len(x.Elts) == 0 {
			return true
		}
		for _, elt := range x.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				return false
			}
			k, ok := kv.Key.(*ast.Ident)
			if ok && k.Name == "Y" && !isZeroIntLit(kv.Value) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		if isSelectorCall(x, "image", "Pt") && len(x.Args) == 2 {
			return isZeroIntLit(x.Args[1])
		}
	}
	return false
}

func isNonZeroMinPoint(expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.CallExpr:
		if isSelectorCall(x, "image", "Pt") && len(x.Args) == 2 {
			return !isZeroIntLit(x.Args[1])
		}
	case *ast.CompositeLit:
		sel, ok := x.Type.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "image" || sel.Sel.Name != "Point" {
			return false
		}
		for _, elt := range x.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Y" && !isZeroIntLit(kv.Value) {
				return true
			}
		}
	}
	return false
}
