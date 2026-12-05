package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/zh0platform/commons/internal/format"
)

// testMap is a repository's TESTS.md as read: the declaration block, the built ids, the rows, the kept duplicates
// and the rules.
type testMap struct {
	format.Declaration
	features []feature
	rows     []row
	kept     []keptEntry
	rules    map[string]int
	// noBlock marks a text without any `testmap` fence, which the report reads as an empty map at the base; a fence
	// after the first heading is a finding instead.
	noBlock bool
}

// feature is one built id listed under Features, a range bullet giving one per member.
type feature struct {
	id       string
	critical bool
	line     int
}

// row is one line of the Tests table. Its id cells are kept as written; the check resolves them against the known
// ids.
type row struct {
	test, file, level        string
	requirements, guarantees idCell
	line                     int
}

// idCell is an id cell: its comma-separated fields, none for `—`, or empty when nothing is filled in yet.
type idCell struct {
	fields []string
	empty  bool
}

// keptEntry excuses one id at several levels, with the fault the second level catches.
type keptEntry struct {
	id     string
	levels []string
	reason string
	line   int
}

const (
	pinsNothing = "—"
	testsHeader = "Test | File | Level | Requirements | Guarantees"
	keptHeader  = "Id | Levels | Reason"
)

var (
	featureBullet  = regexp.MustCompile(`^- \*\*([^*]+)\*\*(?: to \*\*([^*]+)\*\*)?( \(critical\))?:`)
	ruleBullet     = regexp.MustCompile(`^- \*\*(R-[0-9]+)\*\*`)
	guaranteeEntry = regexp.MustCompile(`^- \*\*[^*]+\*\*: (G-[0-9]+)\. `)
	guaranteeID    = regexp.MustCompile(`^G-[0-9]+$`)
	ruleID         = regexp.MustCompile(`^R-[0-9]+$`)
	separatorCell  = regexp.MustCompile(`^:?-+:?$`)
	idRun          = regexp.MustCompile(`[A-Za-z0-9-]+`)
	// specRange's first end ends in -digits, so a word before " to " ("applies to FR-1 to FR-3") does not hide a range.
	specRange = regexp.MustCompile(`([A-Za-z0-9-]*-[0-9]+)(?: to |–)([A-Za-z0-9-]+)`)
)

// parseMap reads TESTS.md. The findings are format findings: a map that has any is not compared with the
// repository.
func parseMap(text string) (testMap, []finding) {
	doc := format.ReadMarkdown(text)
	var tests testMap
	blocks := doc.LeadingFences("testmap")
	switch {
	case len(blocks) == 0:
		tests.noBlock = !slices.ContainsFunc(doc.Fences, func(block format.Fence) bool { return block.Info == "testmap" })
		return tests, []finding{{line: 1, message: "no `testmap` block before the first `## ` heading: declare the levels there (docs/test-map.md)"}}
	case !blocks[0].Closed:
		return tests, []finding{{line: blocks[0].Line, message: "the `testmap` block is not closed: end it with ```"}}
	}
	var findings []finding
	for _, extra := range blocks[1:] {
		findings = append(findings, finding{line: extra.Line, message: "a second `testmap` block: keep one, at the top"})
	}
	block, blockFindings := format.ParseDeclaration(blocks[0].Body)
	tests.Declaration = block
	for _, problem := range blockFindings {
		findings = append(findings, finding{line: problem.Line, message: problem.Message})
	}

	sections := map[string]format.Section{}
	for _, part := range doc.Sections {
		switch part.Name {
		case "Features", "Tests", "Kept", "Rules":
			if _, seen := sections[part.Name]; seen {
				findings = append(findings, finding{line: part.Line, message: fmt.Sprintf("`## %s` appears twice: merge the two", part.Name)})
				continue
			}
			sections[part.Name] = part
		}
	}
	if tests, ok := sections["Tests"]; !ok {
		findings = append(findings, finding{line: 1, message: "no `## Tests` section: the rows go in its table"})
	} else if !slices.ContainsFunc(tests.Body, func(line format.Line) bool { return strings.HasPrefix(strings.TrimSpace(line.Text), "|") }) {
		findings = append(findings, finding{line: tests.Line, message: "`## Tests` holds no table: write the header `| " + testsHeader + " |` and its separator row"})
	}
	var more []finding
	tests.features, more = parseFeatures(sections["Features"].Body)
	findings = append(findings, more...)
	tests.rows, more = parseRows(sections["Tests"].Body)
	findings = append(findings, more...)
	tests.kept, more = parseKept(sections["Kept"].Body)
	findings = append(findings, more...)
	tests.rules, more = parseRules(sections["Rules"].Body)
	findings = append(findings, more...)
	return tests, findings
}

