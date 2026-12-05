package main

import (
	"cmp"
	"errors"
	"fmt"
	"go/build/constraint"
	"go/scanner"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

const mapFile = "TESTS.md"

// specFiles are where a Features id that is no guarantee must be named, whichever of them Git tracks.
var specFiles = []string{"spec/REQUIREMENTS.md", "spec/SPEC.md"}

// finding is one difference between the map and the repository: where it is (a map line, or a path) and what to
// change.
type finding struct {
	line    int
	path    string
	message string
	// row is the missing row, ready to paste, when the finding is one.
	row string
}

// String gives the finding as it is printed: the map line, or the path and line, then what to change.
func (f finding) String() string {
	place := f.path
	if place == "" {
		place = mapFile
	}
	if f.line > 0 {
		place += ":" + strconv.Itoa(f.line)
	}
	return place + ": " + f.message
}

// repository reads tracked files through a root opened at the repository's top, so no read leaves it.
type repository struct {
	root    *os.Root
	tracked map[string]bool
}

// regular returns the finding that a tracked file is no regular file on disk, or nil when it is one.
func (r repository) regular(name string) *finding {
	info, err := r.root.Stat(name)
	if err == nil && info.Mode().IsRegular() {
		return nil
	}
	return &finding{path: name, message: fmt.Sprintf("%s is not a regular file on disk (deleted, a submodule or a link out of the repository): the check needs a full checkout", name)}
}

// read returns a tracked file's text, or the finding that it cannot be read.
func (r repository) read(name string) (string, *finding) {
	if problem := r.regular(name); problem != nil {
		return "", problem
	}
	content, err := r.root.ReadFile(name)
	if err != nil {
		return "", &finding{path: name, message: fmt.Sprintf("%s could not be read: %v", name, err)}
	}
	return string(content), nil
}

func (r repository) onDisk(name string) bool {
	_, err := r.root.Stat(name)
	return err == nil
}

// claim is a file a reader claims: the level it places the file at and the tests that are its rows.
type claim struct {
	level string
	// tests are the Go reader's tests in source order, or the one per-file row, named "", of a placed file.
	tests []string
	by    string
	// reported marks a file whose own finding is printed; rows naming it count as written.
	reported bool
}

const (
	byGoReader  = "the Go reader"
	byFilesLine = "a files line"
)

type rowKey struct{ test, file string }

// comparison holds what the readers found and what the map says, while the findings between them are collected.
type comparison struct {
	repo       repository
	tests      testMap
	guarantees map[string]int
	claims     map[string]claim
	// cited holds, per id, the level of each row that cites it.
	cited map[string][]string
	// rows are the test rows that count, as the report reads them.
	rows []reportRow
	// spec holds the ids the tracked specification files name; specProblem is set when one cannot be read.
	spec        map[string]bool
	specProblem *finding
	findings    []finding
}

// check compares the map at the repository's top with the tracked files there and returns the findings and the
// number of rows. A map that does not read as the format gives only its format findings.
func check(root *os.Root, tracked []string) ([]finding, int) {
	c, stop := compare(root, tracked)
	if c == nil {
		return sortFindings(stop), 0
	}
	return sortFindings(c.findings), len(c.tests.rows)
}

// compare reads the map and the README's guarantees and compares them with the tracked files. When the map is
// missing, or either does not read as its format, it returns no comparison and the findings that stop it.
func compare(root *os.Root, tracked []string) (*comparison, []finding) {
	repo := repository{root: root, tracked: map[string]bool{}}
	for _, file := range tracked {
		repo.tracked[file] = true
	}
	guarantees := map[string]int{}
	var findings, parts []finding // parts are no format error: they are reported whether the comparison runs or not
	if repo.tracked["README.md"] {
		readme, problem := repo.read("README.md")
		if problem != nil {
			findings = append(findings, *problem)
		} else {
			guarantees, findings, parts = parseGuarantees(readme)
		}
	}
	if !repo.tracked[mapFile] {
		message := "no TESTS.md at the repository's top: write one (docs/test-map.md in commons)"
		if repo.onDisk(mapFile) {
			message = "TESTS.md is not in Git: stage it with git add"
		}
		return nil, append(append(findings, finding{path: mapFile, message: message}), parts...)
	}
	text, problem := repo.read(mapFile)
	if problem != nil {
		return nil, append(append(findings, *problem), parts...)
	}
	tests, more := parseMap(text)
	if findings = append(more, findings...); len(findings) > 0 {
		return nil, append(findings, parts...)
	}
	c := &comparison{repo: repo, tests: tests, guarantees: guarantees, claims: map[string]claim{}, cited: map[string][]string{}}
	for _, part := range parts {
		c.add(part)
	}
	c.readGoFiles(tracked)
	c.placeFiles(tracked)
	for _, entry := range tests.rows {
		c.compareRow(entry)
	}
	c.reportMissingRows(tracked)
	c.checkFeatures()
	c.checkKept()
	return c, nil
}

func (c *comparison) add(f finding) {
	c.findings = append(c.findings, f)
}

func (c *comparison) readGoFiles(tracked []string) {
	var files []string
	for _, file := range tracked {
		if isGoTestFile(file) {
			files = append(files, file)
		}
	}
	if len(files) > 0 && len(c.tests.GoLines) == 0 {
		c.add(finding{line: 1, message: fmt.Sprintf("%d Go test files are tracked and the block has no go line: add `go <level>: <tags>` lines, the untagged one first", len(files))})
		for _, file := range files {
			c.claims[file] = claim{reported: true}
		}
		return
	}
	for _, file := range files {
		c.claims[file] = c.readGoFile(file)
	}
}

// readGoFile claims one Go test file: its level and tests, or, once its own finding is reported, as reported.
func (c *comparison) readGoFile(file string) claim {
	reported := claim{reported: true}
	src, problem := c.repo.read(file)
	if problem != nil {
		c.add(*problem)
		return reported
	}
	tests, err := goTests(file, []byte(src))
	if err != nil {
		c.add(parseFinding(file, err))
		return reported
	}
	if len(tests) == 0 {
		return claim{by: byGoReader}
	}
	level, err := goLevel(c.tests.GoLines, file, []byte(src))
	switch {
	case err != nil:
		c.add(finding{path: file, message: fmt.Sprintf("its build constraint does not parse: %v", err)})
		return reported
	case level == "":
		c.add(finding{path: file, message: fmt.Sprintf("holds tests and builds under no go line (%s): add a go line with the tags its suite passes", buildConstraint(src))})
		return reported
	}
	return claim{level: level, tests: tests, by: byGoReader}
}

// parseFinding reports where a test file stops parsing; its rows are not reported again.
func parseFinding(file string, err error) finding {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return finding{path: file, line: list[0].Pos.Line, message: fmt.Sprintf("does not parse: %s (go test fails on it too)", list[0].Msg)}
	}
	return finding{path: file, message: fmt.Sprintf("does not parse: %v", err)}
}

