package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestTheCommandUsesOnlyTheStandardLibraryAndStartsOnlyGit reads the command's own source: any repository can run it
// with go run only while every import is the standard library's, and it starts no program but git, with fixed
// arguments.
func TestTheCommandUsesOnlyTheStandardLibraryAndStartsOnlyGit(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var started []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s: the command uses the standard library alone", name, path)
			}
		}
		started = append(started, programsStarted(t, name, file)...)
	}
	want := []string{"git rev-parse --show-toplevel", "git ls-files -z --deduplicate"}
	if !slices.Equal(started, want) {
		t.Errorf("programs started = %q, want only %q", started, want)
	}
}

// programsStarted lists each exec.Command call of a file as its words; an argument that is not a literal is an error.
func programsStarted(t *testing.T, name string, file *ast.File) []string {
	t.Helper()
	var started []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector || selector.Sel.Name != "Command" {
			return true
		}
		var words []string
		for _, arg := range call.Args {
			literal, isLiteral := arg.(*ast.BasicLit)
			if !isLiteral {
				t.Errorf("%s starts a program with an argument that is not written in the source", name)
				return true
			}
			word, _ := strconv.Unquote(literal.Value)
			words = append(words, word)
		}
		started = append(started, strings.Join(words, " "))
		return true
	})
	return started
}
