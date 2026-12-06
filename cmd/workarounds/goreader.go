package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	limitSuffixes = []string{"Bound", "Timeout", "Limit", "Max", "Wait"}
	timeUnits     = []string{"Nanosecond", "Microsecond", "Millisecond", "Second", "Minute", "Hour"}
)

// goMarkers reads a Go file: the markers of all its comments, and each package-level constant or variable and each
// inline bound that is a limit without a basis. A generated file is not read; a file that does not parse is one finding at its first error.
func goMarkers(src string) reading {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		line := 1 // the parser's message quotes file text, which the report never prints
		if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
			line = list[0].Pos.Line
		}
		return reading{problems: []problem{{line, parseKind, "the file does not parse; fix it, so its comments and limits can be read"}}}
	}
	if ast.IsGenerated(file) {
		return reading{}
	}
	result := reading{reader: goKind, pkg: file.Name.Name}
	for _, group := range file.Comments {
		found, wrong := blockMarkers(goComment(files, group), false)
		result.markers, result.problems = append(result.markers, found...), append(result.problems, wrong...)
	}
	timeName := importName(file, "time")
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && (gen.Tok == token.CONST || gen.Tok == token.VAR) {
			judgeDeclaration(&result, files, gen, timeName)
		}
	}
	bounds := inlineBounds(file, timeName, importName(file, "context"))
	lines := strings.Split(src, "\n")
	for _, bound := range bounds {
		line := files.PositionFor(bound.at, false).Line
		result.judgeLimit("the inline bound of "+bound.call, line, lineComment(files, file.Comments, lines, line))
	}
	return result
}

// inlineBound is a duration expression passed inline as a bound, and the call or field that takes it.
type inlineBound struct {
	call string
	at   token.Pos
}

// inlineBounds finds duration expressions written in place as a bound: passed to context.WithTimeout(Cause),
// time.After or time.NewTimer, to context.WithDeadline(Cause) as time.Now().Add(<duration>), or set as a Timeout field
// (an http.Client's, a net.Dialer's) in a literal or by assignment. A bound held by a package-level name is judged where the name
// is declared; a `<-time.After(d)` statement is a pause, not a bound, while the same receive as a select case bounds the
// other cases.
func inlineBounds(file *ast.File, timeName, contextName string) []inlineBound {
	var bounds []inlineBound
	isDuration := func(expr ast.Expr) bool {
		ok, timed := durationExpr(expr, timeName)
		return ok && timed
	}
	cases := map[ast.Stmt]bool{}
	pauses := map[*ast.CallExpr]bool{}
	keys := map[*ast.KeyValueExpr]bool{}       // a map's or an array's literal keys are no fields
	elided := map[*ast.CompositeLit]ast.Expr{} // the type an inner literal leaves out
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CommClause:
			cases[n.Comm] = true
		case *ast.ExprStmt:
			// `<-time.After(d)` on its own waits for nothing but the time: a pause, as time.Sleep, not a bound.
			if receive, ok := ast.Unparen(n.X).(*ast.UnaryExpr); ok && receive.Op == token.ARROW && !cases[n] {
				if call, ok := ast.Unparen(receive.X).(*ast.CallExpr); ok && isTimeName(call.Fun, timeName, "After") {
					pauses[call] = true
				}
			}
		case *ast.CallExpr:
			if pauses[n] {
				break
			}
			for _, call := range []struct {
				pkg, name, label string
				arg              int
			}{{contextName, "WithTimeout", "context.WithTimeout", 1}, {contextName, "WithTimeoutCause", "context.WithTimeoutCause", 1},
				{timeName, "After", "time.After", 0}, {timeName, "NewTimer", "time.NewTimer", 0}} {
				if isTimeName(n.Fun, call.pkg, call.name) && len(n.Args) > call.arg && isDuration(n.Args[call.arg]) {
					bounds = append(bounds, inlineBound{call.label, n.Pos()})
				}
			}
			for _, name := range []string{"WithDeadline", "WithDeadlineCause"} {
				if !isTimeName(n.Fun, contextName, name) || len(n.Args) < 2 {
					continue
				}
				if add, ok := n.Args[1].(*ast.CallExpr); ok && len(add.Args) == 1 && isDuration(add.Args[0]) {
					if selector, ok := add.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "Add" {
						if now, ok := selector.X.(*ast.CallExpr); ok && isTimeName(now.Fun, timeName, "Now") {
							bounds = append(bounds, inlineBound{"context." + name, n.Pos()})
						}
					}
				}
			}
		case *ast.CompositeLit:
			typed := n.Type
			if typed == nil {
				typed = elided[n]
			}
			var element ast.Expr // a map's or an array's element type; nil for a struct
			switch typed := typed.(type) {
			case *ast.MapType:
				element = typed.Value
			case *ast.ArrayType:
				element = typed.Elt
			}
			if element == nil {
				break
			}
			if star, ok := element.(*ast.StarExpr); ok {
				element = star.X
			}
			for _, value := range n.Elts {
				if pair, ok := value.(*ast.KeyValueExpr); ok {
					keys[pair], value = true, pair.Value
				}
				if literal, ok := value.(*ast.CompositeLit); ok && literal.Type == nil {
					elided[literal] = element
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Timeout" && !keys[n] && isDuration(n.Value) {
				bounds = append(bounds, inlineBound{"the Timeout field", n.Pos()})
			}
		case *ast.AssignStmt:
			for index, target := range n.Lhs {
				if field, ok := target.(*ast.SelectorExpr); ok && field.Sel.Name == "Timeout" && len(n.Rhs) == len(n.Lhs) && isDuration(n.Rhs[index]) {
					bounds = append(bounds, inlineBound{"the Timeout field", target.Pos()})
				}
			}
		}
		return true
	})
	return bounds
}

