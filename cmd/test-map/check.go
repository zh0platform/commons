package main

import (
	"errors"
	"fmt"
	"go/scanner"
	"os"
	"slices"
	"strconv"
	"strings"
)

const mapFile = "TESTS.md"

// specFiles are where a Features id that is no guarantee must be named, whichever of them Git tracks.
var specFiles = []string{"spec/REQUIREMENTS.md", "spec/SPEC.md"}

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

// read returns a tracked file's text, or the finding that it is no regular file on disk.
func (r repository) read(name string) (string, *finding) {
	notRegular := &finding{path: name, message: fmt.Sprintf("%s is not a regular file on disk (deleted, a submodule or a link out of the repository): the check needs a full checkout", name)}
	info, err := r.root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return "", notRegular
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

// goFile is a Go test file as the Go reader sees it: its level and its tests, in source order.
type goFile struct {
	level string
	tests []string
}

// citation is one row naming one id, at the level the row counts at.
type citation struct {
	level string
	run   bool
}

// comparison holds what the readers found and what the map says, while the findings between them are collected.
type comparison struct {
	repo       repository
	tests      testMap
	guarantees map[string]int
	goFiles    map[string]goFile
	placed     map[string]string
	// reported holds files whose own finding is already printed; rows naming them are taken as written.
	reported map[string]bool
	matched  map[string]bool
	cited    map[string][]citation
	findings []finding
}

// check compares the map at the repository's top with the tracked files there and returns the findings and the
// number of rows. A map that does not read as the format gives only its format findings.
func check(root *os.Root, tracked []string) ([]finding, int) {
	repo := repository{root: root, tracked: map[string]bool{}}
	for _, file := range tracked {
		repo.tracked[file] = true
	}
	if !repo.tracked[mapFile] {
		if repo.onDisk(mapFile) {
			return []finding{{path: mapFile, message: "TESTS.md is not in Git: stage it with git add"}}, 0
		}
		return []finding{{path: mapFile, message: "no TESTS.md at the repository's top: write one (docs/test-map.md in commons)"}}, 0
	}
	text, problem := repo.read(mapFile)
	if problem != nil {
		return []finding{*problem}, 0
	}
	tests, findings := parseMap(text)
	guarantees := map[string]int{}
	if repo.tracked["README.md"] {
		readme, problem := repo.read("README.md")
		if problem != nil {
			return append(findings, *problem), 0
		}
		var more []finding
		guarantees, more = parseGuarantees(readme)
		findings = append(findings, more...)
	}
	if len(findings) > 0 {
		return sortFindings(findings), 0
	}
	c := comparison{repo: repo, tests: tests, guarantees: guarantees, goFiles: map[string]goFile{},
		reported: map[string]bool{}, matched: map[string]bool{}, cited: map[string][]citation{}}
	c.readGoFiles(tracked)
	c.placeFiles(tracked)
	for _, entry := range tests.rows {
		c.compareRow(entry)
	}
	c.reportMissingRows(tracked)
	c.checkFeatures()
	c.checkKept()
	return sortFindings(c.findings), len(tests.rows)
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
	if len(files) > 0 && len(c.tests.goLines) == 0 {
		c.add(finding{line: 1, message: fmt.Sprintf("%d Go test files are tracked and the block has no go line: add `go <level>: <tags>` lines, the untagged one first", len(files))})
		for _, file := range files {
			c.reported[file] = true
		}
		return
	}
	for _, file := range files {
		src, problem := c.repo.read(file)
		if problem != nil {
			c.add(*problem)
			c.reported[file] = true
			continue
		}
		tests, err := goTests(file, []byte(src))
		if err != nil {
			c.add(parseFinding(file, err))
			c.reported[file] = true
			continue
		}
		if len(tests) == 0 {
			c.goFiles[file] = goFile{}
			continue
		}
		level, err := goLevel(c.tests.goLines, file, []byte(src))
		switch {
		case err != nil:
			c.add(finding{path: file, message: fmt.Sprintf("its build constraint does not parse: %v", err)})
			c.reported[file] = true
		case level == "":
			c.add(finding{path: file, message: fmt.Sprintf("holds tests and builds under no go line (%s): add a go line with the tags its suite passes", buildConstraint(src))})
			c.reported[file] = true
		default:
			c.goFiles[file] = goFile{level: level, tests: tests}
		}
	}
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
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if strings.HasPrefix(line, "//go:build ") || strings.HasPrefix(line, "// +build ") {
			return line
		}
	}
	return "its file name's platform suffix"
}

