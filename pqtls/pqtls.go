// Package pqtls holds the check that a repository keeps Go's TLS defaults, which negotiate the hybrid post-quantum key
// exchange X25519MLKEM768.
package pqtls

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

type rule int

const (
	ruleName rule = iota + 1
	ruleDefault
	ruleGoLine
	ruleNoGoLine
	ruleCurves
	ruleNoFloor
	ruleMinVersion
	ruleMaxVersion
	ruleParse
	ruleUntracked
	ruleLink
	ruleMissing
	ruleUnreadable
)

// ruleTexts says what each finding means; the go-line and default findings add the version found.
var ruleTexts = map[rule]string{
	ruleName:       "names tlsmlkem, the setting that turns the post-quantum key exchange off",
	ruleDefault:    "GODEBUG defaults from before Go 1.24 turn the post-quantum key exchange off",
	ruleGoLine:     "a go line before Go 1.24 sets GODEBUG defaults that turn the post-quantum key exchange off",
	ruleNoGoLine:   "no go line: Go takes the GODEBUG defaults of Go 1.20, which turn the post-quantum key exchange off",
	ruleCurves:     "CurvePreferences replaces Go's default key exchanges, X25519MLKEM768 first",
	ruleNoFloor:    "a tls.Config without MinVersion: set tls.VersionTLS12 or tls.VersionTLS13",
	ruleMinVersion: "MinVersion is not set to tls.VersionTLS12 or tls.VersionTLS13",
	ruleMaxVersion: "MaxVersion is not set to tls.VersionTLS13, the only version with the post-quantum key exchange",
	ruleParse:      "does not parse as Go",
	ruleUntracked:  "go.mod is not tracked under this root",
	ruleLink:       "is a link: the check reads only regular files",
	ruleMissing:    "is tracked but missing from the work tree",
	ruleUnreadable: "cannot be read",
}

type finding struct {
	path string
	line int // 0 for a finding about the whole file
	rule rule
	// version is the Go minor version a go-line or default finding read, or -1 when there is none to name.
	version int
}

// pqMinor is the first Go minor version whose GODEBUG defaults keep X25519MLKEM768: tlsmlkem has Changed: 24 in
// Go's internal/godebugs/table.go.
const pqMinor = 24

// judge returns the findings of one tracked file, path relative to the root. A Go file is judged by its //go:debug
// directives and its syntax tree; any other file by its bytes.
func judge(name string, content []byte) []finding {
	var found []finding
	add := func(line int, r rule, version int) {
		f := finding{path: name, line: line, rule: r, version: version}
		if !slices.Contains(found, f) {
			found = append(found, f)
		}
	}
	if strings.HasSuffix(name, ".go") {
		judgeGo(name, content, add)
	} else {
		judgeText(content, 1, add)
	}
	if base := path.Base(name); base == "go.mod" || base == "go.work" {
		judgeGoLine(content, add)
	}
	return found
}

// judgeText reports the name tlsmlkem and every default=go1.N before Go 1.24, line by line from first. It works on
// the bytes in place, so no line is too long and nothing is copied.
func judgeText(content []byte, first int, add func(int, rule, int)) {
	number := first
	for line := range bytes.Lines(content) {
		if bytes.Contains(line, []byte("tlsmlkem")) {
			add(number, ruleName, -1)
		}
		for rest := line; ; {
			_, after, ok := bytes.Cut(rest, []byte("default=go1."))
			if !ok {
				break
			}
			if minor, ok := leadingNumber(after); ok && minor < pqMinor {
				add(number, ruleDefault, minor)
			}
			rest = after
		}
		number++
	}
}

