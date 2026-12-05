package format

import (
	"reflect"
	"strings"
	"testing"
)

func blockLines(text string) []Line {
	var lines []Line
	for index, line := range strings.Split(text, "\n") {
		lines = append(lines, Line{Number: index + 2, Text: line})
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
spec: FR NFR-2
runs: fuzz`
	got, findings := ParseDeclaration(blockLines(block))
	if len(findings) != 0 {
		t.Fatalf("parseDeclaration findings = %v", findings)
	}
	wantGo := []GoLine{{Level: "unit", Tags: []string{}}, {Level: "database", Tags: []string{"database"}},
		{Level: "model", Tags: []string{"model", "database"}}, {Level: "zap", Tags: []string{"zap"}}}
	if !reflect.DeepEqual(got.GoLines, wantGo) {
		t.Errorf("goLines = %+v, want %+v", got.GoLines, wantGo)
	}
	var files []string
	for _, line := range got.FileLines {
		text := line.Level + " " + line.Text
		if line.Exclude {
			text = line.Level + " !" + line.Text
		}
		files = append(files, text)
	}
	wantFiles := []string{"script scripts/check-*.sh", "host test/**/*_test.dart", "host !test/guards/**", "guard test/guards/**/*_test.dart"}
	if !reflect.DeepEqual(files, wantFiles) {
		t.Errorf("fileLines = %v, want %v", files, wantFiles)
	}
	if want := []string{"FR", "NFR-2"}; !reflect.DeepEqual(got.SpecPrefixes, want) {
		t.Errorf("specPrefixes = %v, want %v", got.SpecPrefixes, want)
	}
	wantRuns := map[string]bool{"zap": true, "scan": true, "fuzz": true}
	if !reflect.DeepEqual(got.RunLevels, wantRuns) {
		t.Errorf("runLevels = %v, want %v", got.RunLevels, wantRuns)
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
		_, findings := ParseDeclaration(blockLines(tc.line))
		if len(findings) != 1 || !strings.Contains(findings[0].Message, tc.want) {
			t.Errorf("parseDeclaration(%q) = %v, want one finding naming %q", tc.line, findings, tc.want)
		}
	}
}
