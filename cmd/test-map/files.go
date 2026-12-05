package main

import (
	"fmt"
	"slices"

	"github.com/zh0platform/commons/internal/format"
)

// placeFiles gives each tracked file the level its `files` lines place it at (format.Levels). A line judged as a
// whole that matches nothing, an exclude that removes nothing, a file two levels claim and a Go test file a pattern
// claims are findings.
func placeFiles(lines []format.FileLine, tracked []string) (map[string]string, []finding) {
	var findings []finding
	for _, line := range lines {
		if !line.Exclude && !slices.ContainsFunc(tracked, line.Pattern.Matches) {
			findings = append(findings, finding{line: line.Line, message: fmt.Sprintf("%s places no tracked file: fix the pattern, or remove the line", line.Text)})
		}
		// Every exclude is judged against its level's positive matches, so their order does not matter.
		removes := func(file string) bool { return line.Pattern.Matches(file) && matchedAt(lines, line.Level, file) }
		if line.Exclude && !slices.ContainsFunc(tracked, removes) {
			findings = append(findings, finding{line: line.Line, message: fmt.Sprintf("!%s removes nothing from level %s: remove the exclude", line.Text, line.Level)})
		}
	}
	placed := map[string]string{}
	for _, file := range tracked {
		for _, level := range format.Levels(lines, file) {
			switch earlier, taken := placed[file]; {
			case isGoTestFile(file):
				findings = append(findings, finding{path: file, message: fmt.Sprintf("%s is a Go test file: the Go reader places it by its build constraint; exclude it from level %s", file, level)})
			case taken:
				findings = append(findings, finding{path: file, message: fmt.Sprintf("%s is placed at %s and at %s: narrow one pattern, or exclude it with !", file, earlier, level)})
			default:
				placed[file] = level
			}
		}
	}
	return placed, findings
}

// matchedAt reports whether one of level's patterns, not its excludes, matches file.
func matchedAt(lines []format.FileLine, level, file string) bool {
	return slices.ContainsFunc(lines, func(line format.FileLine) bool {
		return !line.Exclude && line.Level == level && line.Pattern.Matches(file)
	})
}
