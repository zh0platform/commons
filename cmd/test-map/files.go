package main

import (
	"fmt"
	"sort"
)

// placeFiles gives each tracked file the level its `files` lines place it at: the files a level's patterns match,
// minus those its excludes match. A line judged as a whole that matches nothing, an exclude that removes nothing, a
// file two levels claim and a Go test file a pattern claims are findings.
func placeFiles(lines []fileLine, tracked []string) (map[string]string, []finding) {
	var findings []finding
	matchedBy := map[int][]string{}
	for index, line := range lines {
		for _, file := range tracked {
			if line.pattern.matches(file) {
				matchedBy[index] = append(matchedBy[index], file)
			}
		}
		if !line.exclude && len(matchedBy[index]) == 0 {
			findings = append(findings, finding{line: line.line, message: fmt.Sprintf("%s places no tracked file: fix the pattern, or remove the line", line.text)})
		}
	}
	levelFiles := map[string]map[string]bool{}
	for index, line := range lines {
		if line.exclude {
			continue
		}
		if levelFiles[line.level] == nil {
			levelFiles[line.level] = map[string]bool{}
		}
		for _, file := range matchedBy[index] {
			levelFiles[line.level][file] = true
		}
	}
	// Every exclude is judged against its level's positive matches, so their order does not matter.
	excluded := map[string]map[string]bool{}
	for index, line := range lines {
		if !line.exclude {
			continue
		}
		if excluded[line.level] == nil {
			excluded[line.level] = map[string]bool{}
		}
		removes := false
		for _, file := range matchedBy[index] {
			if levelFiles[line.level][file] {
				excluded[line.level][file], removes = true, true
			}
		}
		if !removes {
			findings = append(findings, finding{line: line.line, message: fmt.Sprintf("!%s removes nothing from level %s: remove the exclude", line.text, line.level)})
		}
	}
	for level, files := range excluded {
		for file := range files {
			delete(levelFiles[level], file)
		}
	}
	placed := map[string]string{}
	levels := make([]string, 0, len(levelFiles))
	for level := range levelFiles {
		levels = append(levels, level)
	}
	sort.Strings(levels)
	for _, level := range levels {
		for file := range levelFiles[level] {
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