func (c *comparison) placeFiles(tracked []string) {
	placed, findings := placeFiles(c.tests.fileLines, tracked)
	c.findings = append(c.findings, findings...)
	c.placed = placed
	for file := range placed {
		if _, problem := c.repo.read(file); problem != nil {
			c.add(*problem)
			c.reported[file] = true
		}
	}
}

// compareRow checks one row against the reader that claims its file, then its id cells.
func (c *comparison) compareRow(entry row) {
	level, counts := c.rowLevel(entry)
	ids, filled := c.rowIDs(entry)
	if !counts || !filled {
		return
	}
	for _, id := range ids {
		c.cited[id] = append(c.cited[id], citation{level: level, run: c.tests.runLevels[level]})
	}
}

// rowLevel returns the level a row counts at, or false when the row covers nothing.
func (c *comparison) rowLevel(entry row) (string, bool) {
	file := entry.file
	key := entry.test + "\x00" + file
	switch {
	case c.reported[file]:
		return entry.level, true
	case isGoTestFile(file) && c.repo.tracked[file] && entry.test == "":
		c.add(finding{line: entry.line, message: fmt.Sprintf("a row for %s names its test: the Go reader claims the file and lists its tests one row each", file)})
	case isGoTestFile(file) && c.repo.tracked[file]:
		found := c.goFiles[file]
		if !slices.Contains(found.tests, entry.test) {
			c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not a test in %s: the Go reader claims %s and only the tests it finds there are rows; fix the name or remove the row", entry.test, file, file)})
			return "", false
		}
		c.matched[key] = true
		c.checkLevel(entry, found.level, "the Go reader")
		return found.level, true
	case c.placed[file] != "":
		if entry.test != "" {
			c.add(finding{line: entry.line, message: fmt.Sprintf("a files line places %s, so its row leaves Test empty", file)})
			return "", false
		}
		c.matched[key] = true
		c.checkLevel(entry, c.placed[file], "a files line")
		return c.placed[file], true
	case !c.repo.tracked[file] && c.repo.onDisk(file):
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not in Git: stage it with git add", file)})
	case !c.repo.tracked[file]:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not in Git and not on disk: the file was removed; remove the row", file)})
	case !c.tests.runLevels[entry.level]:
		c.add(finding{line: entry.line, message: fmt.Sprintf("no line places %s and %s is no run level (run levels: %s): add a files line for it, fix the level, or remove the row", file, entry.level, strings.Join(c.runLevels(), ", "))})
	case entry.test == "":
		c.add(finding{line: entry.line, message: fmt.Sprintf("a run row names its run in Test: no reader claims %s", file)})
		return entry.level, true
	default:
		if _, problem := c.repo.read(file); problem != nil {
			c.add(*problem)
		}
		return entry.level, true
	}
	return "", false
}

func (c *comparison) runLevels() []string {
	var levels []string
	for level := range c.tests.runLevels {
		levels = append(levels, level)
	}
	slices.Sort(levels)
	return levels
}

func (c *comparison) checkLevel(entry row, derived, by string) {
	if entry.level != derived {
		c.add(finding{line: entry.line, message: fmt.Sprintf("level %s: %s places it at %s; write %s", entry.level, by, derived, derived)})
	}
}

// rowIDs reads both id cells of a row; false when a cell is not filled in yet.
func (c *comparison) rowIDs(entry row) ([]string, bool) {
	if entry.requirements.empty || entry.guarantees.empty {
		c.add(finding{line: entry.line, message: "ids not filled: write the ids this test proves, or — when it pins none"})
		return nil, false
	}
	var ids []string
	for _, column := range []struct {
		cell       idCell
		guarantees bool
	}{{entry.requirements, false}, {entry.guarantees, true}} {
		for _, field := range column.cell.fields {
			members, err := idsOfField(field)
			if err != nil {
				c.add(finding{line: entry.line, message: err.Error()})
				continue
			}
			for _, id := range members {
				if c.checkID(entry, id, column.guarantees) {
					ids = append(ids, id)
				}
			}
		}
	}
	return ids, true
}