// leadingNumber reads the digits that start b; a run too long to read counts as a version far beyond 1.24.
func leadingNumber(b []byte) (int, bool) {
	end := 0
	for end < len(b) && b[end] >= '0' && b[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	number, err := strconv.Atoi(string(b[:end]))
	if err != nil {
		return pqMinor, true
	}
	return number, true
}

// judgeGoLine reports a go.mod or go.work whose go line is before Go 1.24, unreadable or missing.
func judgeGoLine(content []byte, add func(int, rule, int)) {
	number := 0
	for line := range bytes.Lines(content) {
		number++
		text, _, _ := strings.Cut(string(line), "//")
		fields := strings.Fields(text)
		if len(fields) == 0 || fields[0] != "go" {
			continue
		}
		major, minor, _ := strings.Cut(fields[len(fields)-1], ".")
		value, ok := leadingNumber([]byte(minor))
		switch {
		case len(fields) != 2 || major != "1" || !ok:
			add(number, ruleGoLine, -1)
		case value < pqMinor:
			add(number, ruleGoLine, value)
		}
		return
	}
	add(0, ruleNoGoLine, -1)
}

// judgeGo reports the //go:debug directives and the syntax of one Go file; a file that does not parse gives only
// that finding, at the first error's line.
func judgeGo(name string, content []byte, add func(int, rule, int)) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		line := 0
		if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
			line = list[0].Pos.Line
		}
		add(line, ruleParse, -1)
		return
	}
	lineOf := func(node ast.Node) int { return files.PositionFor(node.Pos(), false).Line }
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if rest, ok := strings.CutPrefix(comment.Text, "//go:debug"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
				judgeText([]byte(comment.Text), lineOf(comment), add)
			}
		}
	}
	tlsNames, dotImport := map[string]bool{}, false
	for _, spec := range file.Imports {
		if spec.Path.Value != `"crypto/tls"` {
			continue
		}
		switch {
		case spec.Name == nil:
			tlsNames["tls"] = true
		case spec.Name.Name == ".":
			dotImport = true
		case spec.Name.Name != "_":
			tlsNames[spec.Name.Name] = true
		}
	}
	// tlsName holds for crypto/tls's exported name in an expression: qualified by an import name, or bare under a dot
	// import.
	tlsName := func(expression ast.Expr, names ...string) bool {
		switch e := expression.(type) {
		case *ast.SelectorExpr:
			qualifier, ok := e.X.(*ast.Ident)
			return ok && tlsNames[qualifier.Name] && slices.Contains(names, e.Sel.Name)
		case *ast.Ident:
			return dotImport && slices.Contains(names, e.Name)
		}
		return false
	}
	allowed := map[string][]string{"MinVersion": {"VersionTLS12", "VersionTLS13"}, "MaxVersion": {"VersionTLS13"}}
	versionRule := map[string]rule{"MinVersion": ruleMinVersion, "MaxVersion": ruleMaxVersion}
	production := !strings.HasSuffix(name, "_test.go")
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			if n.Name == "CurvePreferences" {
				add(lineOf(n), ruleCurves, -1)
			}
		case *ast.CompositeLit:
			if n.Type != nil && tlsName(n.Type, "Config") && !slices.ContainsFunc(n.Elts, isKey("MinVersion")) {
				add(lineOf(n), ruleNoFloor, -1)
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && production && versionRule[key.Name] != 0 && !tlsName(n.Value, allowed[key.Name]...) {
				add(lineOf(n), versionRule[key.Name], -1)
			}
		case *ast.AssignStmt:
			for i, target := range n.Lhs {
				field, ok := target.(*ast.SelectorExpr)
				if !ok || !production || versionRule[field.Sel.Name] == 0 {
					continue
				}
				// Only a plain assignment of one allowed value passes: a compound operator changes the value it
				// names, and a call with several results sets a value no reader can see.
				if n.Tok != token.ASSIGN || len(n.Rhs) != len(n.Lhs) || !tlsName(n.Rhs[i], allowed[field.Sel.Name]...) {
					add(lineOf(n), versionRule[field.Sel.Name], -1)
				}
			}
		case *ast.IncDecStmt:
			if field, ok := n.X.(*ast.SelectorExpr); ok && production && versionRule[field.Sel.Name] != 0 {
				add(lineOf(n), versionRule[field.Sel.Name], -1)
			}
		}
		return true
	})
}

// isKey matches a composite literal element that sets the named field.
func isKey(name string) func(ast.Expr) bool {
	return func(element ast.Expr) bool {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		key, ok := pair.Key.(*ast.Ident)
		return ok && key.Name == name
	}
}
