package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestTheCommandUsesOnlyTheStandardLibraryWritesNothingAndStartsOnlyGit reads the command's own source: any repository
// can run it with go run only while every import is the standard library's; it calls nothing that writes, and it
// starts no program but git, each value reaching only the command the list names.
func TestTheCommandUsesOnlyTheStandardLibraryWritesNothingAndStartsOnlyGit(t *testing.T) {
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
	want := []string{
		"git rev-parse --show-toplevel",
		"git ls-files -z --deduplicate",
		`git rev-parse --verify --quiet --end-of-options ref + "^{commit}"`,
		`git config --list --name-only -z`,
		"git --no-lazy-fetch version",
		"git ls-tree -z --end-of-options commit -- name",
		"git cat-file blob --end-of-options object",
	}
	if !slices.Equal(started, want) {
		t.Errorf("programs started = %q, want only %q", started, want)
	}
}

// writing and starting are the standard library's calls that change files or start a program other than through
// exec.Command.
var (
	writing  = []string{"Chmod", "Chown", "Chtimes", "Create", "CreateTemp", "Lchown", "Link", "Mkdir", "MkdirAll", "MkdirTemp", "OpenFile", "Remove", "RemoveAll", "Rename", "Symlink", "Truncate", "WriteFile"}
	starting = []string{"CommandContext", "Exec", "ForkExec", "StartProcess"}
)

// programsStarted lists each exec.Command call of a file as its words, an argument that is not a literal as its Go
// expression, so the list shows which value reaches which command; a call that writes or one that starts a program
// otherwise is an error.
func programsStarted(t *testing.T, name string, file *ast.File) []string {
	t.Helper()
	var started []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if isSelector && slices.Contains(slices.Concat(writing, starting), selector.Sel.Name) {
			t.Errorf("%s calls %s: the command changes nothing and starts git only through exec.Command", name, selector.Sel.Name)
		}
		if !isSelector || selector.Sel.Name != "Command" {
			return true
		}
		var words []string
		for _, arg := range call.Args {
			word := types.ExprString(arg)
			if literal, isLiteral := arg.(*ast.BasicLit); isLiteral {
				word, _ = strconv.Unquote(literal.Value)
			}
			words = append(words, word)
		}
		started = append(started, strings.Join(words, " "))
		return true
	})
	return started
}
