package main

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
	doc := readMarkdown(text)
	wantFences := []fence{{info: "markdown", line: 3, closed: true}, {info: "testmap", line: 9, body: []markdownLine{{10, "go unit:"}, {11, ""}}, closed: true}, {info: "", line: 15, closed: true}}
	wantFences[0].body = []markdownLine{{4, "```testmap"}, {5, "go unit:"}, {6, "```"}, {7, "## Tests"}}
	wantFences[2].body = []markdownLine{{16, "## Rules"}}
	if !reflect.DeepEqual(doc.fences, wantFences) {
		t.Errorf("readMarkdown fences = %+v, want %+v", doc.fences, wantFences)
	}
	wantSections := []section{
		{name: "Tests", line: 13, body: []markdownLine{{14, "| a |"}}},
		{name: "Rules", line: 18},
	}
	if !reflect.DeepEqual(doc.sections, wantSections) {
		t.Errorf("readMarkdown sections = %+v, want %+v", doc.sections, wantSections)
	}
	if doc.firstHeading != 13 {
		t.Errorf("readMarkdown firstHeading = %d, want 13", doc.firstHeading)
	}
}

func TestMarkdownUnclosedFenceRunsToTheEnd(t *testing.T) {
	doc := readMarkdown("```testmap\ngo unit:\n## Tests\n")
	if len(doc.sections) != 0 || len(doc.fences) != 1 || doc.fences[0].closed {
		t.Errorf("readMarkdown(unclosed) = %+v, want one unclosed fence and no section", doc)
	}
}
