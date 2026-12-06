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
// findings, the limits each reader judged, the choices among them, and the most limits and choices the repository
// allows (-limits-max, -choices-max), when it names them.
type report struct {
	markers, frozen, problems []entry
	limits                    map[kind]int
	choices                   int
	limitsMax, choicesMax     *int
}

// limitCount is the number of limits all readers judged.
func (r *report) limitCount() int {
	total := 0
	for _, count := range r.limits {
		total += count
	}
	return total
}

// checkCeilings adds a finding for each ceiling the repository exceeds: a new limit needs a reason to exist, and a new
// choice who chose it and why, given in the change that raises the ceiling.
func (r *report) checkCeilings() {
	if r.limitsMax != nil && r.limitCount() > *r.limitsMax {
		r.problems = append(r.problems, entry{"-limits-max", 0, ceilingKind, fmt.Sprintf("%d limits, more than %d; remove a limit, "+
			"or raise -limits-max in the same change and write beside the new limit why it exists: it bounds a wait on "+
			"something outside the process that can hang and nothing else ends, a requirement or contract sets it, an "+
			"operator needs to set it, or removing it weakens security or a guarantee", r.limitCount(), *r.limitsMax)})
	}
	if r.choicesMax != nil && r.choices > *r.choicesMax {
		r.problems = append(r.problems, entry{"-choices-max", 0, ceilingKind, fmt.Sprintf("%d choices, more than %d; remove a choice, "+
			"or raise -choices-max in the same change and write beside the new choice who chose its value and the behaviour that "+
			"cannot exist without it", r.choices, *r.choicesMax)})
	}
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
	r.choices += read.choices
}

// sort orders each list by path bytewise, then by line.
func (r *report) sort() {
	byPlace := func(a, b entry) int { return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line)) }
	for _, list := range [][]entry{r.markers, r.frozen, r.problems} {
		slices.SortStableFunc(list, byPlace)
	}
}

// String prints four sections, each only when it has a line: the workarounds (the markers and complete squawk
// ignores, the ignores below the floor, the findings on them), the limits without a stated basis, the limits over the
// ceiling, and the files not read. Then one count line for each kind; workarounds and limits are never added into one
// number.
func (r *report) String() string {
	var out strings.Builder
	workaround := func(e entry) bool { return e.kind == markerKind || e.kind == squawkKind }
	limit := func(e entry) bool {
		return e.kind == goKind || e.kind == dartKind || e.kind == typeScriptKind || e.kind == workflowKind
	}
	ceiling := func(e entry) bool { return e.kind == ceilingKind }
	unread := func(e entry) bool { return !workaround(e) && !limit(e) && !ceiling(e) }
	for _, section := range []struct {
		title string
		lists [][]entry
	}{
		{"Workarounds", [][]entry{r.markers, r.frozen, only(r.problems, workaround)}},
		{"Limits without a stated basis", [][]entry{only(r.problems, limit)}},
		{"Limits over the ceiling", [][]entry{only(r.problems, ceiling)}},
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
	fmt.Fprintf(&out, "limits without a stated basis: %s; %s\n", strings.Join(limits, ", "), counted("limits", r.limitCount(), r.limitsMax))
	fmt.Fprintln(&out, counted("choices", r.choices, r.choicesMax))
	fmt.Fprintf(&out, "files not read: missing %d, not parsing %d\n", count(r.problems, missingKind), count(r.problems, parseKind))
	return out.String()
}

// counted prints a count, and the ceiling it is held to when there is one.
func counted(name string, count int, ceiling *int) string {
	line := fmt.Sprintf("%s %d", name, count)
	if ceiling != nil {
		line += fmt.Sprintf(", at most %d", *ceiling)
	}
	return line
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