// lineComment is the comment attached to a line inside a function: the comment group ending on the line above that
// stands on lines of its own (only blanks before and after it), and the comments that start on the line itself.
func lineComment(files *token.FileSet, groups []*ast.CommentGroup, lines []string, line int) []textLine {
	var comment []textLine
	for _, group := range groups {
		start, end := files.PositionFor(group.Pos(), false), files.PositionFor(group.End(), false)
		own := strings.TrimSpace(lines[start.Line-1][:start.Column-1]+lines[end.Line-1][end.Column-1:]) == ""
		if own && end.Line == line-1 || start.Line == line {
			comment = append(comment, goComment(files, group)...)
		}
	}
	return comment
}

// judgeDeclaration judges each limit among the names of a declaration's specifications into the reading. A
// constant that repeats the expression above it is judged with that expression and type; only a specification's own
// comment is attached, and a declaration's comment only when it has no parentheses. A limit not marked as a workaround
// whose value is a margin's shape is kept as a candidate.
func judgeDeclaration(result *reading, files *token.FileSet, gen *ast.GenDecl, timeName string) {
	var declared ast.Expr
	var values []ast.Expr
	for _, s := range gen.Specs {
		spec, _ := s.(*ast.ValueSpec)
		inherits := gen.Tok == token.CONST && spec.Type == nil && spec.Values == nil
		if !inherits {
			declared, values = spec.Type, spec.Values
		}
		comment := slices.Concat(goComment(files, spec.Doc), goComment(files, spec.Comment))
		if !gen.Lparen.IsValid() {
			comment = slices.Concat(goComment(files, gen.Doc), comment)
		}
		for index, name := range spec.Names {
			var value ast.Expr
			if len(values) == len(spec.Names) {
				value = values[index]
			}
			if name.Name == "_" || !isLimit(gen.Tok, name.Name, declared, value, inherits, timeName) {
				continue
			}
			line := files.PositionFor(name.Pos(), false).Line
			result.declared = append(result.declared, name.Name)
			if result.judgeLimit(name.Name, line, comment) {
				continue
			}
			if operand := marginOperand(value, timeName); operand != "" {
				result.margins = append(result.margins, margin{line, name.Name, operand})
			}
		}
	}
}

// scopedName is a name declared in a Go package: its folder, package clause name and name.
type scopedName struct{ folder, pkg, name string }

// candidate is a margin found in a file: a margin when its operand is a counted limit of the file's package.
type candidate struct {
	path    string
	line    int
	name    string
	operand scopedName
}

// addPackage keeps what a Go file declares and its margin candidates in the report, scoped by folder and package.
func (r *report) addPackage(name string, read reading) {
	folder := path.Dir(name)
	for _, declared := range read.declared {
		r.declared[scopedName{folder, read.pkg, declared}] = true
	}
	for _, m := range read.margins {
		r.candidates = append(r.candidates, candidate{name, m.line, m.name, scopedName{folder, read.pkg, m.operand}})
	}
}

// resolveMargins adds a finding for each candidate whose operand is a counted limit of its package, once every file is
// read.
func (r *report) resolveMargins() {
	for _, c := range r.candidates {
		if r.declared[c.operand] {
			r.problems = append(r.problems, entry{c.path, c.line, marginKind, fmt.Sprintf("%s is %s plus or minus a number, "+
				"a margin on a limit of the same package; use %s itself, or give %s a value and basis of its own, or mark it %s",
				c.name, c.operand.name, c.operand.name, c.name, oneForm)})
		}
	}
}

