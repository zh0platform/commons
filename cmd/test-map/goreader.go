package main

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// goLine is one `go <level>: <tags>` line of the declaration block: the build tags one test suite passes.
type goLine struct {
	level string
	tags  []string
}

// isGoTestFile reports whether the Go tool would read a tracked path as a test file of some package: a `_test.go`
// file outside folders named testdata or vendor, with no folder or file name starting with `.` or `_`.
func isGoTestFile(file string) bool {
	if !strings.HasSuffix(file, "_test.go") {
		return false
	}
	for segment := range strings.SplitSeq(file, "/") {
		if segment == "testdata" || segment == "vendor" || strings.HasPrefix(segment, ".") || strings.HasPrefix(segment, "_") {
			return false
		}
	}
	return true
}

// goLevel returns the level of the first `go` line whose suite builds the file, or "" when none does. The build
// context is fixed rather than taken from the host, so the same map places files alike on every machine: linux,
// amd64, cgo off, the running Go's release tags, and no tool or experiment tags (a Mac's default context would
// add arm64 ones). A constraint the Go tool cannot parse is returned as the error.
func goLevel(lines []goLine, file string, src []byte) (string, error) {
	for _, line := range lines {
		context := build.Context{
			GOOS:        "linux",
			GOARCH:      "amd64",
			Compiler:    "gc",
			BuildTags:   line.tags,
			ReleaseTags: build.Default.ReleaseTags,
			JoinPath:    path.Join,
			OpenFile: func(string) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(src)), nil
			},
		}
		builds, err := context.MatchFile(path.Dir(file), path.Base(file))
		if err != nil {
			return "", err
		}
		if builds {
			return line.level, nil
		}
	}
	return "", nil
}

// goTests lists the file's tests and fuzz targets as the Go tool does: top-level functions without a receiver whose
// name is Test or Fuzz alone or followed by a rune that is not lower-case, with one parameter `*T` (`*F` for Fuzz),
// however the testing package is named, no results and no type parameters. `TestMain(*testing.T)` is a test;
// `TestMain(*testing.M)` is not. A misdeclared test is not listed: `go test` itself fails on it.
func goTests(file string, src []byte) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var tests []string
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil || function.Type.TypeParams.NumFields() > 0 {
			continue
		}
		name := function.Name.Name
		switch {
		case hasTestPrefix(name, "Test") && takesOnePointerTo(function, "T"):
			tests = append(tests, name)
		case hasTestPrefix(name, "Fuzz") && takesOnePointerTo(function, "F"):
			tests = append(tests, name)
		}
	}
	return tests, nil
}

func hasTestPrefix(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(next)
}

func takesOnePointerTo(function *ast.FuncDecl, typeName string) bool {
	parameters := function.Type.Params.List
	if function.Type.Results.NumFields() > 0 || len(parameters) != 1 || len(parameters[0].Names) > 1 {
		return false
	}
	pointer, ok := parameters[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch target := pointer.X.(type) {
	case *ast.Ident:
		return target.Name == typeName
	case *ast.SelectorExpr:
		return target.Sel.Name == typeName
	}
	return false
}
