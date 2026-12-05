package format

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Declaration is the map's `testmap` block: which suite or pattern fills each level, and which levels are runs.
type Declaration struct {
	GoLines   []GoLine
	FileLines []FileLine
	RunLevels map[string]bool
	// SpecPrefixes are the `spec:` line's words: the prefixes of the specification ids the report reads.
	SpecPrefixes []string
}

// Finding is a line of the block that does not read as the format, and what to change.
type Finding struct {
	Line    int
	Message string
}

// GoLine is one `go <level>: <tags>` line of the declaration block: the build tags one test suite passes.
type GoLine struct {
	Level string
	Tags  []string
}

// FileLine is one `files <level>: <pattern>` line; an exclude starts with `!` and removes files from its level only.
type FileLine struct {
	Level   string
	Exclude bool
	Text    string
	Line    int
	Pattern Pattern
}

var (
	levelName  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	buildTag   = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)
	specPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(-[A-Za-z0-9]+)*$`)
)

const blockForm = "the block's lines are `runs: <levels>`, `go <level>: <tags>`, `files <level>: <pattern>`, `spec: <prefixes>` and # comments"

// ParseDeclaration reads the block's lines.
func ParseDeclaration(lines []Line) (Declaration, []Finding) {
	block := Declaration{RunLevels: map[string]bool{}}
	var findings []Finding
	fail := func(line int, format string, args ...any) {
		findings = append(findings, Finding{Line: line, Message: fmt.Sprintf(format, args...)})
	}
	for _, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		head, rest, found := strings.Cut(text, ":")
		rest = strings.TrimSpace(rest)
		kind, level, _ := strings.Cut(head, " ")
		switch {
		case !found:
			fail(line.Number, "%q is not a line of the block: %s", text, blockForm)
		case (head == "runs" || head == "spec") && rest == "":
			fail(line.Number, "`%s:` names at least one word", head)
		case head == "spec":
			for word := range strings.FieldsSeq(rest) {
				if !specPrefix.MatchString(word) {
					fail(line.Number, "%q is not a spec prefix: a letter, then letters and digits, in parts joined by hyphens", word)
					continue
				}
				block.SpecPrefixes = append(block.SpecPrefixes, word)
			}
		case head == "runs":
			for word := range strings.FieldsSeq(rest) {
				if !levelName.MatchString(word) {
					fail(line.Number, "%q is not a level name: letters, digits, _ and -", word)
					continue
				}
				block.RunLevels[word] = true
			}
		case kind != "go" && kind != "files":
			fail(line.Number, "%q is not a line of the block: %s", text, blockForm)
		case !levelName.MatchString(level):
			fail(line.Number, "%q is not a level name: letters, digits, _ and -", level)
		case kind == "go":
			findings = append(findings, block.addGoLine(line.Number, level, strings.Fields(rest))...)
		default:
			findings = append(findings, block.addFileLine(line.Number, level, rest)...)
		}
	}
	return block, findings
}

func (block *Declaration) addGoLine(number int, level string, tags []string) []Finding {
	for _, tag := range tags {
		if !buildTag.MatchString(tag) {
			return []Finding{{Line: number, Message: fmt.Sprintf("%q is not a build tag: list the tags the suite passes, separated by spaces", tag)}}
		}
	}
	if slices.ContainsFunc(block.GoLines, func(earlier GoLine) bool { return earlier.Level == level }) {
		return []Finding{{Line: number, Message: fmt.Sprintf("level %s has a second go line: one go line per level", level)}}
	}
	if len(tags) == 0 && len(block.GoLines) > 0 {
		return []Finding{{Line: number, Message: "the go line without tags comes first: tagged suites also build untagged files"}}
	}
	block.GoLines = append(block.GoLines, GoLine{Level: level, Tags: tags})
	return nil
}

func (block *Declaration) addFileLine(number int, level, text string) []Finding {
	exclude := strings.HasPrefix(text, "!")
	text = strings.TrimPrefix(text, "!")
	if text == "" {
		return []Finding{{Line: number, Message: "a files line needs a pattern after the colon"}}
	}
	compiled, err := CompilePattern(text)
	if err != nil {
		return []Finding{{Line: number, Message: err.Error()}}
	}
	block.FileLines = append(block.FileLines, FileLine{Level: level, Exclude: exclude, Text: text, Line: number, Pattern: compiled})
	return nil
}

// Levels returns, sorted, the levels that place file: one of a level's patterns matches it and none of its excludes
// does.
func Levels(lines []FileLine, file string) []string {
	matched, excluded := map[string]bool{}, map[string]bool{}
	for _, line := range lines {
		if line.Pattern.Matches(file) {
			if line.Exclude {
				excluded[line.Level] = true
			} else {
				matched[line.Level] = true
			}
		}
	}
	var levels []string
	for level := range matched {
		if !excluded[level] {
			levels = append(levels, level)
		}
	}
	slices.Sort(levels)
	return levels
}
