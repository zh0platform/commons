package format

import "strings"

// Line is one line of a Markdown file with its 1-based number, line end and byte-order mark removed.
type Line struct {
	Number int
	Text   string
}

// Fence is a fenced block outside any other Fence: its info string, the line that opens it and the lines inside.
type Fence struct {
	Info   string
	Line   int
	Body   []Line
	Closed bool
}

// Section is a `## ` heading outside fences and the lines up to the next one, fences left out.
type Section struct {
	Name string
	Line int
	Body []Line
}

// Markdown is a file read by the one line rule: its fences, its sections and the line of its first `## ` heading.
type Markdown struct {
	Fences       []Fence
	Sections     []Section
	FirstHeading int
}

// Lines splits a file into its lines, without a byte-order mark, the last line's end or carriage returns.
func Lines(text string) []string {
	lines := strings.Split(strings.TrimSuffix(strings.TrimPrefix(text, "\ufeff"), "\n"), "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// ReadMarkdown applies the one line rule every Markdown file of the format is read with: a line of three or more
// backticks or tildes, indented by at most three spaces, opens a fence that a line of the same character, at least
// as long, closes, unless a backtick line's info string holds a backtick (a code span); inside a fence nothing is a
// heading. A fence opened inside another is only text.
func ReadMarkdown(text string) Markdown {
	var doc Markdown
	var open *Fence
	var current *Section
	marker := ""
	for index, text := range Lines(text) {
		line := Line{Number: index + 1, Text: text}
		if open != nil {
			if closesFence(line.Text, marker) {
				open.Closed = true
				doc.Fences = append(doc.Fences, *open)
				open = nil
				continue
			}
			open.Body = append(open.Body, line)
			continue
		}
		if fenceMarker, info, ok := opensFence(line.Text); ok {
			open, marker = &Fence{Info: info, Line: line.Number}, fenceMarker
			continue
		}
		if name, ok := strings.CutPrefix(line.Text, "## "); ok {
			if doc.FirstHeading == 0 {
				doc.FirstHeading = line.Number
			}
			doc.Sections = append(doc.Sections, Section{Name: strings.TrimSpace(name), Line: line.Number})
			current = &doc.Sections[len(doc.Sections)-1]
			continue
		}
		if current != nil {
			current.Body = append(current.Body, line)
		}
	}
	if open != nil {
		doc.Fences = append(doc.Fences, *open)
	}
	return doc
}

func opensFence(text string) (marker, info string, ok bool) {
	trimmed := strings.TrimLeft(text, " ")
	if len(text)-len(trimmed) > 3 || len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return "", "", false
	}
	run := len(trimmed) - len(strings.TrimLeft(trimmed, trimmed[:1]))
	if run < 3 {
		return "", "", false
	}
	info = strings.TrimSpace(trimmed[run:])
	if trimmed[0] == '`' && strings.Contains(info, "`") {
		return "", "", false // a backtick fence's info string holds no backtick: this line starts a code span
	}
	return trimmed[:run], info, true
}

func closesFence(text, marker string) bool {
	trimmed := strings.TrimLeft(text, " ")
	if len(text)-len(trimmed) > 3 {
		return false
	}
	trimmed = strings.TrimRight(trimmed, " \t")
	return len(trimmed) >= len(marker) && strings.Trim(trimmed, marker[:1]) == ""
}

// LeadingFences returns the fences with the given info string that open before the first `## ` heading, where the
// test map keeps its declaration block.
func (m Markdown) LeadingFences(info string) []Fence {
	var fences []Fence
	for _, fence := range m.Fences {
		if fence.Info == info && (m.FirstHeading == 0 || fence.Line < m.FirstHeading) {
			fences = append(fences, fence)
		}
	}
	return fences
}

// CodeSpans returns the byte ranges of a Markdown text's code spans: a run of backticks up to the next equal run.
func CodeSpans(text string) [][2]int {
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
		closing := closingRun(text, end, end-start)
		if closing < 0 {
			start = end
			continue
		}
		spans = append(spans, [2]int{start, closing})
		start = closing
	}
	return spans
}

// closingRun is the end of the first backtick run of exactly length at or after from, or -1.
func closingRun(text string, from, length int) int {
	for at := from; at < len(text); {
		if text[at] != '`' {
			at++
			continue
		}
		end := at
		for end < len(text) && text[end] == '`' {
			end++
		}
		if end-at == length {
			return end
		}
		at = end
	}
	return -1
}
