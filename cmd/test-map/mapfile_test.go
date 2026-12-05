package main

import (
	"reflect"
	"strings"
	"testing"
)

const sampleMap = "# Test map\n" +
	"\n" +
	"Prose about this map.\n" +
	"\n" +
	"```testmap\n" +
	"runs: scan\n" +
	"go unit:\n" +
	"files script: scripts/check-*.sh\n" +
	"```\n" +
	"\n" +
	"## Features\n" +
	"\n" +
	"Built ids only.\n" +
	"\n" +
	"- **FR-001**: Sign in\n" +
	"  continued label\n" +
	"- **NFR-010** to **NFR-012** (critical): Limits\n" +
	"- **G-2** (critical): Secrets\n" +
	"\n" +
	"## Tests\n" +
	"\n" +
	"The rows.\n" +
	"\n" +
	"| Test | File | Level | Requirements | Guarantees |\n" +
	"| :--- | ---- | :-: | --: | --- |\n" +
	"| `TestSignIn` | `a/a_test.go` | unit | FR-001, NFR-010–NFR-012 | — |\n" +
	"|  | scripts/check-a.sh | script | R-1 | G-1–G-2 |\n" +
	"| zap | .zap/rules.tsv | scan | | |\n" +
	"\n" +
	"## Kept\n" +
	"\n" +
	"| Id | Levels | Reason |\n" +
	"|---|---|---|\n" +
	"| FR-001 | unit, script | the script sees the real file |\n" +
	"\n" +
	"## Rules\n" +
	"\n" +
	"Rules a test checks.\n" +
	"\n" +
	"- **R-1** `names`: no product names.\n"

func TestMapReadsTheFormat(t *testing.T) {
	got, findings := parseMap(sampleMap)
	if len(findings) != 0 {
		t.Fatalf("parseMap findings = %v", findings)
	}
	wantFeatures := []feature{{"FR-001", false, 15}, {"NFR-010", true, 17}, {"NFR-011", true, 17}, {"NFR-012", true, 17}, {"G-2", true, 18}}
	if !reflect.DeepEqual(got.features, wantFeatures) {
		t.Errorf("features = %+v, want %+v", got.features, wantFeatures)
	}
	wantRows := []row{
		{test: "TestSignIn", file: "a/a_test.go", level: "unit", requirements: idCell{fields: []string{"FR-001", "NFR-010–NFR-012"}}, guarantees: idCell{}, line: 26},
		{file: "scripts/check-a.sh", level: "script", requirements: idCell{fields: []string{"R-1"}}, guarantees: idCell{fields: []string{"G-1–G-2"}}, line: 27},
		{test: "zap", file: ".zap/rules.tsv", level: "scan", requirements: idCell{empty: true}, guarantees: idCell{empty: true}, line: 28},
	}
	if !reflect.DeepEqual(got.rows, wantRows) {
		t.Errorf("rows = %+v, want %+v", got.rows, wantRows)
	}
	wantKept := []keptEntry{{id: "FR-001", levels: []string{"unit", "script"}, reason: "the script sees the real file", line: 34}}
	if !reflect.DeepEqual(got.kept, wantKept) {
		t.Errorf("kept = %+v, want %+v", got.kept, wantKept)
	}
	if !reflect.DeepEqual(got.rules, map[string]int{"R-1": 40}) {
		t.Errorf("rules = %v", got.rules)
	}
	if !got.RunLevels["scan"] || len(got.GoLines) != 1 {
		t.Errorf("declaration = %+v", got.Declaration)
	}
}

