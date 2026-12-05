package format

import (
	"reflect"
	"testing"
)

func TestMarkdownFencesHideHeadingsAndBlocks(t *testing.T) {
	text := "\ufeff# Test map\r\n" +
		"```testmap``` in prose is a code span, then an example of the format:\n" +
		"````markdown\n" +
		"```testmap\n" +
		"go unit:\n" +
		"```\n" +
		"## Tests\n" +
		"````\n" +
		"   ```testmap  \n" +
		"go unit:\n" +
		"\n" +
		"```\n" +
		"## Tests\n" +
		"| a |\n" +
		"~~~\n" +
		"## Rules\n" +
		"~~~\n" +
		"## Rules\n"
	doc := ReadMarkdown(text)
	wantFences := []Fence{{Info: "markdown", Line: 3, Closed: true}, {Info: "testmap", Line: 9, Body: []Line{{10, "go unit:"}, {11, ""}}, Closed: true}, {Info: "", Line: 15, Closed: true}}
	wantFences[0].Body = []Line{{4, "```testmap"}, {5, "go unit:"}, {6, "```"}, {7, "## Tests"}}
	wantFences[2].Body = []Line{{16, "## Rules"}}
	if !reflect.DeepEqual(doc.Fences, wantFences) {
		t.Errorf("readMarkdown fences = %+v, want %+v", doc.Fences, wantFences)
	}
	wantSections := []Section{
		{Name: "Tests", Line: 13, Body: []Line{{14, "| a |"}}},
		{Name: "Rules", Line: 18},
	}
	if !reflect.DeepEqual(doc.Sections, wantSections) {
		t.Errorf("readMarkdown sections = %+v, want %+v", doc.Sections, wantSections)
	}
	if doc.FirstHeading != 13 {
		t.Errorf("readMarkdown firstHeading = %d, want 13", doc.FirstHeading)
	}
}

func TestMarkdownUnclosedFenceRunsToTheEnd(t *testing.T) {
	doc := ReadMarkdown("```testmap\ngo unit:\n## Tests\n")
	if len(doc.Sections) != 0 || len(doc.Fences) != 1 || doc.Fences[0].Closed {
		t.Errorf("readMarkdown(unclosed) = %+v, want one unclosed fence and no section", doc)
	}
}

// A code span ends at a backtick run of its opening run's length; a longer or shorter run inside it does not end it.
func TestCodeSpansCloseOnARunOfTheSameLength(t *testing.T) {
	text := "`a`` Tests: b` and ``c`d``"
	want := [][2]int{{0, 14}, {19, 26}}
	if got := CodeSpans(text); !reflect.DeepEqual(got, want) {
		t.Errorf("CodeSpans(%q) = %v, want %v", text, got, want)
	}
}