// buildConstraint returns the file's build constraint line as written, for a finding to show.
func buildConstraint(src string) string {
	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if constraint.IsGoBuild(line) || constraint.IsPlusBuild(line) {
			return line
		}
	}
	return "its file name's platform suffix"
}

func (c *comparison) placeFiles(tracked []string) {
	placed, findings := placeFiles(c.tests.FileLines, tracked)
	c.findings = append(c.findings, findings...)
	// The only finding placeFiles makes about a file it places is that two levels place it; its rows count as written.
	twice := map[string]bool{}
	for _, f := range findings {
		twice[f.path] = true
	}
	for file, level := range placed {
		reported := twice[file] || c.reportIrregular(file)
		c.claims[file] = claim{level: level, tests: []string{""}, by: byFilesLine, reported: reported}
	}
}

// reportIrregular reports a file that is no regular file on disk; true when it did.
func (c *comparison) reportIrregular(file string) bool {
	problem := c.repo.regular(file)
	if problem != nil {
		c.add(*problem)
	}
	return problem != nil
}

// compareRow checks one row against the reader that claims its file, then its id cells.
func (c *comparison) compareRow(entry row) {
	level, counts := c.rowLevel(entry)
	ids := c.rowIDs(entry)
	if !counts {
		return
	}
	for _, id := range ids {
		c.cited[id] = append(c.cited[id], level)
	}
	// The report takes only rows whose test a reader found in a file it read; a gone or misnamed test counts
	// nowhere there, though its ids still count for the check until its Test cell is fixed.
	if claimed, ok := c.claims[entry.file]; ok && (claimed.reported || !slices.Contains(claimed.tests, entry.test)) {
		return
	}
	c.rows = appendTestRow(c.rows, c.tests, entry, level, ids)
}

// rowLevel returns the level a row counts at, or false when the row covers nothing.
func (c *comparison) rowLevel(entry row) (string, bool) {
	file := entry.file
	if claimed, ok := c.claims[file]; ok {
		return c.claimedLevel(entry, claimed)
	}
	switch {
	case !c.repo.tracked[file] && c.repo.tracked[path.Clean(file)]:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s: write the path as Git lists it: %s", file, path.Clean(file))})
	case !c.repo.tracked[file] && c.repo.onDisk(file):
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not in Git: stage it with git add", file)})
	case !c.repo.tracked[file]:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not in Git and not on disk: the file was removed; remove the row", file)})
	case !c.tests.RunLevels[entry.level]:
		runLevels := "the block names none"
		if len(c.tests.RunLevels) > 0 {
			runLevels = "run levels: " + strings.Join(slices.Sorted(maps.Keys(c.tests.RunLevels)), ", ")
		}
		c.add(finding{line: entry.line, message: fmt.Sprintf("no line places %s and %s is no run level (%s): add a files line for it, fix the level, or remove the row", file, entry.level, runLevels)})
	case entry.test == "":
		c.add(finding{line: entry.line, message: fmt.Sprintf("a run row names its run in Test: no reader claims %s", file)})
		return entry.level, true
	default:
		if c.reportIrregular(file) {
			c.claims[file] = claim{reported: true}
		}
		return entry.level, true
	}
	return "", false
}

