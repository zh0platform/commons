package main

import (
	"strings"
	"testing"
)

// reportMap is a map whose rows give each kind of line: FR-002 at one level in two rows and at two levels, a row
// pinning nothing, the only test row of the critical FR-001, a run row and a guard row.
const reportMap = "# Map\n\n```testmap\nruns: scan\ngo unit:\ngo database: database\nfiles script: s/*.sh\n```\n\n" +
	"## Features\n\n- **FR-001** (critical): sign in\n- **FR-002**: bookings\n\n" +
	"## Tests\n\n| Test | File | Level | Requirements | Guarantees |\n|---|---|---|---|---|\n" +
	"| TestA | a_test.go | unit | FR-001, FR-002 | — |\n" +
	"| TestB | b_test.go | database | FR-002 | — |\n" +
	"| TestC | c_test.go | database | FR-002 | G-1 |\n" +
	"|  | s/x.sh | script | R-1, R-2 | — |\n" +
	"| TestD | d_test.go | unit | — | — |\n" +
	"| zap | z.tsv | scan | FR-001 | — |\n\n" +
	"## Rules\n\n- **R-1**: names.\n- **R-2**: paths.\n"

const reportSpec = "FR-001, FR-002 and FR-003; NFR-1; NFR-SEC-2; UTF-8.\n"

