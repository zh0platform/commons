package main

import (
	"reflect"
	"strings"
	"testing"
)

func blockLines(text string) []markdownLine {
	var lines []markdownLine
	for index, line := range strings.Split(text, "\n") {
		lines = append(lines, markdownLine{number: index + 2, text: line})
	}
	return lines
}

func TestDeclarationBlock(t *testing.T) {
	block := `# levels a reader fills are named by go and files lines; runs: marks the run levels
runs: zap scan

go unit:
go database: database
go model: model database
go zap: zap
files script: scripts/check-*.sh
files host:   test/**/*_test.dart
files host: !test/guards/**
files guard: test/guards/**/*_test.dart
spec: FR NFR
runs: fuzz`
	got, findings := parseDeclaration(blockLines(block))
	if len(findings) != 0 {
		t.Fatalf("parseDeclaration findings = %v", findings)
	}
	wantGo := []goLine{{level: "unit", tags: []string{}}, {level: "database", tags: []string{"database"}},
		{level: "model", tags: []string{"model", "database"}}, {level: "zap", tags: []string{"zap"}}}
	if !reflect.DeepEqual(got.goLines, wantGo) {
		t.Errorf("goLines = %+v, want %+v", got.goLines, wantGo)
	}
	var files []string
	for _, line := range got.fileLines {
		text := line.level + " " + line.text
		if line.exclude {
			text = line.level + " !" + line.text
		}
		files = append(files, text)
	}
	wantFiles := []string{"script scripts/check-*.sh", "host test/**/*_test.dart", "host !test/guards/**", "guard test/guards/**/*_test.dart"}
	if !reflect.DeepEqual(files, wantFiles) {
		t.Errorf("fileLines = %v, want %v", files, wantFiles)
	}
	wantRuns := map[string]bool{"zap": true, "scan": true, "fuzz": true}
	if !reflect.DeepEqual(got.runLevels, wantRuns) {
		t.Errorf("runLevels = %v, want %v", got.runLevels, wantRuns)
	}
	wantLevels := map[string]bool{"unit": true, "database": true, "model": true, "zap": true, "scan": true, "fuzz": true,
		"script": true, "host": true, "guard": true}
	if !reflect.DeepEqual(got.levels, wantLevels) {
		t.Errorf("levels = %v, want %v", got.levels, wantLevels)
	}
	if !reflect.DeepEqual(got.specPrefixes, []string{"FR", "NFR"}) {
		t.Errorf("specPrefixes = %v", got.specPrefixes)
	}
}

func TestDeclarationBlockRejected(t *testing.T) {
	cases := []struct{ line, want string }{
		{"levels: unit", "not a line of the block"},
		{"go unit: # comment", "build tag"},
		{"go unit: database,int", "build tag"},
		{"go unit: !e2e", "build tag"},
		{"go unit/x:", "level name"},
		{"files host:", "pattern"},
		{"files host: a//b", "empty folder"},
		{"runs:", "at least one"},
		{"spec:", "at least one"},
		{"spec: 9FR", "prefix"},
		{"go database: database\ngo database: int", "one go line"},
		{"go database: database\ngo unit:", "comes first"},
	}
	for _, tc := range cases {
		_, findings := parseDeclaration(blockLines(tc.line))
		if len(findings) != 1 || !strings.Contains(findings[0].message, tc.want) {
			t.Errorf("parseDeclaration(%q) = %v, want one finding naming %q", tc.line, findings, tc.want)
		}
	}
}