// claimedLevel checks a row against the reader that claims its file: the row's test must be one the reader found,
// at the level it places the file at.
func (c *comparison) claimedLevel(entry row, claimed claim) (string, bool) {
	file := entry.file
	switch {
	case claimed.reported:
		return entry.level, true
	case slices.Contains(claimed.tests, entry.test):
		if entry.level != claimed.level {
			c.add(finding{line: entry.line, message: fmt.Sprintf("level %s: %s places it at %s; write %s", entry.level, claimed.by, claimed.level, claimed.level)})
		}
		return claimed.level, true
	case claimed.by == byFilesLine:
		c.add(finding{line: entry.line, message: fmt.Sprintf("a files line places %s, so its row leaves Test empty", file)})
	case entry.test == "":
		c.add(finding{line: entry.line, message: fmt.Sprintf("a row for %s names its test: the Go reader claims the file and lists its tests one row each", file)})
	default:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not a test in %s: the Go reader claims %s and only the tests it finds there are rows; fix the name or remove the row", entry.test, file, file)})
	}
	// The row's ids still count at the file's level: fixing its Test cell is the one edit, not a new row.
	return claimed.level, true
}

// rowIDs reads both id cells of a row; an empty cell is reported, and the other still counts.
func (c *comparison) rowIDs(entry row) []string {
	if entry.requirements.empty || entry.guarantees.empty {
		c.add(finding{line: entry.line, message: "ids not filled: write the ids this test proves, or — when it pins none"})
	}
	return append(c.cellIDs(entry, entry.requirements, false), c.cellIDs(entry, entry.guarantees, true)...)
}