func parseFeatures(lines []format.Line) ([]feature, []finding) {
	var features []feature
	var findings []finding
	seen := map[string]bool{}
	for _, line := range lines {
		if !strings.HasPrefix(line.Text, "- ") {
			if strings.HasPrefix(line.Text, "  ") && strings.Contains(line.Text, "(critical)") {
				findings = append(findings, finding{line: line.Number, message: "`(critical)` stands before the colon, or the mark is not read"})
			}
			continue
		}
		parts := featureBullet.FindStringSubmatchIndex(line.Text)
		if parts == nil {
			findings = append(findings, finding{line: line.Number, message: "a Features bullet reads `- **ID**: label` or `- **A** to **B**: label`, with ` (critical)` before the colon"})
			continue
		}
		first, last, critical := line.Text[parts[2]:parts[3]], "", parts[6] >= 0
		if parts[4] >= 0 {
			last = line.Text[parts[4]:parts[5]]
		}
		if strings.Contains(line.Text[parts[1]:], "(critical)") {
			findings = append(findings, finding{line: line.Number, message: "`(critical)` stands before the colon, or the mark is not read"})
			continue
		}
		ids := []string{first}
		if last != "" {
			var err error
			if ids, err = expandRange(first, last); err != nil {
				findings = append(findings, finding{line: line.Number, message: err.Error()})
				continue
			}
		}
		for _, id := range ids {
			switch {
			case ruleID.MatchString(id):
				findings = append(findings, finding{line: line.Number, message: fmt.Sprintf("%s is a rule: rules are listed under Rules, never in Features", id)})
			case guaranteeID.MatchString(id) && !critical:
				findings = append(findings, finding{line: line.Number, message: fmt.Sprintf("%s is a README guarantee: it is listed in Features only to mark it critical", id)})
			case seen[id]:
				findings = append(findings, finding{line: line.Number, message: fmt.Sprintf("%s is listed twice in Features", id)})
			case !idForm.MatchString(id):
				findings = append(findings, finding{line: line.Number, message: fmt.Sprintf("%q is not an id (letters, digits and hyphens)", id)})
			default:
				seen[id] = true
				features = append(features, feature{id: id, critical: critical, line: line.Number})
			}
		}
	}
	return features, findings
}

func parseRows(lines []format.Line) ([]row, []finding) {
	cells, findings := readTable(lines, testsHeader)
	var rows []row
	seen := map[string]bool{}
	for _, line := range cells {
		entry := row{test: unquote(line.cells[0]), file: unquote(line.cells[1]), level: line.cells[2],
			requirements: readIDCell(line.cells[3]), guarantees: readIDCell(line.cells[4]), line: line.number}
		key := entry.test + "\x00" + entry.file
		switch {
		case entry.file == "":
			findings = append(findings, finding{line: line.number, message: "File is empty: every row names the file its test is in"})
		case seen[key]:
			subject := entry.file
			if entry.test != "" {
				subject = entry.test + " in " + entry.file
			}
			findings = append(findings, finding{line: line.number, message: fmt.Sprintf("a second row for %s: one row per test, or per file a files line places", subject)})
		default:
			seen[key] = true
			rows = append(rows, entry)
		}
	}
	return rows, findings
}

