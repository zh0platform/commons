package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/zh0platform/commons/internal/format"
)

// limitLine is a limit a line reader found: its printed name, its line and the comment text on that line.
type limitLine struct {
	name     string
	line     int
	trailing string
}

var (
	dartConst       = regexp.MustCompile(`^(?:const|\s+static\s+const)\s+(?:[\w<>?]+\s+)?(\w+)\s*=\s*(?:const\s+)?Duration\(`)
	dartInline      = regexp.MustCompile(`(\.timeout|\bFuture\.delayed|\bTimer)\(\s*(?:const\s+)?Duration\(|\b(\w*(?:timeout|Timeout|limit|Limit):)\s*(?:const\s+)?Duration\(`)
	typeScriptConst = regexp.MustCompile(`^(?:export\s+)?const\s+([A-Za-z_$][\w$]*)\s*(?::\s*[^=]+)?=\s*(.+?)\s*(?:as\s+const)?\s*;?\s*$`)
	typeScriptToken = regexp.MustCompile(`^\s*(\d[\d_]*(?:\.\d+)?(?:[eE][+-]?\d+)?|[A-Za-z_$][\w$]*|[-+*/%()])`)
	upperSnake      = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	typeScriptTests = regexp.MustCompile(`\.(test|spec)\.tsx?$`)
	workflowTimeout = regexp.MustCompile(`^\s*(?:-\s+)?timeout-minutes:(.*)$`)
	limitWords      = []string{"BOUND", "TIMEOUT", "LIMIT", "MAX", "MIN", "WAIT", "DELAY", "INTERVAL", "WINDOW", "AFTER"}
	testFolders     = []string{"__tests__", "e2e", "test", "tests"}
)

// textMarkers reads a file that is not Go: the markers of its comments or prose, and the limits its line reader
// judges. fileLines are the repository's declared test levels, which leave TypeScript test files unread.
func textMarkers(name, text string, fileLines []format.FileLine) reading {
	markers, problems := fileMarkers(name, text)
	lines := format.Lines(text)
	var limits []limitLine
	var reader kind
	switch ext := path.Ext(name); {
	case ext == ".dart":
		limits, reader = dartLimits(lines), dartKind
	case (ext == ".ts" || ext == ".tsx") && !typeScriptTest(name, fileLines):
		limits, reader = typeScriptLimits(lines), typeScriptKind
	case (ext == ".yml" || ext == ".yaml") && path.Dir(name) == ".github/workflows":
		limits, reader = workflowLimits(lines), workflowKind
	}
	found, wrong := judgeLines(lines, limits, reader)
	return reading{markers: append(markers, found...), problems: append(problems, wrong...), reader: reader, limits: len(limits)}
}

// judgeLines judges each limit by its attached comment: the comment block directly above (annotation lines between
// them skipped) and the comment on its line, whose markers are listed here because the block scan reads no comment
// after code.
func judgeLines(lines []string, limits []limitLine, reader kind) ([]marker, []problem) {
	if len(limits) == 0 {
		return nil, nil
	}
	above := map[int][]textLine{}
	for _, block := range commentBlocks(lines, false) {
		above[block[len(block)-1].number] = block
	}
	var markers []marker
	var problems []problem
	listed := map[int]bool{} // a line's own comment is listed once, however many limits the line holds
	for _, limit := range limits {
		end := limit.line - 1
		for end > 0 && strings.HasPrefix(strings.TrimSpace(lines[end-1]), "@") {
			end--
		}
		comment := above[end]
		if limit.trailing != "" {
			own := []textLine{{number: limit.line, text: limit.trailing}}
			if !listed[limit.line] {
				found, wrong := blockMarkers(own, false)
				markers, problems = append(markers, found...), append(problems, wrong...)
				listed[limit.line] = true
			}
			comment = append(slices.Clone(comment), own...)
		}
		if wrong := judge(reader, limit.name, limit.line, comment); wrong != nil {
			problems = append(problems, *wrong)
		}
	}
	return markers, problems
}

// dartLimits finds Duration constants, a column-0 `const` or an indented `static const` valued `Duration(...)`, and
// inline bounds, a `Duration(...)` passed to `.timeout(`, `Future.delayed(` or `Timer(` or as a named argument ending in
// timeout or limit, in code: not in strings or comments.
func dartLimits(lines []string) []limitLine {
	code, comments := dartCode(lines)
	var limits []limitLine
	for index, line := range code {
		if found := dartConst.FindStringSubmatch(line); found != nil {
			limits = append(limits, limitLine{found[1], index + 1, comments[index]})
			continue
		}
		for _, found := range dartInline.FindAllStringSubmatch(line, -1) {
			limits = append(limits, limitLine{"the inline bound of " + found[1] + found[2], index + 1, comments[index]})
		}
	}
	return limits
}

