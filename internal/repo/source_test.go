package repo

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

// guarded are the folders of the module's checks and the packages they share, from this one: they run in any
// repository through go run.
var guarded = []string{"../../cmd/test-map", "../../cmd/workarounds", ".", "../format"}

// TestTheChecksUseOnlyTheStandardLibraryWriteNothingAndStartOnlyGit reads the checks' own source: any repository can
// run them with go run only while every import is the standard library's or the module's shared packages; they call
// nothing that writes, and they start no program but git, each value reaching only the command the list names.
func TestTheChecksUseOnlyTheStandardLibraryWriteNothingAndStartOnlyGit(t *testing.T) {
	var started []string
	for _, folder := range guarded {
		names, err := filepath.Glob(filepath.Join(folder, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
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
				shared := path == module+"/internal/repo" || path == module+"/internal/format"
				if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") && !shared {
					t.Errorf("%s imports %s: the checks use the standard library and the shared packages alone", name, path)
				}
			}
			started = append(started, programsStarted(t, name, file)...)
		}
	}
	want := []string{
		`git rev-parse --verify --quiet --end-of-options ref + "^{commit}"`,
		"git --no-lazy-fetch version",
		`git config --list --name-only -z`,
		"git ls-tree -z --end-of-options commit -- name",
		"git cat-file blob --end-of-options object",
		"git rev-parse --show-toplevel",
		"git ls-files -z --deduplicate",
		"git ls-files --stage -z",
	}
	if !slices.Equal(started, want) {
		t.Errorf("programs started = %q, want only %q", started, want)
	}
}

// writing and starting are the standard library's calls that change files or start a program other than through
// exec.Command.
const module = "github.com/zh0platform/commons"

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
			t.Errorf("%s calls %s: the checks change nothing and start git only through exec.Command", name, selector.Sel.Name)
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