// cellIDs returns the known ids of one id cell that stand in their column, and reports the others.
func (c *comparison) cellIDs(entry row, cell idCell, inGuarantees bool) []string {
	var ids []string
	for _, field := range cell.fields {
		members, err := idsOfField(field)
		if err != nil {
			c.add(finding{line: entry.line, message: err.Error()})
			continue
		}
		for _, id := range members {
			if c.checkID(entry, id, inGuarantees) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (c *comparison) checkID(entry row, id string, inGuarantees bool) bool {
	if !c.known(id) {
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not a known id: list it under Features, as a README guarantee or as a rule", id)})
		return false
	}
	// A known id in the wrong column still counts: moving it is the one edit.
	isGuarantee := guaranteeID.MatchString(id)
	switch {
	case isGuarantee && !inGuarantees:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s belongs in the Guarantees column", id)})
	case !isGuarantee && inGuarantees:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s belongs in the Requirements column", id)})
	}
	return true
}

func (c *comparison) known(id string) bool {
	if c.guarantees[id] != 0 || c.tests.rules[id] != 0 {
		return true
	}
	return slices.ContainsFunc(c.tests.features, func(f feature) bool { return f.id == id })
}

// reportMissingRows asks for a row for every test and placed file the map lacks. A placed file any row names has its
// row: a wrong Test cell there is that row's finding.
func (c *comparison) reportMissingRows(tracked []string) {
	rows := map[rowKey]bool{}
	named := map[string]bool{}
	for _, entry := range c.tests.rows {
		rows[rowKey{entry.test, entry.file}] = true
		named[entry.file] = true
	}
	for _, file := range tracked {
		claimed := c.claims[file]
		if claimed.reported || len(claimed.tests) == 0 || (claimed.by == byFilesLine && named[file]) {
			continue
		}
		if strings.ContainsAny(file, "|\n\r") {
			c.add(finding{path: file, message: "its name holds a pipe or a line break, which a table row cannot hold: rename the file"})
			continue
		}
		first := true
		for _, test := range claimed.tests {
			if !rows[rowKey{test, file}] {
				c.add(c.missingRow(file, test, claimed, first))
				first = false
			}
		}
	}
}

// missingRow asks for the row of one test; the first missing one of a file names the rows there that already carry
// ids, which it may belong in.
func (c *comparison) missingRow(file, test string, claimed claim, first bool) finding {
	message := "no row for this file: paste it from the rows below and fill its ids"
	if test != "" {
		message = test + " has no row: paste it from the rows below and fill its ids"
	}
	if first {
		if extend := c.extendHint(file, claimed.tests); extend != "" {
			message += "; first check whether it belongs in " + extend
		}
	}
	return finding{path: file, message: message, row: fmt.Sprintf("| %s | %s | %s |  |  |", test, file, claimed.level)}
}

// extendHint names the rows of tests the file still holds that carry ids: "extend TestA (FR-001), extend TestB (G-2)".
// One Go file has one level, so these rows are at the missing test's level.
func (c *comparison) extendHint(file string, tests []string) string {
	var hints []string
	for _, entry := range c.tests.rows {
		if entry.file != file || entry.test == "" || !slices.Contains(tests, entry.test) {
			continue
		}
		ids := slices.Concat(entry.requirements.fields, entry.guarantees.fields)
		if len(ids) > 0 {
			hints = append(hints, fmt.Sprintf("extend %s (%s)", entry.test, strings.Join(ids, ", ")))
		}
	}
	return strings.Join(hints, ", ")
}

// checkFeatures wants each Features id named in its source and covered, a critical one by a test row, and each
// README guarantee covered.
func (c *comparison) checkFeatures() {
	spec, specRead := c.readSpec()
	c.spec = spec
	listed := map[string]bool{}
	for _, f := range c.tests.features {
		listed[f.id] = true
		isGuarantee := guaranteeID.MatchString(f.id)
		switch {
		case isGuarantee && c.guarantees[f.id] == 0:
			c.add(finding{line: f.line, message: fmt.Sprintf("%s is not a README guarantee: add it to the README's Guarantees, or remove it here", f.id)})
		case !isGuarantee && len(specRead) > 0 && !spec[f.id]:
			c.add(finding{line: f.line, message: fmt.Sprintf("%s is not in %s: list only ids the specification names", f.id, strings.Join(specRead, " or "))})
		default:
			c.checkCovered(f.id, f.critical, finding{line: f.line})
		}
	}
	byLine := func(a, b string) int { return c.guarantees[a] - c.guarantees[b] }
	for _, id := range slices.SortedFunc(maps.Keys(c.guarantees), byLine) {
		if !listed[id] {
			c.checkCovered(id, false, finding{path: "README.md", line: c.guarantees[id]})
		}
	}
}

func (c *comparison) checkCovered(id string, critical bool, at finding) {
	cites := c.cited[id]
	switch {
	case len(cites) == 0:
		at.message = fmt.Sprintf("%s has no row: map the test that proves it", id)
	case critical && !slices.ContainsFunc(cites, func(level string) bool { return !c.tests.RunLevels[level] }):
		at.message = fmt.Sprintf("%s is critical and only run rows cite it: map a test that proves it", id)
	default:
		return
	}
	c.add(at)
}

// readSpec returns the ids the tracked specification files name, and which files those were.
func (c *comparison) readSpec() (map[string]bool, []string) {
	ids := map[string]bool{}
	var read []string
	for _, name := range specFiles {
		if !c.repo.tracked[name] {
			continue
		}
		text, problem := c.repo.read(name)
		if problem != nil {
			c.add(*problem)
			c.specProblem = problem
			return nil, nil
		}
		maps.Copy(ids, specIDs(text))
		read = append(read, name)
	}
	return ids, read
}

func (c *comparison) checkKept() {
	for _, entry := range c.tests.kept {
		message := c.keptProblem(entry)
		if message != "" {
			c.add(finding{line: entry.line, message: message})
		}
	}
}

// keptProblem says why a Kept entry no longer holds, or "" when it does.
func (c *comparison) keptProblem(entry keptEntry) string {
	levels := distinct(entry.levels)
	switch {
	case !c.known(entry.id):
		return fmt.Sprintf("%s is not a known id: remove the entry", entry.id)
	case entry.reason == "":
		return fmt.Sprintf("%s: the reason names the fault the second level catches", entry.id)
	case len(levels) < 2:
		return fmt.Sprintf("%s: a Kept entry names two distinct levels", entry.id)
	}
	for _, level := range levels {
		if c.tests.RunLevels[level] {
			return fmt.Sprintf("%s: %s is a run level; Kept names test levels only", entry.id, level)
		}
		if !slices.Contains(c.cited[entry.id], level) {
			return fmt.Sprintf("no test row at %s cites %s: remove the level or the entry", level, entry.id)
		}
	}
	return ""
}

// tree is the comparison as the report counts it.
func (c *comparison) tree() tree { return tree{tests: c.tests, rows: c.rows, spec: c.spec} }

// distinct returns values without repeats, each where it first appears.
func distinct(values []string) []string {
	var once []string
	for _, value := range values {
		if !slices.Contains(once, value) {
			once = append(once, value)
		}
	}
	return once
}

// sortFindings orders findings by map line first, then by path and line.
func sortFindings(findings []finding) []finding {
	slices.SortStableFunc(findings, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line))
	})
	return findings
}