// marginOperand returns the one bare name of a value that is a sum, read left to right with + and -, of that name and
// at least one literal (a duration expression without names), parentheses around the value and each term removed; else
// "".
func marginOperand(value ast.Expr, timeName string) string {
	var terms []ast.Expr
	sum := ast.Unparen(value)
	for {
		binary, ok := sum.(*ast.BinaryExpr)
		if !ok || binary.Op != token.ADD && binary.Op != token.SUB {
			break
		}
		terms, sum = append(terms, ast.Unparen(binary.Y)), ast.Unparen(binary.X)
	}
	if len(terms) == 0 {
		return ""
	}
	terms = append(terms, sum)
	operand := ""
	for _, term := range terms {
		if name, ok := term.(*ast.Ident); ok && operand == "" {
			operand = name.Name
		} else if literal, _ := durationExpr(term, timeName); !literal {
			return ""
		}
	}
	return operand
}

// mentionsIota reports whether an expression names iota.
func mentionsIota(value ast.Expr) bool {
	found := false
	if value != nil {
		ast.Inspect(value, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.SelectorExpr: // a field named iota is no enumeration
				found = found || mentionsIota(node.X)
				return false
			case *ast.Ident:
				found = found || node.Name == "iota"
			}
			return true
		})
	}
	return found
}

// isLimit reports whether a name is a limit: typed time.Duration, valued by a duration expression, or, for a
// constant, named with one of the suffixes in exactly their case and not valued by a text that is no number or
// duration (a code such as "ADMISSION_LIMIT" is no limit; "240" and "30s" are). A constant that inherits a value
// naming iota is an enumeration's member, no limit.
func isLimit(tok token.Token, name string, declared, value ast.Expr, inherited bool, timeName string) bool {
	if inherited && mentionsIota(value) {
		return false
	}
	if isTimeName(declared, timeName, "Duration") {
		return true
	}
	if ok, timed := durationExpr(value, timeName); ok && timed {
		return true
	}
	return tok == token.CONST && !isWord(value) &&
		slices.ContainsFunc(limitSuffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

// isWord reports whether an expression is a string literal whose text reads as neither a number nor a duration.
func isWord(expr ast.Expr) bool {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return false
	}
	text, err := strconv.Unquote(literal.Value)
	if err != nil {
		return false
	}
	_, number := strconv.ParseFloat(text, 64)
	_, duration := time.ParseDuration(text)
	return number != nil && duration != nil
}

// durationExpr reports whether an expression is built only from numbers, time units, time.Duration conversions of
// such expressions, parentheses, signs and arithmetic, and whether a time part is among them.
func durationExpr(expr ast.Expr, timeName string) (ok, timed bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		return e.Kind == token.INT || e.Kind == token.FLOAT, false
	case *ast.ParenExpr:
		return durationExpr(e.X, timeName)
	case *ast.UnaryExpr:
		ok, timed := durationExpr(e.X, timeName)
		return ok && (e.Op == token.ADD || e.Op == token.SUB), timed
	case *ast.BinaryExpr:
		left, leftTimed := durationExpr(e.X, timeName)
		right, rightTimed := durationExpr(e.Y, timeName)
		arithmetic := slices.Contains([]token.Token{token.ADD, token.SUB, token.MUL, token.QUO, token.REM}, e.Op)
		return left && right && arithmetic, leftTimed || rightTimed
	case *ast.SelectorExpr:
		unit := slices.ContainsFunc(timeUnits, func(unit string) bool { return isTimeName(e, timeName, unit) })
		return unit, unit
	case *ast.CallExpr:
		if isTimeName(e.Fun, timeName, "Duration") && len(e.Args) == 1 {
			ok, _ := durationExpr(e.Args[0], timeName)
			return ok, ok
		}
	}
	return false, false
}

// isTimeName reports whether expr is the time package's name, as the file imports it, selecting name.
func isTimeName(expr ast.Expr, timeName, name string) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == timeName && selector.Sel.Name == name
}

// importName returns the name a file uses for an imported path (its last element unless renamed), or "" when it does
// not import it.
func importName(file *ast.File, importPath string) string {
	for _, spec := range file.Imports {
		if unquoted, _ := strconv.Unquote(spec.Path.Value); unquoted == importPath {
			if spec.Name != nil {
				return spec.Name.Name
			}
			return path.Base(importPath)
		}
	}
	return ""
}

// goComment gives a comment group's lines without their markers: `//` and repeated slashes, or a block's `/*`, `*/`
// and leading `*`.
func goComment(files *token.FileSet, group *ast.CommentGroup) []textLine {
	if group == nil {
		return nil
	}
	var lines []textLine
	for _, comment := range group.List {
		start := files.PositionFor(comment.Pos(), false).Line
		if text, line := strings.CutPrefix(comment.Text, "//"); line {
			lines = append(lines, textLine{number: start, text: strings.TrimSpace(strings.TrimLeft(text, "/"))})
			continue
		}
		body := strings.TrimSuffix(strings.TrimPrefix(comment.Text, "/*"), "*/")
		for index, text := range strings.Split(body, "\n") {
			lines = append(lines, textLine{number: start + index, text: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "*"))})
		}
	}
	return lines
}