func TestMapFormatFindings(t *testing.T) {
	cases := []struct{ name, old, new, want string }{
		{"no block", "```testmap\n", "```text\n", "no `testmap` block"},
		{"two blocks", "Prose about this map.\n", "```testmap\ngo unit:\n```\n", "a second `testmap` block"},
		{"block after the first heading", "```testmap\nruns: scan\ngo unit:\nfiles script: scripts/check-*.sh\n```\n\n## Features\n", "## Features\n```testmap\ngo unit:\n```\n", "no `testmap` block"},
		{"unclosed block", "```\n\n## Features", "\n## Features", "not closed"},
		{"bad block line", "runs: scan\n", "levels: scan\n", "not a line of the block"},
		{"no Tests", "## Tests\n", "## Rows\n", "no `## Tests` section"},
		{"Tests without a table", "## Tests\n", "## Tests\n\nNone yet.\n\n## Rows\n", "`## Tests` holds no table"},
		{"section twice", "## Kept\n", "## Rules\n", "`## Rules` appears twice"},
		{"bad bullet", "- **FR-001**: Sign in\n", "- FR-001: Sign in\n", "a Features bullet reads"},
		{"misplaced mark", "- **FR-001**: Sign in\n", "- **FR-001**: Sign in (critical)\n", "(critical)"},
		{"mark on a continued line", "- **FR-001**: Sign in\n", "- **FR-001**: Sign in\n  and out (critical)\n", "(critical)"},
		{"unmarked guarantee", "- **G-2** (critical): Secrets\n", "- **G-2**: Secrets\n", "only to mark it critical"},
		{"rule in Features", "- **G-2** (critical): Secrets\n", "- **R-1**: names\n", "never in Features"},
		{"bad Features range", "**NFR-010** to **NFR-012**", "**NFR-010** to **NFR-12**", "width"},
		{"repeated feature", "- **G-2** (critical): Secrets\n", "- **NFR-011**: again\n", "NFR-011 is listed twice"},
		{"four columns", "| Test | File | Level | Requirements | Guarantees |\n", "| File | Level | Requirements | Guarantees |\n", "Test | File | Level | Requirements | Guarantees"},
		{"bad separator", "| :--- | ---- | :-: | --: | --- |\n", "| :--- | ---- | :-: | --: | x |\n", "separator"},
		{"no outer pipe", "| zap | .zap/rules.tsv | scan | | |\n", "| zap | .zap/rules.tsv | scan | | —\n", "outer pipes"},
		{"cell count", "| zap | .zap/rules.tsv | scan | | |\n", "| zap | .zap/rules.tsv | scan | |\n", "want 5"},
		{"second table", "\n## Kept", "\nprose\n| a | b |\n|---|---|\n\n## Kept", "a second table"},
		{"repeated row", "| zap | .zap/rules.tsv | scan | | |\n", "| `TestSignIn` | a/a_test.go | unit | | |\n", "a second row for TestSignIn in a/a_test.go"},
		{"repeated per-file row", "| zap | .zap/rules.tsv | scan | | |\n", "|  | a/x.sh | script | | |\n|  | a/x.sh | script | | |\n", "a second row for a/x.sh: one"},
		{"empty file", "| zap | .zap/rules.tsv | scan | | |\n", "| zap |  | scan | | |\n", "File is empty"},
		{"Kept header", "| Id | Levels | Reason |\n", "| Id | Level | Reason |\n", "Id | Levels | Reason"},
		{"Kept range", "| FR-001 | unit", "| NFR-010–NFR-012 | unit", "one id"},
		{"Kept twice", "| FR-001 | unit, script | the script sees the real file |\n", "| FR-001 | unit, script | a |\n| FR-001 | unit, script | b |\n", "FR-001 is kept twice"},
		{"bad rule", "- **R-1** `names`", "- R-1 `names`", "a Rules bullet reads"},
		{"rule twice", "- **R-1** `names`: no product names.\n", "- **R-1**: a\n- **R-1**: b\n", "R-1 is listed twice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(sampleMap, tc.old) != 1 {
				t.Fatalf("the sample holds %q %d times", tc.old, strings.Count(sampleMap, tc.old))
			}
			_, findings := parseMap(strings.Replace(sampleMap, tc.old, tc.new, 1))
			if len(findings) != 1 || !strings.Contains(findings[0].message, tc.want) {
				t.Errorf("parseMap(%s) = %v, want one finding naming %q", tc.name, findings, tc.want)
			}
		})
	}
}

func TestReadmeGuarantees(t *testing.T) {
	readme := "# x\n\n## Guarantees\n\nProse.\n\n- **trust**: G-1. Reads only.\n  More.\n- **cleanup**: G-2. Ends what it starts.\n\n## Next\n- **x**: G-9. not a guarantee\n"
	got, findings, _ := parseGuarantees(readme)
	if len(findings) != 0 || !reflect.DeepEqual(got, map[string]int{"G-1": 7, "G-2": 9}) {
		t.Errorf("parseGuarantees = %v, %v", got, findings)
	}
	for name, text := range map[string]string{
		"no id":    "## Guarantees\n- **trust**: Reads only.\n",
		"repeated": "## Guarantees\n- **trust**: G-1. a\n- **cleanup**: G-1. b\n",
	} {
		if _, findings, _ := parseGuarantees(text); len(findings) != 1 {
			t.Errorf("parseGuarantees(%s) = %v, want one finding", name, findings)
		}
	}
}

func TestSpecIDs(t *testing.T) {
	spec := "FR-001 and FR-009B; limits NFR-010 to NFR-012, faults H-1–H-3; it applies to E-1 to E-3, from UTF-8 to K-1 to K-3.\n```\nD-7\n```\nnot-an id: x-\n"
	got := specIDs(spec)
	for _, id := range []string{"FR-001", "FR-009B", "NFR-010", "NFR-011", "NFR-012", "H-1", "H-2", "H-3", "E-2", "K-2", "D-7", "not-an"} {
		if !got[id] {
			t.Errorf("specIDs lacks %s: %v", id, got)
		}
	}
	if got["FR-009"] || got["x-"] {
		t.Errorf("specIDs = %v, want whole ids only", got)
	}
}
