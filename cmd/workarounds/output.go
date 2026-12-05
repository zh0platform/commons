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

// String prints three sections, each only when it has a line: the workarounds (the markers and complete squawk
// ignores, the ignores below the floor, the findings on them), the limits without a stated basis, and the files not
// read. Then one count line for each; workarounds and limits are never added into one number.
func (r *report) String() string {
	var out strings.Builder
	workaround := func(e entry) bool { return e.kind == markerKind || e.kind == squawkKind }
	limit := func(e entry) bool {
		return e.kind == goKind || e.kind == dartKind || e.kind == typeScriptKind || e.kind == workflowKind
	}
	unread := func(e entry) bool { return !workaround(e) && !limit(e) }
	for _, section := range []struct {
		title string
		lists [][]entry
	}{
		{"Workarounds", [][]entry{r.markers, r.frozen, only(r.problems, workaround)}},
		{"Limits without a stated basis", [][]entry{only(r.problems, limit)}},
		{"Files not read", [][]entry{only(r.problems, unread)}},
	} {
		lines := slices.Concat(section.lists...)
		if len(lines) == 0 {
			continue
		}
		out.WriteString(section.title + ":\n")
		for _, e := range lines {
			place := quoted(e.path)
			if e.line > 0 {
				place += ":" + strconv.Itoa(e.line)
			}
			out.WriteString(place + ": " + e.text + "\n")
		}
		out.WriteString("\n")
	}
	count := func(list []entry, k kind) int { return len(only(list, func(e entry) bool { return e.kind == k })) }
	fmt.Fprintf(&out, "workarounds: markers %d, squawk ignores %d, below the floor %d; findings %d\n",
		count(r.markers, markerKind), count(r.markers, squawkKind), len(r.frozen), len(only(r.problems, workaround)))
	var limits []string
	for _, reader := range []struct {
		name string
		kind kind
	}{{"Go", goKind}, {"Dart", dartKind}, {"TypeScript", typeScriptKind}, {"workflow", workflowKind}} {
		limits = append(limits, fmt.Sprintf("%s %d of %d", reader.name, count(r.problems, reader.kind), r.limits[reader.kind]))
	}
	fmt.Fprintf(&out, "limits without a stated basis: %s\n", strings.Join(limits, ", "))
	fmt.Fprintf(&out, "files not read: missing %d, not parsing %d\n", count(r.problems, missingKind), count(r.problems, parseKind))
	return out.String()
}

// only returns the entries of a list that keep holds, in their order.
func only(list []entry, keep func(entry) bool) []entry {
	return slices.DeleteFunc(slices.Clone(list), func(e entry) bool { return !keep(e) })
}

// quoted gives a path as it is printed: unchanged, or in Go's quoted form when a control character would split or
// hide the line.
func quoted(name string) string {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return strconv.Quote(name)
	}
	return name
}