// dartCode reads strings and comments together, so a quote in a comment opens no string and a comment leader in a
// string starts no comment. It returns each line's code, with string contents blanked, and its comments' text.
func dartCode(lines []string) (code, comments []string) {
	quote, depth := "", 0 // the open string's quote; how many block comments are open (Dart nests them)
	for _, line := range lines {
		var text, note strings.Builder
		for at := 0; at < len(line); {
			rest := line[at:]
			switch {
			case depth > 0 && strings.HasPrefix(rest, "*/"):
				depth, at = depth-1, at+2
				note.WriteByte(' ')
			case strings.HasPrefix(rest, "/*") && quote == "":
				depth, at = depth+1, at+2
			case depth > 0:
				note.WriteByte(line[at])
				at++
			case quote != "" && rest[0] == '\\' && len(rest) > 1:
				text.WriteString("  ")
				at += 2
			case quote != "" && strings.HasPrefix(rest, quote):
				text.WriteString(quote)
				at, quote = at+len(quote), ""
			case quote != "":
				text.WriteByte(' ')
				at++
			case strings.HasPrefix(rest, "//"):
				note.WriteString(strings.TrimLeft(rest, "/"))
				at = len(line)
			case strings.HasPrefix(rest, "'''") || strings.HasPrefix(rest, `"""`):
				quote, at = rest[:3], at+3
				text.WriteString(quote)
			case rest[0] == '\'' || rest[0] == '"':
				quote, at = rest[:1], at+1
				text.WriteString(quote)
			default:
				text.WriteByte(line[at])
				at++
			}
		}
		if len(quote) == 1 {
			quote = "" // a single-quoted string ends with its line
		}
		code, comments = append(code, text.String()), append(comments, strings.TrimSpace(note.String()))
	}
	return code, comments
}

// typeScriptLimits finds column-0 constants with a limit's name and a numeric value: numbers, arithmetic and
// constants already found numeric above in the file.
func typeScriptLimits(lines []string) []limitLine {
	inComment := commentLines(lines)
	var limits []limitLine
	numeric := map[string]bool{}
	for index, line := range lines {
		code, trailing := trailingComment(line, "//", "/*")
		found := typeScriptConst.FindStringSubmatch(code)
		if inComment[index+1] || found == nil || !numericValue(found[2], numeric) {
			continue
		}
		numeric[found[1]] = true
		last := found[1][strings.LastIndex(found[1], "_")+1:]
		if upperSnake.MatchString(found[1]) && (found[1] == "WATCHDOG" || slices.Contains(limitWords, last)) {
			limits = append(limits, limitLine{found[1], index + 1, trailing})
		}
	}
	return limits
}

// commentLines returns the numbers of the lines that are comments, by commentBlocks' rule.
func commentLines(lines []string) map[int]bool {
	inComment := map[int]bool{}
	for _, block := range commentBlocks(lines, false) {
		for _, line := range block {
			inComment[line.number] = true
		}
	}
	return inComment
}

// trailingComment splits a line at the earliest of the leaders it holds into the code before it and the text of its
// comments: a `/*` comment ends at its `*/`, and a comment after it adds its text.
func trailingComment(line string, leaders ...string) (string, string) {
	at, first := len(line), ""
	for _, leader := range leaders {
		if index := strings.Index(line, leader); index >= 0 && index < at {
			at, first = index, leader
		}
	}
	if first == "" {
		return line, ""
	}
	comment, after := line[at+len(first):], ""
	if first == "/*" {
		comment, after, _ = strings.Cut(comment, "*/")
		_, after = trailingComment(after, leaders...)
	}
	return line[:at], strings.TrimSpace(strings.TrimSpace(strings.TrimLeft(comment, first[len(first)-1:])) + " " + after)
}

// numericValue reports whether a value is only numbers, arithmetic, parentheses and names in numeric.
func numericValue(value string, numeric map[string]bool) bool {
	for rest := strings.TrimSpace(value); rest != ""; rest = strings.TrimSpace(rest) {
		token := typeScriptToken.FindStringSubmatch(rest)
		if token == nil {
			return false
		}
		if first := token[1][0]; (first == '_' || first == '$' || unicode.IsLetter(rune(first))) && !numeric[token[1]] {
			return false
		}
		rest = rest[len(token[0]):]
	}
	return value != ""
}

// typeScriptTest reports whether a TypeScript file is a test file: by its name or a folder on its path, or because a
// declared test level places it (format.Levels, as test-map places files).
func typeScriptTest(file string, fileLines []format.FileLine) bool {
	folders := strings.Split(path.Dir(file), "/")
	return typeScriptTests.MatchString(file) || slices.ContainsFunc(testFolders, func(folder string) bool { return slices.Contains(folders, folder) }) ||
		len(format.Levels(fileLines, file)) > 0
}

// workflowLimits finds `timeout-minutes:` lines with a value that is no `${{ }}` expression.
func workflowLimits(lines []string) []limitLine {
	var limits []limitLine
	for index, line := range lines {
		found := workflowTimeout.FindStringSubmatch(line)
		if found == nil {
			continue
		}
		value, trailing := trailingComment(found[1], "#")
		if value = strings.Trim(strings.TrimSpace(value), `'"`); value != "" && !strings.HasPrefix(value, "${{") {
			limits = append(limits, limitLine{"timeout-minutes", index + 1, trailing})
		}
	}
	return limits
}
