package main

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// reportRow is a test row as the report counts it: on the current tree at the level the check derives, with the ids
// the check knows; on the base at its written level, with the ids its cells expand to.
type reportRow struct {
	test, file, level string
	// ids are sorted and each once: a repeat or overlapping ranges count once.
	ids         []string
	pinsNothing bool
	line        int
	// note is printed after the row's level, starting with ", ".
	note string
}

func (r reportRow) key() rowKey { return rowKey{r.test, r.file} }

// label is the row's report key for a candidate kind: `(kind, Test, File)`, or `(kind, File)` for a placed file.
func (r reportRow) label(kind int) string {
	if r.test == "" {
		return fmt.Sprintf("(%d, %s)", kind, r.file)
	}
	return fmt.Sprintf("(%d, %s, %s)", kind, r.test, r.file)
}

// tree is one side of the report: its map, the test rows that count, and the ids its specification names.
type tree struct {
	tests testMap
	rows  []reportRow
	spec  map[string]bool
}

// baseTree is the tree of the commit a report is marked against.
type baseTree struct {
	tree
	ref, commit string
}

// reportLine is a critical id (kind 0) or a candidate of kinds 1 to 5, keyed as a disposition cites it. Its
// signature holds what a change to it is judged by: the rows contributing to it and, for kind 2, the Kept levels.
type reportLine struct {
	kind      int
	key       string
	levels    string
	rows      []reportRow
	signature string
	// mark is " [new]" or " [changed]" against a base, else "".
	mark string
}

var (
	candidateKinds = []string{"", "one id at one level in several test rows", "one id at several levels, not all Kept",
		"rows pinning nothing", "rows whose rule is gone", "specification ids no Features entry lists"}
	// featureTail is the numbered end a Features id's prefix is read before: NFR-SEC-01 gives NFR-SEC.
	featureTail = regexp.MustCompile(`^(.+)-[0-9]+[A-Z]?$`)
)

// writtenTree reads a map and its specification texts as written, as the report reads the base. A text without a
// `testmap` block, an absent map included, is an empty map; findings mean the map does not read as the format.
func writtenTree(mapText string, specTexts ...string) (tree, []finding) {
	tests, findings := parseMap(mapText)
	if tests.noBlock {
		return tree{}, nil
	}
	if len(findings) > 0 {
		return tree{}, findings
	}
	written := tree{tests: tests, spec: map[string]bool{}}
	for _, text := range specTexts {
		maps.Copy(written.spec, specIDs(text))
	}
	for _, entry := range tests.rows {
		written.rows = appendTestRow(written.rows, tests, entry, entry.level, writtenIDs(entry))
	}
	return written, nil
}

// writtenIDs returns the ids a row's cells name, ranges expanded, skipping a field that does not read.
func writtenIDs(entry row) []string {
	var ids []string
	for _, field := range slices.Concat(entry.requirements.fields, entry.guarantees.fields) {
		members, _ := idsOfField(field)
		ids = append(ids, members...)
	}
	return ids
}

// appendTestRow appends a row that counts at level unless that is a run level: run rows take no part in the report.
func appendTestRow(rows []reportRow, tests testMap, entry row, level string, ids []string) []reportRow {
	if tests.RunLevels[level] {
		return rows
	}
	slices.Sort(ids)
	pinsNothing := !entry.requirements.empty && !entry.guarantees.empty && len(entry.requirements.fields)+len(entry.guarantees.fields) == 0
	return append(rows, reportRow{test: entry.test, file: entry.file, level: level, ids: slices.Compact(ids), pinsNothing: pinsNothing, line: entry.line})
}

