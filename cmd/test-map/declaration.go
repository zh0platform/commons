package main

import (
	"fmt"
	"regexp"
	"strings"
)

// finding is one difference between the map and the repository: where it is (a map line, or a path) and what to
// change.
type finding struct {
	line    int
	path    string
	message string
	// row is the missing row, ready to paste, when the finding is one.
	row string
}

// declaration is the map's `testmap` block: which suite or pattern fills each level, and which levels are runs.
type declaration struct {
	goLines      []goLine
	fileLines    []fileLine
	runLevels    map[string]bool
	specPrefixes []string
	levels       map[string]bool
}

// fileLine is one `files <level>: <pattern>` line; an exclude starts with `!` and removes files from its level only.
type fileLine struct {
	level   string
	exclude bool
	text    string
	line    int
	pattern pattern
}

var (
	levelName  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	buildTag   = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)
	specPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
)

const blockForm = "the block's lines are `runs: <levels>`, `go <level>: <tags>`, `files <level>: <pattern>`, `spec: <prefixes>` and # comments"

// parseDeclaration reads the block's lines; the vocabulary of levels is the levels its lines name.
func parseDeclaration(lines []markdownLine) (declaration, []finding) {
	block := declaration{runLevels: map[string]bool{}, levels: map[string]bool{}}
	var findings []finding
	fail := func(line int, format string, args ...any) {
		findings = append(findings, finding{line: line, message: fmt.Sprintf(format, args...)})
	}
	for _, line := range lines {
		text := strings.TrimSpace(line.text)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		head, rest, found := strings.Cut(text, ":")
		rest = strings.TrimSpace(rest)
		kind, level, _ := strings.Cut(head, " ")
		switch {
		case !found:
			fail(line.number, "%q is not a line of the block: %s", text, blockForm)
		case head == "runs" || head == "spec":
			words := strings.Fields(rest)
			if len(words) == 0 {
				fail(line.number, "`%s:` names at least one word", head)
			}
			for _, word := range words {
				if head == "spec" && !specPrefix.MatchString(word) {
					fail(line.number, "%q is not a spec prefix: a letter, then letters and digits", word)
				} else if head == "spec" {
					block.specPrefixes = append(block.specPrefixes, word)
				} else if !levelName.MatchString(word) {
					fail(line.number, "%q is not a level name: letters, digits, _ and -", word)
				} else {
					block.runLevels[word], block.levels[word] = true, true
				}
			}
		case kind != "go" && kind != "files":
			fail(line.number, "%q is not a line of the block: %s", text, blockForm)
		case !levelName.MatchString(level):
			fail(line.number, "%q is not a level name: letters, digits, _ and -", level)
		case kind == "go":
			findings = append(findings, block.addGoLine(line.number, level, strings.Fields(rest))...)
		default:
			findings = append(findings, block.addFileLine(line.number, level, rest)...)
		}
	}
	return block, findings
}

func (block *declaration) addGoLine(number int, level string, tags []string) []finding {
	for _, tag := range tags {
		if !buildTag.MatchString(tag) {
			return []finding{{line: number, message: fmt.Sprintf("%q is not a build tag: list the tags the suite passes, separated by spaces", tag)}}
		}
	}
	for _, earlier := range block.goLines {
		if earlier.level == level {
			return []finding{{line: number, message: fmt.Sprintf("level %s has a second go line: one go line per level", level)}}
		}
	}
	if len(tags) == 0 && len(block.goLines) > 0 {
		return []finding{{line: number, message: "the go line without tags comes first: tagged suites also build untagged files"}}
	}
	block.goLines = append(block.goLines, goLine{level: level, tags: tags})
	block.levels[level] = true
	return nil
}

func (block *declaration) addFileLine(number int, level, text string) []finding {
	exclude := strings.HasPrefix(text, "!")
	text = strings.TrimPrefix(text, "!")
	if text == "" {
		return []finding{{line: number, message: "a files line needs a pattern after the colon"}}
	}
	compiled, err := compilePattern(text)
	if err != nil {
		return []finding{{line: number, message: err.Error()}}
	}
	block.fileLines = append(block.fileLines, fileLine{level: level, exclude: exclude, text: text, line: number, pattern: compiled})
	block.levels[level] = true
	return nil
}
