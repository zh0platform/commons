package main

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/zh0platform/commons/internal/format"
)

// textLine is one line of a comment or a Markdown block: its number and its text without leader or prefixes.
type textLine struct {
	number int
	text   string
}

// marker is a complete workaround marker or squawk ignore: the line that holds it, its limit and its exit.
type marker struct {
	line        int
	kind        kind
	limit, exit string
}

// problem is a finding at a line of the file being read.
type problem struct {
	line    int
	kind    kind
	message string
}

// kind is what a marker or a finding is counted as in the report's count lines.
type kind int

const (
	markerKind kind = iota
	squawkKind
	goKind
	dartKind
	typeScriptKind
	workflowKind
	missingKind
	parseKind
)

// reading is what a reader found in one file: its markers, its findings and how many limits the reader judged; for a
// migration below the squawk floor only its ignores, frozen, as written.
type reading struct {
	markers  []marker
	problems []problem
	reader   kind
	limits   int
	frozen   []textLine
}

const oneForm = "workaround: <limit>; remove when <exit>"

// leaders are the comment leaders a line may start with, and the mark that closes a block one opens.
var leaders = []struct{ leader, closer string }{{"//", ""}, {"#", ""}, {"/*", "*/"}, {"<!--", "-->"}}

var (
	markerWord  = regexp.MustCompile(`(?i)\bworkaround:`)
	afterEnd    = regexp.MustCompile(`[.!?]\s+$`)
	exitEnd     = regexp.MustCompile(`[.!?]\s+\p{Lu}`)
	removeWhen  = regexp.MustCompile(`(?i)remove when`)
	notePattern = regexp.MustCompile(`(?i)\b(measured|derived)( \d{4}-\d{2}-\d{2})?:`)
	noteWord    = regexp.MustCompile(`(?i)\b(measured|derived)\b`)
	listMarker  = regexp.MustCompile(`^([-*+]|\d+[.)])(\s+|$)`)
	taskBox     = regexp.MustCompile(`^\[[ xX]\]\s*`)
)

// fileMarkers lists the markers in a file that is not Go: its comment blocks, or for Markdown its prose blocks.
func fileMarkers(name, text string) ([]marker, []problem) {
	lines := splitLines(text)
	var blocks [][]textLine
	read := func(block []textLine) ([]marker, []problem) { return blockMarkers(block, false) }
	switch path.Ext(name) {
	case ".md":
		blocks = markdownBlocks(lines)
		read = func(block []textLine) ([]marker, []problem) { return blockMarkers(block, true) }
	case ".sql":
		blocks, read = commentBlocks(lines, true), squawkMarkers
	default:
		blocks = commentBlocks(lines, false)
	}
	var markers []marker
	var problems []problem
	for _, block := range blocks {
		found, wrong := read(block)
		markers, problems = append(markers, found...), append(problems, wrong...)
	}
	return markers, problems
}