func parseKept(lines []format.Line) ([]keptEntry, []finding) {
	cells, findings := readTable(lines, keptHeader)
	var kept []keptEntry
	seen := map[string]bool{}
	for _, line := range cells {
		entry := keptEntry{id: line.cells[0], reason: line.cells[2], line: line.number}
		for level := range strings.SplitSeq(line.cells[1], ",") {
			entry.levels = append(entry.levels, strings.TrimSpace(level))
		}
		switch {
		case !idForm.MatchString(entry.id):
			findings = append(findings, finding{line: line.number, message: fmt.Sprintf("%q: a Kept entry names one id, no range", entry.id)})
		case seen[entry.id]:
			findings = append(findings, finding{line: line.number, message: fmt.Sprintf("%s is kept twice: one entry per id", entry.id)})
		default:
			seen[entry.id] = true
			kept = append(kept, entry)
		}
	}
	return kept, findings
}

func parseRules(lines []format.Line) (map[string]int, []finding) {
	return readIDBullets(lines, ruleBullet, "", "a Rules bullet reads `- **R-n**` and then the rule", "Rules")
}

// readIDBullets reads bullets that each carry one id, the form's first group, and returns the line of each. A bullet
// not in the form and an id listed twice are findings in the file at path ("" for the map).
func readIDBullets(lines []format.Line, form *regexp.Regexp, path, formMessage, list string) (map[string]int, []finding) {
	ids := map[string]int{}
	var findings []finding
	for _, line := range lines {
		if !strings.HasPrefix(line.Text, "- ") {
			continue
		}
		parts := form.FindStringSubmatch(line.Text)
		switch {
		case parts == nil:
			findings = append(findings, finding{path: path, line: line.Number, message: formMessage})
		case ids[parts[1]] != 0:
			findings = append(findings, finding{path: path, line: line.Number, message: fmt.Sprintf("%s is listed twice in %s", parts[1], list)})
		default:
			ids[parts[1]] = line.Number
		}
	}
	return ids, findings
}

type tableLine struct {
	number int
	cells  []string
}

// readTable reads the one table of a section: the first line starting with `|` begins it, and it ends at the first
// line that does not. Prose around it is free; a second table is a finding.
func readTable(lines []format.Line, header string) ([]tableLine, []finding) {
	var table []format.Line
	var findings []finding
	ended := false
	for _, line := range lines {
		isRow := strings.HasPrefix(strings.TrimSpace(line.Text), "|")
		switch {
		case isRow && ended:
			return nil, []finding{{line: line.Number, message: "a second table in this section: keep one"}}
		case isRow:
			table = append(table, line)
		case len(table) > 0:
			ended = true
		}
	}
	if len(table) == 0 {
		return nil, nil
	}
	columns := strings.Split(header, " | ")
	headerCells, ok := splitRow(table[0].Text)
	if !ok || !slices.Equal(headerCells, columns) {
		return nil, []finding{{line: table[0].Number, message: fmt.Sprintf("the table's header reads `| %s |`", header)}}
	}
	if len(table) < 2 || !isSeparator(table[1].Text, len(columns)) {
		return nil, []finding{{line: table[0].Number + 1, message: "the header is followed by a separator row, `|---|` per column"}}
	}
	var rows []tableLine
	for _, line := range table[2:] {
		cells, ok := splitRow(line.Text)
		switch {
		case !ok:
			findings = append(findings, finding{line: line.Number, message: "a row starts and ends with a pipe (outer pipes)"})
		case len(cells) != len(columns):
			findings = append(findings, finding{line: line.Number, message: fmt.Sprintf("a row has %d cells, want %d", len(cells), len(columns))})
		default:
			rows = append(rows, tableLine{number: line.Number, cells: cells})
		}
	}
	return rows, findings
}

