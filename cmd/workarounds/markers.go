package main

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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
	ceilingKind
	marginKind
)

// reading is what a reader found in one file: its markers, its findings and how many limits the reader judged; for a
// migration below the squawk floor only its ignores, frozen, as written.
type reading struct {
	markers  []marker
	problems []problem
	reader   kind
	limits   int
	choices  int
	frozen   []textLine
	// pkg is a Go file's package clause name, declared its counted package-level limits, margins its candidates.
	pkg      string
	declared []string
	margins  []margin
}

// margin is a Go limit whose value is a name plus or minus literals: a margin when the name is a counted limit of the
// same package.
type margin struct {
	line          int
	name, operand string
}

// judgeLimit counts a limit of the reading's reader, with its basis finding and whether it is a choice, and reports
// whether its attached comment holds a workaround marker, complete or not: such a limit is the marker scan's, with no
// finding and no choice.
func (r *reading) judgeLimit(name string, line int, comment []textLine) (marked bool) {
	r.limits++
	if markers, problems := blockMarkers(comment, false); len(markers)+len(problems) > 0 {
		return true
	}
	wrong, choice := judge(r.reader, name, line, comment)
	if wrong != nil {
		r.problems = append(r.problems, *wrong)
	}
	if choice {
		r.choices++
	}
	return false
}

const oneForm = "workaround: <limit>; remove when <exit>"

// leaders are the comment leaders a line may start with, and the mark that closes a block one opens.
var leaders = []struct{ leader, closer string }{{"//", ""}, {"#", ""}, {"/*", "*/"}, {"<!--", "-->"}}

var (
	markerWord  = regexp.MustCompile(`(?i)\bworkaround:`)
	afterEnd    = regexp.MustCompile(`[.!?]\s+$`)
	exitEnd     = regexp.MustCompile(`[.!?]\s+\p{Lu}`)
	removeWhen  = regexp.MustCompile(`(?i)\bremove when\b`)
	formMiddle  = regexp.MustCompile(`(?i); remove when\b`) // the one form's middle
	noteHead    = regexp.MustCompile(`(?i)\b(measured|derived|choice)( \d{4}-\d{2}-\d{2})?:`)
	noteWord    = regexp.MustCompile(`(?i)\b(measured|derived|choice)\b`)
	ownDocument = regexp.MustCompile(`(?i)\b(SPEC|REQUIREMENTS|PLATFORM\.md)\b`)
	ownerCite   = regexp.MustCompile(`(?i)\bowner \d{4}-\d{2}-\d{2}\b`)
	listMarker  = regexp.MustCompile(`^([-*+]|\d+[.)])(\s+|$)`)
	taskBox     = regexp.MustCompile(`^\[[ xX]\]\s*`)
)

