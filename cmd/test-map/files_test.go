package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zh0platform/commons/internal/format"
)

// blockLines numbers a declaration block's lines as they sit in a map, below its opening fence.
func blockLines(text string) []format.Line {
	var lines []format.Line
	for index, line := range strings.Split(text, "\n") {
		lines = append(lines, format.Line{Number: index + 2, Text: line})
	}
	return lines
}

func fileLinesOf(t *testing.T, block string) []format.FileLine {
	t.Helper()
	declared, findings := format.ParseDeclaration(blockLines(block))
	if len(findings) != 0 {
		t.Fatalf("parseDeclaration(%q) = %v", block, findings)
	}
	return declared.FileLines
}

func TestFilePlacement(t *testing.T) {
	lines := fileLinesOf(t, "files host: test/**/*_test.dart\nfiles host: !test/guards/**\nfiles host: !test/guards/g_test.dart\nfiles guard: test/guards/**/*_test.dart\nfiles script: scripts/check-{a,b}.sh")
	tracked := []string{"test/a_test.dart", "test/x/b_test.dart", "test/guards/g_test.dart", "test/helper.dart", "scripts/check-a.sh", "lib/a.dart"}
	placed, findings := placeFiles(lines, tracked)
	want := map[string]string{"test/a_test.dart": "host", "test/x/b_test.dart": "host", "test/guards/g_test.dart": "guard", "scripts/check-a.sh": "script"}
	if len(findings) != 0 || !reflect.DeepEqual(placed, want) {
		t.Errorf("placeFiles = %v, %v, want %v", placed, findings, want)
	}
}

func TestFilePlacementFindings(t *testing.T) {
	cases := []struct{ name, block, want string }{
		{"a pattern places nothing", "files script: scripts/*.py", "places no tracked file"},
		{"an exclude removes nothing", "files host: test/**/*_test.dart\nfiles host: !test/old/**", "removes nothing"},
		{"two levels", "files host: test/**/*_test.dart\nfiles guard: test/guards/**/*_test.dart", "test/guards/g_test.dart is placed at guard and at host"},
		{"a Go test file", "files script: **/*_test.go", "a_test.go is a Go test file"},
	}
	tracked := []string{"test/a_test.dart", "test/guards/g_test.dart", "a_test.go"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, findings := placeFiles(fileLinesOf(t, tc.block), tracked)
			if len(findings) != 1 || !strings.Contains(findings[0].message, tc.want) {
				t.Errorf("placeFiles = %v, want one finding naming %q", findings, tc.want)
			}
		})
	}
}
