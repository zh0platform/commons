package main

import (
	"os"
	"strings"
	"testing"
)

// TestDocExamples runs each example map of docs/test-map.md through the check, in a repository made from what the
// map names: every row's file, Go files with the test and the build constraint of their level, the README guarantees
// and the specification ids it cites; and wants the documented report of the first.
func TestDocExamples(t *testing.T) {
	doc, err := os.ReadFile("../../docs/test-map.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := strings.Split(string(doc), "````markdown\n")[1:]
	if len(examples) != 4 {
		t.Fatalf("docs/test-map.md holds %d examples, want 4", len(examples))
	}
	for _, example := range examples {
		text, _, _ := strings.Cut(example, "````\n")
		files := repositoryOf(t, text)
		if findings := runCheck(t, files); len(findings) != 0 {
			t.Errorf("example:\n%s\nfindings: %v", text, findings)
		}
	}

	// The report's worked example is the first example's report.
	_, printed, _ := strings.Cut(string(doc), "```text\n")
	printed, _, _ = strings.Cut(printed, "```\n")
	first, _, _ := strings.Cut(examples[0], "````\n")
	root, tracked := openFixture(t, repositoryOf(t, first))
	c, stop := compare(root, tracked)
	if c == nil {
		t.Fatalf("compare(first example) stops: %v", stop)
	}
	if got := formatReport(c.tree(), len(c.findings), nil); got != printed {
		t.Errorf("report(first example) =\n%s\nwant the documented\n%s", got, printed)
	}
}

// repositoryOf writes the files an example map names, so that it matches them.
func repositoryOf(t *testing.T, text string) map[string]string {
	t.Helper()
	tests, findings := parseMap(text)
	if len(findings) != 0 {
		t.Fatalf("parseMap: %v", findings)
	}
	tags := map[string]string{}
	for _, line := range tests.goLines {
		if len(line.tags) > 0 {
			tags[line.level] = "//go:build " + strings.Join(line.tags, " && ") + "\n\n"
		}
	}
	files := map[string]string{"TESTS.md": text}
	cited := map[string]bool{}
	for _, entry := range tests.rows {
		file := entry.file
		if isGoTestFile(file) {
			if files[file] == "" {
				files[file] = tags[entry.level] + "package x\n\nimport \"testing\"\n"
			}
			files[file] += "\nfunc " + entry.test + "(t *testing.T) {}\n"
		} else {
			files[file] = "x\n"
		}
		for _, id := range writtenIDs(entry) {
			cited[id] = true
		}
	}
	var spec, readme strings.Builder
	readme.WriteString("# x\n\n## Guarantees\n\n")
	for _, f := range tests.features {
		cited[f.id] = true
	}
	for id := range cited {
		switch {
		case guaranteeID.MatchString(id):
			readme.WriteString("- **trust**: " + id + ". A promise.\n")
		case !ruleID.MatchString(id):
			spec.WriteString(id + "\n")
		}
	}
	files["README.md"], files["spec/REQUIREMENTS.md"] = readme.String(), spec.String()
	return files
}