// lines lists the tree's critical ids and its candidates in printed order; kind 4 needs the base.
func (t tree) lines(base *baseTree) (critical, candidates []reportLine) {
	citing := map[string][]reportRow{}
	for _, r := range t.rows {
		for _, id := range r.ids {
			citing[id] = append(citing[id], r)
		}
	}
	protected := map[rowKey][]string{}
	for _, f := range t.tests.features {
		if f.critical {
			if len(citing[f.id]) == 1 {
				key := citing[f.id][0].key()
				protected[key] = append(protected[key], f.id)
			}
			critical = append(critical, reportLine{key: f.id, levels: levelsOf(citing[f.id]), signature: signature(citing[f.id], nil)})
		}
	}
	// shown gives a row as a line shows it: with its note, and marked when it is a critical id's only test row.
	shown := func(r reportRow, note string) reportRow {
		if note != "" {
			r.note += ", " + note
		}
		if ids := protected[r.key()]; ids != nil {
			r.note += ", protected: the only test row of critical " + strings.Join(ids, ", ")
		}
		return r
	}
	for id, rows := range citing {
		candidates = append(candidates, t.overlaps(id, rows, shown)...)
	}
	for _, r := range t.rows {
		if r.pinsNothing {
			key := r.label(3)
			candidates = append(candidates, reportLine{kind: 3, key: key, rows: []reportRow{shown(r, "")}, signature: signature([]reportRow{r}, nil)})
		}
	}
	if base != nil {
		candidates = append(candidates, t.rulesGone(base.tree, shown)...)
	}
	slices.SortStableFunc(candidates, func(a, b reportLine) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.rows[0].line, b.rows[0].line), strings.Compare(a.key, b.key))
	})
	for _, id := range t.unlistedSpecIDs() {
		candidates = append(candidates, reportLine{kind: 5, key: fmt.Sprintf("(5, %s)", id)})
	}
	return critical, candidates
}

// overlaps gives the lines of kinds 1 and 2 for one id from the rows citing it.
func (t tree) overlaps(id string, citing []reportRow, shown func(reportRow, string) reportRow) []reportLine {
	var lines []reportLine
	byLevel := map[string][]reportRow{}
	for _, r := range citing {
		byLevel[r.level] = append(byLevel[r.level], r)
	}
	kept, notKept := t.keptLevels(id), false
	for level, atLevel := range byLevel {
		notKept = notKept || !slices.Contains(kept, level)
		if len(atLevel) > 1 {
			var rows []reportRow
			for _, r := range atLevel {
				rows = append(rows, shown(r, ""))
			}
			lines = append(lines, reportLine{kind: 1, key: fmt.Sprintf("(1, %s, %s)", id, level), rows: rows, signature: signature(citing, nil)})
		}
	}
	if len(byLevel) < 2 || !notKept {
		return lines
	}
	var rows []reportRow
	for _, r := range citing {
		note := ""
		if slices.Contains(kept, r.level) {
			note = "kept"
		}
		rows = append(rows, shown(r, note))
	}
	return append(lines, reportLine{kind: 2, key: fmt.Sprintf("(2, %s)", id), rows: rows, signature: signature(citing, kept)})
}

// rulesGone lists the test rows whose base version cited an R-n that the base's Rules listed and Rules no longer
// lists.
func (t tree) rulesGone(base tree, shown func(reportRow, string) reportRow) []reportLine {
	baseRows := map[rowKey]reportRow{}
	for _, r := range base.rows {
		baseRows[r.key()] = r
	}
	var lines []reportLine
	for _, r := range t.rows {
		var gone []string
		for _, id := range baseRows[r.key()].ids {
			if base.tests.rules[id] != 0 && t.tests.rules[id] == 0 {
				gone = append(gone, id)
			}
		}
		if gone != nil {
			note := "cited " + strings.Join(gone, ", ") + " at the base, which Rules no longer lists"
			lines = append(lines, reportLine{kind: 4, key: r.label(4), rows: []reportRow{shown(r, note)}})
		}
	}
	return lines
}

func (t tree) keptLevels(id string) []string {
	for _, entry := range t.tests.kept {
		if entry.id == id {
			return entry.levels
		}
	}
	return nil
}

// unlistedSpecIDs returns, sorted, the specification ids no Features entry lists whose prefix the `spec:` line names,
// else one a Features id that is no guarantee has.
func (t tree) unlistedSpecIDs() []string {
	listed := map[string]bool{}
	for _, f := range t.tests.features {
		listed[f.id] = true
	}
	prefixes := slices.Clone(t.tests.SpecPrefixes)
	if len(prefixes) == 0 {
		for _, f := range t.tests.features {
			if parts := featureTail.FindStringSubmatch(f.id); parts != nil && !guaranteeID.MatchString(f.id) {
				prefixes = append(prefixes, regexp.QuoteMeta(parts[1]))
			}
		}
	}
	if len(prefixes) == 0 {
		return nil
	}
	form := regexp.MustCompile(`^(?:` + strings.Join(prefixes, "|") + `)-[0-9]+[A-Z]?$`)
	var unlisted []string
	for _, id := range slices.Sorted(maps.Keys(t.spec)) {
		if form.MatchString(id) && !listed[id] {
			unlisted = append(unlisted, id)
		}
	}
	return unlisted
}

