package main

import "strings"

// markdownLine is one line of a Markdown file with its 1-based number, line end and byte-order mark removed.
type markdownLine struct {
	number int
	text   string
}

// fence is a fenced block outside any other fence: its info string, the line that opens it and the lines inside.
type fence struct {
	info   string
	line   int
	body   []markdownLine
	closed bool
}

// section is a `## ` heading outside fences and the lines up to the next one, fences left out.
type section struct {
	name string
	line int
	body []markdownLine
}

type markdown struct {
	fences       []fence
	sections     []section
	firstHeading int
}

// readMarkdown applies the one line rule every Markdown file of the format is read with: a line of three or more
// backticks or tildes, indented by at most three spaces, opens a fence that a line of the same character, at least
// as long, closes, unless a backtick line's info string holds a backtick (a code span); inside a fence nothing is a
// heading. A fence opened inside another is only text.
func readMarkdown(text string) markdown {
	text = strings.TrimPrefix(text, "\ufeff")
	var doc markdown
	var open *fence
	var current *section
	marker := ""
	for index, raw := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		line := markdownLine{number: index + 1, text: strings.TrimSuffix(raw, "\r")}
		if open != nil {
			if closesFence(line.text, marker) {
				open.closed = true
				doc.fences = append(doc.fences, *open)
				open = nil
				continue
			}
			open.body = append(open.body, line)
			continue
		}
		if fenceMarker, info, ok := opensFence(line.text); ok {
			open, marker = &fence{info: info, line: line.number}, fenceMarker
			continue
		}
		if name, ok := strings.CutPrefix(line.text, "## "); ok {
			if doc.firstHeading == 0 {
				doc.firstHeading = line.number
			}
			doc.sections = append(doc.sections, section{name: strings.TrimSpace(name), line: line.number})
			current = &doc.sections[len(doc.sections)-1]
			continue
		}
		if current != nil {
			current.body = append(current.body, line)
		}
	}
	if open != nil {
		doc.fences = append(doc.fences, *open)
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