// splitLines splits a file into its lines, without a byte-order mark or carriage returns.
func splitLines(text string) []string {
	lines := strings.Split(strings.TrimSuffix(strings.TrimPrefix(text, "\ufeff"), "\n"), "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// commentBlocks groups consecutive comment lines: a line whose first text is a leader (`//`, `#`, `-- `, `/*`,
// `<!--`; in SQL any `--`) or that lies in an open `/* */` or `<!-- -->` block. A comment after code is not one.
func commentBlocks(lines []string, sql bool) [][]textLine {
	var blocks [][]textLine
	var current []textLine
	closer := ""
	for index, line := range lines {
		text, ok := strings.TrimSpace(line), true
		if closer != "" {
			if before, _, closed := strings.Cut(text, closer); closed {
				text, closer = before, ""
			}
			text = strings.TrimPrefix(text, "*")
		} else {
			text, closer, ok = commentText(text, sql)
		}
		if !ok {
			if len(current) > 0 {
				blocks, current = append(blocks, current), nil
			}
			continue
		}
		current = append(current, textLine{number: index + 1, text: strings.TrimSpace(text)})
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

// commentText returns a line's text after its leader and repeated leader characters, the closing mark of a block it
// leaves open, and whether the line is a comment at all.
func commentText(text string, sql bool) (string, string, bool) {
	for _, pair := range leaders {
		rest, found := strings.CutPrefix(text, pair.leader)
		if !found {
			continue
		}
		closer := pair.closer
		if before, _, closed := strings.Cut(rest, closer); closer != "" && closed {
			rest, closer = before, ""
		}
		return strings.TrimLeft(rest, pair.leader[len(pair.leader)-1:]), closer, true
	}
	if strings.HasPrefix(text, "-- ") || sql && strings.HasPrefix(text, "--") {
		return strings.TrimLeft(text, "-"), "", true
	}
	return "", "", false
}

// markdownBlocks groups prose lines outside fences into blocks: a blank line, a heading, a fence and a list item's
// first line end one. Each line's quote markers, one list marker and one task box are left out.
func markdownBlocks(lines []string) [][]textLine {
	fenced := map[int]bool{}
	for _, fence := range format.ReadMarkdown(strings.Join(lines, "\n")).Fences {
		for number := fence.Line; number <= fence.Line+len(fence.Body)+1; number++ {
			fenced[number] = true
		}
	}
	var blocks [][]textLine
	var current []textLine
	for index, line := range lines {
		text := strings.TrimSpace(line)
		for quoted := true; quoted; {
			text, quoted = strings.CutPrefix(text, ">")
			text = strings.TrimLeft(text, " ")
		}
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "<!--"), "-->"))
		item := listMarker.FindString(text)
		text = strings.TrimSpace(strings.TrimPrefix(text[len(item):], taskBox.FindString(text[len(item):])))
		prose := !fenced[index+1] && text != "" && !strings.HasPrefix(text, "#")
		if (!prose || item != "") && len(current) > 0 {
			blocks, current = append(blocks, current), nil
		}
		if prose {
			current = append(current, textLine{number: index + 1, text: text})
		}
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

// blockMarkers finds the markers of one block: the word at the start of a line's text or after a sentence end, outside
// code spans in Markdown. A marker's text runs to the next marker or the block's end.
func blockMarkers(block []textLine, markdown bool) ([]marker, []problem) {
	text, starts, numbers := joinLines(block)
	var spans [][2]int
	if markdown {
		spans = codeSpans(text)
	}
	var positions []int
	for _, found := range markerWord.FindAllStringIndex(text, -1) {
		at := found[0]
		inSpan := slices.ContainsFunc(spans, func(span [2]int) bool { return span[0] < at && at < span[1] })
		if !inSpan && (slices.Contains(starts, at) || afterEnd.MatchString(text[:at])) {
			positions = append(positions, at)
		}
	}
	var markers []marker
	var problems []problem
	for index, at := range positions {
		end := len(text)
		if index+1 < len(positions) {
			end = positions[index+1]
		}
		lineIndex, _ := slices.BinarySearch(starts, at+1)
		found, wrong := parseMarker(text[at+len("workaround:"):end], numbers[lineIndex-1], markerKind)
		if wrong != nil {
			problems = append(problems, *wrong)
		} else if found != nil {
			markers = append(markers, *found)
		}
	}
	return markers, problems
}

// joinLines joins a block's lines that hold text with one space, and returns where each starts in the result and its
// line number.
func joinLines(block []textLine) (string, []int, []int) {
	var joined strings.Builder
	var starts, numbers []int
	for _, line := range block {
		if line.text == "" {
			continue
		}
		if joined.Len() > 0 {
			joined.WriteByte(' ')
		}
		starts, numbers = append(starts, joined.Len()), append(numbers, line.number)
		joined.WriteString(line.text)
	}
	return joined.String(), starts, numbers
}

// parseMarker reads the text after the word: the limit up to `; remove when`, the exit up to the first sentence end
// followed by a capital letter. Both are counted as the given kind. A marker that explains the format gives neither a
// marker nor a problem.
func parseMarker(text string, line int, counted kind) (*marker, *problem) {
	all := removeWhen.FindAllStringIndex(text, -1)
	if all == nil {
		return nil, &problem{line, counted, "workaround has no exit; add it in the one form: " + oneForm}
	}
	found := all[0]
	for _, candidate := range all {
		if strings.HasSuffix(text[:candidate[0]], "; ") {
			found = candidate
			break
		}
	}
	before, rest := text[:found[0]], text[found[1]:]
	if !strings.HasSuffix(before, "; ") {
		return nil, &problem{line, counted, "workaround is not in the one form; write it as " + oneForm}
	}
	if end := exitEnd.FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	limit := strings.TrimSpace(strings.TrimSuffix(before, "; "))
	exit := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(rest), ".!?"))
	switch {
	case limit == "<limit>" && exit == "<exit>":
		return nil, nil
	case limit == "" || exit == "":
		return nil, &problem{line, counted, "workaround names no limit or no exit; name both: " + oneForm}
	}
	return &marker{line: line, kind: counted, limit: limit, exit: exit}, nil
}

// codeSpans returns the byte ranges of a Markdown text's code spans: a run of backticks up to the next equal run.
func codeSpans(text string) [][2]int {
	var spans [][2]int
	for start := 0; start < len(text); {
		if text[start] != '`' {
			start++
			continue
		}
		end := start
		for end < len(text) && text[end] == '`' {
			end++
		}
		closing := strings.Index(text[end:], text[start:end])
		if closing < 0 {
			start = end
			continue
		}
		spans = append(spans, [2]int{start, end + closing + end - start})
		start = end + closing + end - start
	}
	return spans
}

// judge returns the reader's finding for a limit whose attached comment holds neither a note nor a marker (a marker
// there, complete or not, is reported by the marker scan), or nil.
func judge(reader kind, name string, line int, comment []textLine) *problem {
	markers, problems := blockMarkers(comment, false)
	text, _, _ := joinLines(comment)
	note, prose := noteIn(text)
	if note || len(markers)+len(problems) > 0 {
		return nil
	}
	message := name + " has no basis; record its basis beside it (measured: ... or derived: ...), or mark it " + oneForm
	if prose {
		message += " (a note is measured: or derived:, an ISO date allowed before the colon)"
	}
	return &problem{line, reader, message}
}

// noteIn reports whether text holds a note (`measured` or `derived`, an optional ISO date, a colon), and, when it does
// not, whether it holds one of the two words in prose.
func noteIn(text string) (note, prose bool) {
	note = notePattern.MatchString(text)
	return note, !note && noteWord.MatchString(text)
}