func splitRow(text string) ([]string, bool) {
	text = strings.TrimSpace(text)
	if len(text) < 2 || !strings.HasPrefix(text, "|") || !strings.HasSuffix(text, "|") {
		return nil, false
	}
	cells := strings.Split(text[1:len(text)-1], "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells, true
}

func isSeparator(text string, columns int) bool {
	cells, ok := splitRow(text)
	if !ok || len(cells) != columns {
		return false
	}
	for _, cell := range cells {
		if !separatorCell.MatchString(cell) {
			return false
		}
	}
	return true
}

func unquote(cell string) string {
	if len(cell) >= 2 && strings.HasPrefix(cell, "`") && strings.HasSuffix(cell, "`") {
		return cell[1 : len(cell)-1]
	}
	return cell
}

func readIDCell(cell string) idCell {
	switch cell {
	case "":
		return idCell{empty: true}
	case pinsNothing:
		return idCell{}
	}
	var fields []string
	for field := range strings.SplitSeq(cell, ",") {
		fields = append(fields, strings.TrimSpace(field))
	}
	return idCell{fields: fields}
}

// parseGuarantees reads the README's `## Guarantees` entries as the workspace's check_guarantees.py does (a `- `
// line starts one, lines indented by two spaces continue it), each with its id in one place:
// `- **<kind>**: G-n. <promise>`. The third result holds the entries that name their tests: ordinary findings, not
// format errors.
func parseGuarantees(text string) (map[string]int, []finding, []finding) {
	lines := guaranteeLines(text)
	ids, findings := readIDBullets(lines, guaranteeEntry, "README.md", "a guarantee entry reads `- **<kind>**: G-n. <promise>`", "the guarantees")
	return ids, findings, testsParts(lines)
}

// guaranteeLines returns the lines of the README's `## Guarantees` sections, fences left out.
func guaranteeLines(text string) []format.Line {
	var lines []format.Line
	for _, part := range format.ReadMarkdown(text).Sections {
		if part.Name == "Guarantees" {
			lines = append(lines, part.Body...)
		}
	}
	return lines
}

// testsPart is the word Tests with its colon, plain or bold, which a guarantee entry does not hold.
var testsPart = regexp.MustCompile(`\bTests(\*\*)?:`)

// testsParts finds the guarantee entries (a `- ` line and the lines indented by two spaces after it) that name their
// tests outside code spans: TESTS.md maps them. Prose between entries is not read.
func testsParts(lines []format.Line) []finding {
	var findings []finding
	inEntry := false
	for _, line := range lines {
		inEntry = strings.HasPrefix(line.Text, "- ") || inEntry && strings.HasPrefix(line.Text, "  ")
		outside := []byte(line.Text)
		for _, span := range format.CodeSpans(line.Text) {
			for index := span[0]; index < span[1]; index++ {
				outside[index] = ' '
			}
		}
		if inEntry && testsPart.Match(outside) {
			findings = append(findings, finding{path: "README.md", line: line.Number, message: "a guarantee entry names its tests: remove the part, TESTS.md maps them"})
		}
	}
	return findings
}

// specIDs lists the whole ids a specification names, with the members of every range it writes (`A to B`, `A–B`).
func specIDs(text string) map[string]bool {
	ids := map[string]bool{}
	for _, run := range idRun.FindAllString(text, -1) {
		if idForm.MatchString(run) {
			ids[run] = true
		}
	}
	// Each search starts again at the last range's second end, which may begin the next range ("UTF-8 to K-1 to K-3").
	for rest := text; ; {
		match := specRange.FindStringSubmatchIndex(rest)
		if match == nil {
			return ids
		}
		members, _ := expandRange(rest[match[2]:match[3]], rest[match[4]:match[5]])
		for _, id := range members {
			ids[id] = true
		}
		rest = rest[match[4]:]
	}
}