// TestReportLines builds the report from a map and, when given, a base map, both read as written, and wants each
// printed line it names and none of those it excludes.
func TestReportLines(t *testing.T) {
	noBase := "\x00none"
	same := reportMap
	placedNothing := func(m string) string {
		return strings.Replace(m, "|  | s/x.sh | script | R-1, R-2 | — |", "|  | s/x.sh | script | — | — |", 1)
	}
	cases := []struct {
		name          string
		edit          func(m string) string
		base          string
		want, notWant []string
	}{
		{"candidates without a base", nil, noBase, []string{
			"TESTS.md report: 6 rows\n",
			"Critical ids:\n  FR-001: unit\n",
			"  (1) one id at one level in several test rows: 1\n",
			"  (2) one id at several levels, not all Kept: 1\n",
			"  (3) rows pinning nothing: 1\n",
			"  (4) rows whose rule is gone: 0\n",
			"  (5) specification ids no Features entry lists: 1\n",
			"(1, FR-002, database)\n  line 20: TestB in b_test.go at database\n  line 21: TestC in c_test.go at database\n",
			"(2, FR-002)\n  line 19: TestA in a_test.go at unit, protected: the only test row of critical FR-001\n  line 20:",
			"(3, TestD, d_test.go)\n  line 23: TestD in d_test.go at unit\n",
			"(5, FR-003)\n",
		}, []string{"zap", "[new]", "since the base", "NFR-1", "UTF-8", "(1, FR-001"}},
		{"Kept naming every level", func(m string) string {
			return strings.Replace(m, "## Rules", "## Kept\n\n| Id | Levels | Reason |\n|---|---|---|\n| FR-002 | database, unit | x |\n\n## Rules", 1)
		}, noBase, []string{"  (2) one id at several levels, not all Kept: 0\n"}, []string{"(2, FR-002)"}},
		{"Kept naming some levels", func(m string) string {
			return strings.Replace(m, "## Rules", "## Kept\n\n| Id | Levels | Reason |\n|---|---|---|\n| FR-002 | unit, e2e | x |\n\n## Rules", 1)
		}, same, []string{"(2, FR-002) [changed]\n  line 19: TestA in a_test.go at unit, kept, protected:", "  line 20: TestB in b_test.go at database\n"}, nil},
		{"a spec line's prefixes", func(m string) string { return strings.Replace(m, "runs: scan\n", "runs: scan\nspec: NFR NFR-SEC\n", 1) }, noBase,
			[]string{"(5, NFR-1)\n\n(5, NFR-SEC-2)\n"}, []string{"(5, FR-003)"}},
		{"ids as a set", func(m string) string {
			m = strings.Replace(m, "- **FR-002**: bookings\n", "- **FR-002**: bookings\n- **FR-003** to **FR-004**: help\n", 1)
			return strings.Replace(m, "| TestD | d_test.go | unit | — | — |", "| TestD | d_test.go | unit | FR-003–FR-004, FR-004 | — |", 1)
		}, noBase, []string{"  (3) rows pinning nothing: 0\n"}, []string{"(1, FR-004", "(5, FR-003)"}},
		{"an unchanged base", nil, same, []string{
			"  (1) one id at one level in several test rows: 1, 0 new, 0 changed\n",
			"(1, FR-002, database)\n", "  FR-001: unit\n", "(5, FR-003)\n",
			"Critical marks removed since the base: none\n",
		}, []string{"[new]", "[changed]"}},
		{"a base without a map", nil, "", []string{"  FR-001: unit [new]\n", "(1, FR-002, database) [new]\n", "(5, FR-003) [new]\n",
			"  (1) one id at one level in several test rows: 1, 1 new, 0 changed\n"}, nil},
		{"a changed row", func(m string) string {
			return strings.Replace(m, "| TestB | b_test.go | database | FR-002 | — |", "| TestB | b_test.go | database | FR-002, FR-001 | — |", 1)
		}, same, []string{"  FR-001: unit, database [changed]\n", "(1, FR-002, database) [changed]\n", "(2, FR-002) [changed]\n  line 19: TestA in a_test.go at unit\n",
			"(3, TestD, d_test.go)\n"}, []string{"protected"}},
		{"a placed file pinning nothing, at the base too", placedNothing, placedNothing(reportMap),
			[]string{"  (3) rows pinning nothing: 2, 0 new, 0 changed\n", "(3, s/x.sh)\n  line 22: s/x.sh at script\n"}, []string{"[new]", ", , "}},
		{"rules gone", func(m string) string { return strings.Replace(m, "- **R-1**: names.\n- **R-2**: paths.\n", "", 1) }, same,
			[]string{"  (4) rows whose rule is gone: 1, 1 new, 0 changed\n", "(4, s/x.sh) [new]\n  line 22: s/x.sh at script, cited R-1, R-2 at the base, which Rules no longer lists\n"}, nil},
		{"one row protecting two critical ids", func(m string) string {
			m = strings.Replace(m, "- **FR-002**: bookings\n", "- **FR-002**: bookings\n- **FR-003** (critical): help\n", 1)
			return strings.Replace(m, "| TestA | a_test.go | unit | FR-001, FR-002 | — |", "| TestA | a_test.go | unit | FR-001, FR-002, FR-003 | — |", 1)
		}, noBase, []string{"  line 20: TestA in a_test.go at unit, protected: the only test row of critical FR-001, FR-003\n"}, nil},
		{"a critical mark removed", func(m string) string { return strings.Replace(m, " (critical)", "", 1) }, same,
			[]string{"Critical ids: none\n", "Critical marks removed since the base: FR-001\n"}, []string{"protected"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := reportMap
			if tc.edit != nil {
				text = tc.edit(text)
			}
			current, findings := writtenTree(text, reportSpec)
			if len(findings) != 0 {
				t.Fatalf("writtenTree(current) findings: %v", findings)
			}
			var against *baseTree
			if tc.base != noBase {
				base, findings := writtenTree(tc.base, reportSpec)
				if len(findings) != 0 {
					t.Fatalf("writtenTree(base) findings: %v", findings)
				}
				against = &baseTree{tree: base, ref: "main", commit: "0123"}
			}
			got := formatReport(current, 0, against)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("formatReport(%s) =\n%s\nwant it to hold %q", tc.name, got, want)
				}
			}
			for _, unwanted := range tc.notWant {
				if strings.Contains(got, unwanted) {
					t.Errorf("formatReport(%s) =\n%s\nwant it without %q", tc.name, got, unwanted)
				}
			}
		})
	}
}