// levelsOf returns the distinct levels of rows in map order.
func levelsOf(rows []reportRow) string {
	var levels []string
	for _, r := range rows {
		levels = append(levels, r.level)
	}
	if len(levels) == 0 {
		return "no test row"
	}
	return strings.Join(distinct(levels), ", ")
}

// signature is what makes a line changed since the base: each contributing row's level and ids, in any map order,
// and the Kept levels.
func signature(rows []reportRow, kept []string) string {
	var parts []string
	for _, r := range rows {
		parts = append(parts, strings.Join([]string{r.test, r.file, r.level, strings.Join(r.ids, ",")}, "\x00"))
	}
	slices.Sort(parts)
	kept = slices.Clone(kept)
	slices.Sort(kept)
	return strings.Join(parts, "\n") + "\n" + strings.Join(slices.Compact(kept), ",")
}

// formatReport prints the report of current, with marks when it has a base; checkFindings is the check's count.
func formatReport(current tree, checkFindings int, base *baseTree) string {
	var out strings.Builder
	header := fmt.Sprintf("%s report: %d rows", mapFile, len(current.tests.rows))
	if base != nil {
		header += fmt.Sprintf(", against %s (%s)", base.ref, base.commit)
	}
	out.WriteString(header + "\n")
	if checkFindings > 0 {
		findings := "findings"
		if checkFindings == 1 {
			findings = "finding"
		}
		fmt.Fprintf(&out, "The check has %d %s (run test-map): these lines may move once they are fixed.\n", checkFindings, findings)
	}
	critical, candidates := current.lines(base)
	if base != nil {
		markChanges(base, critical, candidates)
	}
	out.WriteString("\nCritical ids:")
	if len(critical) == 0 {
		out.WriteString(" none")
	}
	out.WriteString("\n")
	for _, line := range critical {
		fmt.Fprintf(&out, "  %s: %s%s\n", line.key, line.levels, line.mark)
	}
	out.WriteString("\nCandidates:\n")
	for kind := 1; kind <= 5; kind++ {
		out.WriteString(candidateCount(kind, candidates, base != nil))
	}
	for _, line := range candidates {
		fmt.Fprintf(&out, "\n%s%s\n", line.key, line.mark)
		for _, r := range line.rows {
			subject := r.file
			if r.test != "" {
				subject = r.test + " in " + r.file
			}
			fmt.Fprintf(&out, "  line %d: %s at %s%s\n", r.line, subject, r.level, r.note)
		}
	}
	if base != nil {
		out.WriteString("\nCritical marks removed since the base: " + removedMarks(base.tests, current.tests) + "\n")
	}
	return out.String()
}

// markChanges marks each line new when the base has no line of its key, and changed when the base's differs.
func markChanges(base *baseTree, critical, candidates []reportLine) {
	was := map[string]string{}
	baseCritical, baseCandidates := base.lines(nil)
	for _, line := range slices.Concat(baseCritical, baseCandidates) {
		was[line.key] = line.signature
	}
	for _, lines := range [][]reportLine{critical, candidates} {
		for i, line := range lines {
			if signature, found := was[line.key]; !found {
				lines[i].mark = " [new]"
			} else if signature != line.signature {
				lines[i].mark = " [changed]"
			}
		}
	}
}

// candidateCount prints the count line of one kind, with its new and changed lines when there is a base.
func candidateCount(kind int, candidates []reportLine, withBase bool) string {
	count, added, changed := 0, 0, 0
	for _, line := range candidates {
		if line.kind != kind {
			continue
		}
		count++
		switch line.mark {
		case " [new]":
			added++
		case " [changed]":
			changed++
		}
	}
	text := fmt.Sprintf("  (%d) %s: %d", kind, candidateKinds[kind], count)
	if withBase {
		text += fmt.Sprintf(", %d new, %d changed", added, changed)
	}
	return text + "\n"
}

// removedMarks lists, in the base's Features order, the ids critical in the base map and not in the current one.
func removedMarks(base, current testMap) string {
	critical := map[string]bool{}
	for _, f := range current.features {
		critical[f.id] = f.critical
	}
	var removed []string
	for _, f := range base.features {
		if f.critical && !critical[f.id] {
			removed = append(removed, f.id)
		}
	}
	if len(removed) == 0 {
		return "none"
	}
	return strings.Join(removed, ", ")
}
