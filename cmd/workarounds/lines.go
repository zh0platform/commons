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
	lines := format.Lines(text)
	marked := text
	var limits []limitLine
	var reader kind
	switch ext := path.Ext(name); {
	case ext == ".dart":
		limits, lines = dartLimits(lines) // Dart's markers and limits are read on its code view
		marked, reader = strings.Join(lines, "\n"), dartKind
	case (ext == ".ts" || ext == ".tsx") && !typeScriptTest(name, fileLines):
		limits, reader = typeScriptLimits(lines), typeScriptKind
	case (ext == ".yml" || ext == ".yaml") && path.Dir(name) == ".github/workflows":
		limits, reader = workflowLimits(lines), workflowKind
	}
	markers, problems := fileMarkers(name, marked)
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
// timeout or limit, in code: not in strings or comments. It also returns the lines the limits are judged on: each
// line's code with its comments as one line comment, so a note-like line inside a string or a comment is no note.
func dartLimits(lines []string) ([]limitLine, []string) {
	var limits []limitLine
	view := make([]string, len(lines))
	for index, line := range dartCode(lines) {
		view[index] = line.code
		if line.commented {
			view[index] += " // " + line.note
		}
		if found := dartConst.FindStringSubmatch(line.code); found != nil {
			limits = append(limits, limitLine{found[1], index + 1, line.note})
			continue
		}
		for _, found := range dartInline.FindAllStringSubmatch(line.code, -1) {
			limits = append(limits, limitLine{"the inline bound of " + found[1] + found[2], index + 1, line.note})
		}
	}
	return limits, view
}

// dartLine is one line as dartCode reads it: its code, string contents blanked and comments removed, and the text of
// its comments.
type dartLine struct {
	code, note string
	commented  bool // the line holds a comment or a part of one, perhaps without text
}

// dartFrame is an open string or, inside a string, an open `${...}` interpolation, whose code may hold strings again.
type dartFrame struct {
	quote  string // the string's quote; empty for an interpolation
	raw    bool   // an `r` string: no escapes, no interpolation
	braces int    // the braces open inside an interpolation
}

// dartCode reads Dart's strings and comments by its lexical rules: single, triple and raw strings, escapes, `${...}`
// interpolations (code, holding strings of their own) and nesting block comments. A quote in a comment opens no
// string, a comment leader in a string starts no comment.
func dartCode(lines []string) []dartLine {
	var scan dartScan
	read := make([]dartLine, 0, len(lines))
	for _, line := range lines {
		read = append(read, scan.line(line))
	}
	return read
}

// dartScan is dartCode's state, carried from line to line, and the line being read.
type dartScan struct {
	open       []dartFrame // innermost last; empty in plain code
	depth      int         // the block comments open
	code, note strings.Builder
	commented  bool
}

// line reads one line in the state the lines above left, each offset by the reader of its lexical state.
func (s *dartScan) line(line string) dartLine {
	s.code.Reset()
	s.note.Reset()
	s.commented = s.depth > 0
	at := 0
	if s.depth > 0 { // a block comment's line: its leading blanks and stars are no text
		at = len(line) - len(strings.TrimLeft(line, " \t"))
		at += leadingStars(line[at:])
	}
	for at < len(line) {
		switch {
		case s.depth > 0:
			at = s.inComment(line, at)
		case len(s.open) > 0 && s.open[len(s.open)-1].quote != "":
			at = s.inString(line, at)
		default:
			at = s.inCode(line, at)
		}
	}
	for len(s.open) > 0 && len(s.open[len(s.open)-1].quote) == 1 {
		s.open = s.open[:len(s.open)-1] // a single-quoted string ends with its line
	}
	return dartLine{s.code.String(), strings.TrimSpace(s.note.String()), s.commented}
}

// inComment reads at an offset inside a block comment and returns the offset after what it read.
func (s *dartScan) inComment(line string, at int) int {
	rest := line[at:]
	switch {
	case strings.HasPrefix(rest, "*/"):
		s.depth--
		s.note.WriteByte(' ')
		if s.depth == 0 && s.code.Len() > 0 && !strings.HasSuffix(s.code.String(), " ") {
			s.code.WriteByte(' ') // `const/* x */wait` is two words
		}
		return at + 2
	case strings.HasPrefix(rest, "/*"):
		s.depth++
		return at + 2
	}
	s.note.WriteByte(rest[0])
	return at + 1
}

// inString reads at an offset inside the innermost open string, blanking its contents.
func (s *dartScan) inString(line string, at int) int {
	rest, top := line[at:], s.open[len(s.open)-1]
	switch {
	case !top.raw && rest[0] == '\\' && len(rest) > 1:
		s.code.WriteString("  ")
		return at + 2
	case strings.HasPrefix(rest, top.quote):
		s.code.WriteString(top.quote)
		s.open = s.open[:len(s.open)-1]
		return at + len(top.quote)
	case !top.raw && strings.HasPrefix(rest, "${"):
		s.code.WriteString("${")
		s.open = append(s.open, dartFrame{})
		return at + 2
	}
	s.code.WriteByte(' ')
	return at + 1
}

// inCode reads at an offset in code: plain, or inside an interpolation, whose closing brace returns to its string.
func (s *dartScan) inCode(line string, at int) int {
	rest := line[at:]
	interpolation := len(s.open) > 0
	switch {
	case strings.HasPrefix(rest, "//"):
		s.note.WriteString(strings.TrimLeft(rest, "/"))
		s.commented = true
		return len(line)
	case strings.HasPrefix(rest, "/*"):
		s.depth, s.commented = 1, true
		return at + 2 + leadingStars(rest[2:])
	case interpolation && rest[0] == '{':
		s.open[len(s.open)-1].braces++
	case interpolation && rest[0] == '}' && s.open[len(s.open)-1].braces == 0:
		s.open = s.open[:len(s.open)-1]
	case interpolation && rest[0] == '}':
		s.open[len(s.open)-1].braces--
	default:
		if quote, raw := dartQuote(line, at); quote != "" {
			start := len(quote)
			if raw {
				start++
			}
			s.code.WriteString(rest[:start])
			s.open = append(s.open, dartFrame{quote: quote, raw: raw})
			return at + start
		}
	}
	s.code.WriteByte(rest[0])
	return at + 1
}

// dartQuote is the quote of a string that starts at a line's offset, and whether the string is raw (`r'...'`).
func dartQuote(line string, at int) (string, bool) {
	rest := line[at:]
	raw := rest[0] == 'r' && (at == 0 || !isDartWordByte(line[at-1]))
	if raw {
		rest = rest[1:]
	}
	for _, quote := range []string{"'''", `"""`, "'", `"`} {
		if strings.HasPrefix(rest, quote) {
			return quote, raw
		}
	}
	return "", false
}

// isDartWordByte reports whether b can be part of a Dart identifier.
func isDartWordByte(b byte) bool {
	return b == '_' || b == '$' || b < 0x80 && (unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b)))
}

// leadingStars counts the stars that lead a block comment's text, leaving the star of a closing `*/`.
func leadingStars(text string) int {
	stars := len(text) - len(strings.TrimLeft(text, "*"))
	if stars > 0 && stars < len(text) && text[stars] == '/' {
		stars--
	}
	return stars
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
		if value = strings.TrimSpace(strings.Trim(strings.TrimSpace(value), `'"`)); value != "" && !strings.HasPrefix(value, "${{") {
			limits = append(limits, limitLine{"timeout-minutes", index + 1, trailing})
		}
	}
	return limits
}