// fileMarkers lists the markers in a file that is not Go: its comment blocks, or for Markdown its prose blocks.
func fileMarkers(name, text string) ([]marker, []problem) {
	lines := format.Lines(text)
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
// first line end one. Each line's quote markers, one list marker and one task box are left out. An HTML comment
// follows CommonMark's HTML block: it opens on a line starting `<!--` outside a fence, ending the block above, and
// closes on the line holding `-->`; every line of it is the comment's text, none a heading or a list item, and its
// end ends its block.
func markdownBlocks(lines []string) [][]textLine {
	fenced := map[int]bool{}
	for _, fence := range format.ReadMarkdown(strings.Join(lines, "\n")).Fences {
		for number := fence.Line; number <= fence.Line+len(fence.Body)+1; number++ {
			fenced[number] = true
		}
	}
	var blocks [][]textLine
	var current []textLine
	open := false
	for index, line := range lines {
		text := strings.TrimSpace(line)
		for quoted := true; quoted; {
			text, quoted = strings.CutPrefix(text, ">")
			text = strings.TrimLeft(text, " ")
		}
		opens := !open && !fenced[index+1] && strings.HasPrefix(text, "<!--")
		inComment, closes := open || opens, false
		if opens {
			text = text[len("<!--"):]
		}
		if inComment {
			text, _, closes = strings.Cut(text, "-->")
		}
		open = inComment && !closes
		text = strings.TrimSpace(text)
		item := ""
		if !inComment {
			item = listMarker.FindString(text)
			text = strings.TrimSpace(strings.TrimPrefix(text[len(item):], taskBox.FindString(text[len(item):])))
		}
		prose := text != "" && (inComment || !fenced[index+1] && !strings.HasPrefix(text, "#"))
		if (!prose || item != "" || opens) && len(current) > 0 {
			blocks, current = append(blocks, current), nil
		}
		if prose {
			current = append(current, textLine{number: index + 1, text: text})
		}
		if closes && len(current) > 0 {
			blocks, current = append(blocks, current), nil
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
		spans = format.CodeSpans(text)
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
// followed by a capital letter or the first note. Both are counted as the given kind. A marker that explains the format gives neither a
// marker nor a problem.
func parseMarker(text string, line int, counted kind) (*marker, *problem) {
	if !removeWhen.MatchString(text) {
		return nil, &problem{line, counted, "workaround has no exit; add it in the one form: " + oneForm}
	}
	middle := formMiddle.FindStringIndex(text)
	if middle == nil {
		return nil, &problem{line, counted, "workaround is not in the one form; write it as " + oneForm}
	}
	before, rest := text[:middle[0]], text[middle[1]:]
	if end := exitEnd.FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	if head := noteHead.FindStringIndex(rest); head != nil {
		rest = rest[:head[0]]
	}
	limit := strings.TrimSpace(before)
	exit := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(rest), ".!?"))
	switch {
	case limit == "<limit>" && exit == "<exit>":
		return nil, nil
	case limit == "" || exit == "":
		return nil, &problem{line, counted, "workaround names no limit or no exit; name both: " + oneForm}
	}
	return &marker{line: line, kind: counted, limit: limit, exit: exit}, nil
}

// judge returns the reader's finding for a limit whose attached comment holds no marker, or nil, and whether the limit
// is a choice. The finding is the missing basis when the comment holds no note, else the first refused note; the limit
// is a choice when one of its notes is a valid choice.
func judge(reader kind, name string, line int, comment []textLine) (*problem, bool) {
	text, _, _ := joinLines(comment)
	heads := noteHead.FindAllStringSubmatchIndex(text, -1)
	if len(heads) == 0 {
		message := name + " has no basis; record its basis beside it (measured: ..., derived: ... or choice: <who>, <why>), or mark it " + oneForm
		if noteWord.MatchString(text) {
			message += " (a note is measured:, derived: or choice:, an ISO date allowed before the colon)"
		}
		return &problem{line, reader, message}, false
	}
	var refused *problem
	choice := false
	for index, head := range heads {
		end := len(text)
		if index+1 < len(heads) {
			end = heads[index+1][0]
		}
		body := text[head[1]:end]
		if at := markerWord.FindStringIndex(body); at != nil {
			body = body[:at[0]]
		}
		word := strings.ToLower(text[head[2]:head[3]])
		var message string
		switch {
		case word == "choice" && validChoice(body):
			choice = true
		case word == "choice":
			message = name + "'s choice note is not choice: <who>, <why>; before the first comma name who chose the value, after it the behaviour that needs it, not the value itself"
		case ownDocument.MatchString(body) && !ownerCite.MatchString(body):
			message = name + "'s " + word + " note names the project's own SPEC, REQUIREMENTS or PLATFORM.md; cite the owner's decision in that same note as owner YYYY-MM-DD, the decision's date, or write choice: <who>, <why>"
		}
		if message != "" && refused == nil {
			refused = &problem{line, reader, message}
		}
	}
	return refused, choice
}

// validChoice reports whether a choice note's text is `<who>, <why>`: both parts hold a letter or digit, and the why,
// without white space and closing `.`, `!` or `?`, is neither a number nor a Go duration.
func validChoice(body string) bool {
	who, why, found := strings.Cut(body, ",")
	if !found || !hasWord(who) || !hasWord(why) {
		return false
	}
	value := strings.TrimRight(strings.Join(strings.Fields(why), ""), ".!?")
	_, err := strconv.ParseFloat(value, 64)
	isNumber := err == nil || errors.Is(err, strconv.ErrRange)
	_, err = time.ParseDuration(value)
	return !isNumber && err != nil
}

// hasWord reports whether text holds a letter or a digit.
func hasWord(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}
