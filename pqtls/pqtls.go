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
	"go/version"
	"path"
	"slices"
	"strings"
)

// rule is what a finding means, as the report prints it.
type rule string

const (
	ruleName       rule = "names tlsmlkem, the setting that turns the post-quantum key exchange off"
	ruleDefault    rule = "GODEBUG defaults from before Go 1.24 turn the post-quantum key exchange off"
	ruleGoLine     rule = "a go line before Go 1.24 sets GODEBUG defaults that turn the post-quantum key exchange off"
	ruleNoGoLine   rule = "no go line: Go takes the GODEBUG defaults of Go 1.20, which turn the post-quantum key exchange off"
	ruleCurves     rule = "CurvePreferences replaces Go's default curves, X25519MLKEM768 first"
	ruleNoFloor    rule = "a tls.Config without MinVersion: set tls.VersionTLS12 or tls.VersionTLS13"
	ruleMinVersion rule = "MinVersion is not set to tls.VersionTLS12 or tls.VersionTLS13"
	ruleMaxVersion rule = "MaxVersion is not set to tls.VersionTLS13, the only version with the post-quantum key exchange"
	ruleParse      rule = "does not parse as Go"
	ruleUntracked  rule = "go.mod is not tracked under this root"
	ruleLink       rule = "is a link: the check reads only regular files"
	ruleMissing    rule = "is tracked but missing from the work tree"
	ruleUnreadable rule = "cannot be read"
)

type finding struct {
	path string
	line int // 0 for a finding about the whole file
	rule rule
}

// pqVersion is the first Go whose GODEBUG defaults keep X25519MLKEM768: tlsmlkem has Changed: 24 in Go's
// internal/godebugs/table.go.
const pqVersion = "go1.24"

// versionFields are the tls.Config fields judged outside tests, with the values each may take.
var versionFields = map[string]struct {
	rule    rule
	allowed []string
}{
	"MinVersion": {ruleMinVersion, []string{"VersionTLS12", "VersionTLS13"}},
	"MaxVersion": {ruleMaxVersion, []string{"VersionTLS13"}},
}

// judge returns the findings of one tracked file, path relative to the root, each once. A Go file is judged by its
// //go:debug directives and its syntax tree, and outside tests also by its bytes for the name; any other file by its
// bytes.
func judge(name string, content []byte) []finding {
	var found []finding
	add := func(line int, r rule) {
		if f := (finding{name, line, r}); !slices.Contains(found, f) {
			found = append(found, f)
		}
	}
	if strings.HasSuffix(name, ".go") {
		if !strings.HasSuffix(name, "_test.go") { // the name only: Go code is read for default=go1.N in its directives
			judgeText(content, 1, func(line int, r rule) {
				if r == ruleName {
					add(line, r)
				}
			})
		}
		judgeGo(name, content, add)
	} else {
		judgeText(content, 1, add)
	}
	if base := path.Base(name); base == "go.mod" || base == "go.work" {
		judgeGoLine(content, add)
	}
	return found
}

// judgeText reports the name tlsmlkem and every default=go1.N before Go 1.24, line by line from first, on the bytes in
// place, so no line is too long.
func judgeText(content []byte, first int, add func(int, rule)) {
	number := first
	for line := range bytes.Lines(content) {
		if bytes.Contains(line, []byte("tlsmlkem")) {
			add(number, ruleName)
		}
		for rest := line; ; {
			_, after, ok := bytes.Cut(rest, []byte("default="))
			if !ok {
				break
			}
			end := bytes.IndexFunc(after, func(r rune) bool { return r != '.' && ('0' > r || r > '9') && ('a' > r || r > 'z') })
			if end < 0 {
				end = len(after)
			}
			if old(string(after[:end])) {
				add(number, ruleDefault)
			}
			rest = after
		}
		number++
	}
}

// old holds for a Go version, such as go1.23, before Go 1.24.
func old(goVersion string) bool {
	return version.IsValid(goVersion) && version.Compare(goVersion, pqVersion) < 0
}

// judgeGoLine reports a go.mod or go.work whose go line is before Go 1.24, or that has none.
func judgeGoLine(content []byte, add func(int, rule)) {
	number := 0
	for line := range bytes.Lines(content) {
		number++
		if fields := strings.Fields(string(line)); len(fields) >= 2 && fields[0] == "go" {
			if old("go" + fields[1]) {
				add(number, ruleGoLine)
			}
			return
		}
	}
	add(0, ruleNoGoLine)
}

// judgeGo reports the //go:debug directives and the syntax of one Go file; a file that does not parse gives only
// that finding, at the first error's line.
func judgeGo(name string, content []byte, add func(int, rule)) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		line := 0
		if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
			line = list[0].Pos.Line
		}
		add(line, ruleParse)
		return
	}
	lineOf := func(node ast.Node) int { return files.PositionFor(node.Pos(), false).Line }
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if directive, ok := ast.ParseDirective(comment.Slash, comment.Text); ok && directive.Tool == "go" && directive.Name == "debug" {
				judgeText([]byte(directive.Args), lineOf(comment), add)
			}
		}
	}
	tlsNames := map[string]bool{}
	for _, spec := range file.Imports {
		if spec.Path.Value == `"crypto/tls"` {
			name := "tls" // a dot or blank import gives a name no selector uses
			if spec.Name != nil {
				name = spec.Name.Name
			}
			tlsNames[name] = true
		}
	}
	// tlsName holds for one of crypto/tls's exported names, qualified by the file's name for the package.
	tlsName := func(expression ast.Expr, names ...string) bool {
		selector, ok := expression.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		qualifier, ok := selector.X.(*ast.Ident)
		return ok && tlsNames[qualifier.Name] && slices.Contains(names, selector.Sel.Name)
	}
	production := !strings.HasSuffix(name, "_test.go")
	// setVersion judges a version field set outside tests; a nil value is one no reader can see.
	setVersion := func(node ast.Node, field string, value ast.Expr) {
		if judged, ok := versionFields[field]; ok && production && (value == nil || !tlsName(value, judged.allowed...)) {
			add(lineOf(node), judged.rule)
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			if n.Name == "CurvePreferences" {
				add(lineOf(n), ruleCurves)
			}
		case *ast.CompositeLit:
			if tlsName(n.Type, "Config") && !slices.ContainsFunc(n.Elts, setsMinVersion) {
				add(lineOf(n), ruleNoFloor)
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok {
				setVersion(n, key.Name, n.Value)
			}
		case *ast.AssignStmt:
			for i, target := range n.Lhs {
				if field, ok := target.(*ast.SelectorExpr); ok {
					var value ast.Expr // a compound operator or a call with several results sets no value the reader sees
					if n.Tok == token.ASSIGN && len(n.Rhs) == len(n.Lhs) {
						value = n.Rhs[i]
					}
					setVersion(n, field.Sel.Name, value)
				}
			}
		}
		return true
	})
}

// setsMinVersion matches a composite literal element that sets MinVersion.
func setsMinVersion(element ast.Expr) bool {
	pair, ok := element.(*ast.KeyValueExpr)
	if !ok {
		return false
	}
	key, ok := pair.Key.(*ast.Ident)
	return ok && key.Name == "MinVersion"
}
