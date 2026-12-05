package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// entry is one printed line of the report: a path, a line (0 for the whole file), what it counts as and its text.
type entry struct {
	path string
	line int
	kind kind
	text string
}

// report is what the command found in the repository: the marker list, the ignores below the squawk floor, the
// findings, and the limits each reader judged.
type report struct {
	markers, frozen, problems []entry
	limits                    map[kind]int
}

func (r *report) add(name string, read reading) {
	for _, m := range read.markers {
		form := "workaround: "
		if m.kind == squawkKind {
			form = "squawk-ignore: "
		}
		r.markers = append(r.markers, entry{name, m.line, m.kind, form + m.limit + "; remove when " + m.exit})
	}
	for _, directive := range read.frozen {
		r.frozen = append(r.frozen, entry{name, directive.number, squawkKind, directive.text + " (below the floor, not judged)"})
	}
	for _, p := range read.problems {
		r.problems = append(r.problems, entry{name, p.line, p.kind, p.message})
	}
	r.limits[read.reader] += read.limits
}

// sort orders each list by path bytewise, then by line.
func (r *report) sort() {
	byPlace := func(a, b entry) int { return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line)) }
	for _, list := range [][]entry{r.markers, r.frozen, r.problems} {
		slices.SortStableFunc(list, byPlace)
	}
}

// String prints the marker list, the ignores below the floor, the findings, then one count line per kind and the
// total of findings.
func (r *report) String() string {
	var out strings.Builder
	for _, list := range [][]entry{r.markers, r.frozen, r.problems} {
		for _, e := range list {
			place := quoted(e.path)
			if e.line > 0 {
				place += ":" + strconv.Itoa(e.line)
			}
			out.WriteString(place + ": " + e.text + "\n")
		}
	}
	count := func(list []entry, k kind) int {
		return len(slices.DeleteFunc(slices.Clone(list), func(e entry) bool { return e.kind != k }))
	}
	if out.Len() > 0 {
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "markers: listed %d, findings %d\n", count(r.markers, markerKind), count(r.problems, markerKind))
	fmt.Fprintf(&out, "squawk ignores: listed %d, below the floor %d, findings %d\n", count(r.markers, squawkKind), len(r.frozen), count(r.problems, squawkKind))
	for _, reader := range []struct {
		name string
		kind kind
	}{{"Go", goKind}, {"Dart", dartKind}, {"TypeScript", typeScriptKind}, {"workflow", workflowKind}} {
		fmt.Fprintf(&out, "%s limits: found %d, findings %d\n", reader.name, r.limits[reader.kind], count(r.problems, reader.kind))
	}
	fmt.Fprintf(&out, "files not read: missing %d, not parsing %d\n", count(r.problems, missingKind), count(r.problems, parseKind))
	fmt.Fprintf(&out, "findings: %d\n", len(r.problems))
	return out.String()
}

// quoted gives a path as it is printed: unchanged, or in Go's quoted form when a control character would split or
// hide the line.
func quoted(name string) string {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return strconv.Quote(name)
	}
	return name
}