func (c *comparison) checkID(entry row, id string, inGuarantees bool) bool {
	isGuarantee := guaranteeID.MatchString(id)
	switch {
	case isGuarantee && !inGuarantees:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s belongs in the Guarantees column", id)})
	case !isGuarantee && inGuarantees:
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s belongs in the Requirements column", id)})
	case !c.known(id):
		c.add(finding{line: entry.line, message: fmt.Sprintf("%s is not a known id: list it under Features, as a README guarantee or as a rule", id)})
	default:
		return true
	}
	return false
}

func (c *comparison) known(id string) bool {
	if c.guarantees[id] != 0 || c.tests.rules[id] != 0 {
		return true
	}
	return slices.ContainsFunc(c.tests.features, func(f feature) bool { return f.id == id })
}

// reportMissingRows asks for a row for every test and placed file the map lacks; the first missing test of a file
// and level names the rows there that already carry ids, which it may belong in.
func (c *comparison) reportMissingRows(tracked []string) {
	hinted := map[string]bool{}
	for _, file := range tracked {
		found, isGo := c.goFiles[file]
		level := c.placed[file]
		tests := []string{""}
		if isGo {
			level, tests = found.level, found.tests
		} else if level == "" || c.reported[file] {
			continue
		}
		if strings.ContainsAny(file, "|\n\r") {
			c.add(finding{path: file, message: "its name holds a pipe or a line break, which a table row cannot hold: rename the file"})
			continue
		}
		for _, test := range tests {
			if c.matched[test+"\x00"+file] {
				continue
			}
			message := "no row for this file: paste it from the rows below and fill its ids"
			if test != "" {
				message = test + " has no row: paste it from the rows below and fill its ids"
			}
			if extend := c.extendHint(file, level); extend != "" && !hinted[file+"\x00"+level] {
				hinted[file+"\x00"+level] = true
				message += "; first check whether it belongs in " + extend
			}
			c.add(finding{path: file, message: message, row: fmt.Sprintf("| %s | %s | %s |  |  |", test, file, level)})
		}
	}
}

// extendHint names the rows of one file and level that carry ids: "extend TestA (FR-001), extend TestB (G-2)".
func (c *comparison) extendHint(file, level string) string {
	var hints []string
	for _, entry := range c.tests.rows {
		if entry.file != file || entry.level != level {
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
	ids := make([]string, 0, len(c.guarantees))
	for id := range c.guarantees {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return c.guarantees[a] - c.guarantees[b] })
	for _, id := range ids {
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
	case critical && !slices.ContainsFunc(cites, func(cite citation) bool { return !cite.run }):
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
			return nil, nil
		}
		for id := range specIDs(text) {
			ids[id] = true
		}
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
	var levels []string
	for _, level := range entry.levels {
		if !slices.Contains(levels, level) {
			levels = append(levels, level)
		}
	}
	switch {
	case !c.known(entry.id):
		return fmt.Sprintf("%s is not a known id: remove the entry", entry.id)
	case entry.reason == "":
		return fmt.Sprintf("%s: the reason names the fault the second level catches", entry.id)
	case len(levels) < 2:
		return fmt.Sprintf("%s: a Kept entry names two distinct levels", entry.id)
	}
	for _, level := range levels {
		if c.tests.runLevels[level] {
			return fmt.Sprintf("%s: %s is a run level; Kept names test levels only", entry.id, level)
		}
		if !slices.Contains(c.cited[entry.id], citation{level: level}) {
			return fmt.Sprintf("no test row at %s cites %s: remove the level or the entry", level, entry.id)
		}
	}
	return ""
}

// sortFindings orders findings by map line first, then by path and line.
func sortFindings(findings []finding) []finding {
	slices.SortStableFunc(findings, func(a, b finding) int {
		if (a.path == "") != (b.path == "") {
			if a.path == "" {
				return -1
			}
			return 1
		}
		if a.path != b.path {
			return strings.Compare(a.path, b.path)
		}
		return a.line - b.line
	})
	return findings
}
