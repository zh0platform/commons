package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zh0platform/commons/internal/gittest"
)

// fixture is a small repository the check passes: the map, the README, the specification and the tests it names.
func fixture() map[string]string {
	return map[string]string{
		"TESTS.md": "# Test map\n\n```testmap\nruns: scan\ngo unit:\ngo database: database\nfiles script: scripts/check-*.sh\n```\n\n" +
			"## Features\n\n- **FR-001** (critical): Sign in\n- **FR-002**: Sign out\n\n" +
			"## Tests\n\n| Test | File | Level | Requirements | Guarantees |\n|---|---|---|---|---|\n" +
			"| TestA | a/a_test.go | unit | FR-001 | — |\n" +
			"| TestB | a/b_test.go | database | FR-001, FR-002 | G-1 |\n" +
			"|  | scripts/check-x.sh | script | R-1 | — |\n" +
			"| zap | .zap/rules.tsv | scan | — | G-2 |\n\n" +
			"## Kept\n\n| Id | Levels | Reason |\n|---|---|---|\n| FR-001 | unit, database | the database finds the lost row |\n\n" +
			"## Rules\n\n- **R-1**: the script checks names.\n",
		"README.md":            "# x\n\n## Guarantees\n\n- **trust**: G-1. Reads only.\n- **cleanup**: G-2. Ends what it starts.\n",
		"spec/REQUIREMENTS.md": "FR-001.\n",
		"spec/SPEC.md":         "FR-002 to FR-004.\n",
		"a/a_test.go":          "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
		"a/b_test.go":          "//go:build database\n\npackage a\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n",
		"a/helper_test.go":     "package a\n",
		"scripts/check-x.sh":   "#!/bin/sh\n",
		".zap/rules.tsv":       "rule\n",
	}
}

// runCheck writes the files into a new folder, lists them all as tracked except those named untracked, and checks.
func runCheck(t *testing.T, files map[string]string, untracked ...string) []finding {
	t.Helper()
	findings, _ := check(openFixture(t, files, untracked...))
	return findings
}

// openFixture writes the files into a new folder and returns a root opened there and the files tracked: all but
// those named untracked.
func openFixture(t *testing.T, files map[string]string, untracked ...string) (*os.Root, []string) {
	t.Helper()
	top := t.TempDir()
	var tracked []string
	for name, content := range files {
		gittest.Write(t, top, name, content)
		if !slices.Contains(untracked, name) {
			tracked = append(tracked, name)
		}
	}
	slices.Sort(tracked)
	root, err := os.OpenRoot(top)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, tracked
}

func TestCheckPassesAMatchingMap(t *testing.T) {
	if findings := runCheck(t, fixture()); len(findings) != 0 {
		t.Errorf("check(fixture) = %v, want no finding", findings)
	}
}

func TestCheckFindings(t *testing.T) {
	cases := []struct {
		name      string
		edit      func(files map[string]string)
		untracked []string
		want      string
	}{
		{"a Go test without a row", func(f map[string]string) { f["a/a_test.go"] += "func TestC(t *testing.T) {}\n" }, nil,
			"| TestC | a/a_test.go | unit |  |  |"},
		{"a placed file without a row", func(f map[string]string) { f["scripts/check-y.sh"] = "" }, nil,
			"scripts/check-y.sh: no row for this file: paste it from the rows below and fill its ids\n|  | scripts/check-y.sh | script |  |  |"},
		{"a row whose test is gone", func(f map[string]string) { addRow(f, "| TestGone | a/a_test.go | unit | FR-002 | — |") }, nil,
			"TestGone is not a test in a/a_test.go"},
		{"a row whose file is not in Git", func(f map[string]string) {
			f["tools/fuzz.sh"] = ""
			addRow(f, "| fuzz | tools/fuzz.sh | scan | — | G-2 |")
		}, []string{"tools/fuzz.sh"}, "not in Git: stage it with git add"},
		{"a run row in a file the Go reader claims", func(f map[string]string) { addRow(f, "| fuzz | a/helper_test.go | scan | — | G-2 |") }, nil,
			"the Go reader claims a/helper_test.go"},
		{"a Go row without its test name", func(f map[string]string) { addRow(f, "|  | a/a_test.go | unit | FR-002 | — |") }, nil,
			"a row for a/a_test.go names its test"},
		{"a mistyped run level", func(f map[string]string) { addRow(f, "| smoke | .zap/rules.tsv | scna | — | G-2 |") }, nil,
			"scna is no run level (run levels: scan)"},
		{"a file name a row cannot hold", func(f map[string]string) { f["scripts/check-a|b.sh"] = "" }, nil,
			"scripts/check-a|b.sh: its name holds a pipe or a line break"},
		{"a test file for another platform by its name", func(f map[string]string) {
			f["a/w_windows_test.go"] = "package a\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) {}\n"
		}, nil, "builds under no go line (its file name's platform suffix)"},
		{"a per-file row no line places", func(f map[string]string) {
			f["docs/x.sh"] = ""
			addRow(f, "|  | docs/x.sh | script | R-1 | — |")
		}, nil, "no line places docs/x.sh"},
		{"a hand-listed row without a test name", func(f map[string]string) { replace(f, "TESTS.md", "| zap |", "|  |") }, nil,
			"names its run in Test"},
		{"an unknown id", func(f map[string]string) { replace(f, "TESTS.md", "| FR-001 | — |", "| FR-001, FR-009 | — |") }, nil,
			"FR-009 is not a known id"},
		{"a guarantee under Requirements", func(f map[string]string) { replace(f, "TESTS.md", "| FR-001 | — |", "| FR-001, G-1 | — |") }, nil,
			"G-1 belongs in the Guarantees column"},
		{"a field that is no id", func(f map[string]string) { replace(f, "TESTS.md", "| — | G-2 |", "| — | G-2, G-1 G-2 |") }, nil,
			"is not an id"},
		{"a bad range in a cell", func(f map[string]string) { replace(f, "TESTS.md", "| — | G-2 |", "| — | G-2, G-1–G-02 |") }, nil,
			"width"},
		{"a feature without a row", func(f map[string]string) {
			replace(f, "TESTS.md", "- **FR-002**: Sign out\n", "- **FR-002**: Sign out\n- **FR-003**: Help\n")
		}, nil,
			"FR-003 has no row"},
		{"a guarantee without a row", func(f map[string]string) { f["README.md"] += "- **ordering**: G-3. In order.\n" }, nil,
			"G-3 has no row"},
		{"a critical id only run rows cite", func(f map[string]string) {
			replace(f, "TESTS.md", "- **FR-002**: Sign out\n", "- **FR-002**: Sign out\n- **G-2** (critical): Cleanup\n")
		}, nil,
			"G-2 is critical and only run rows cite it"},
		{"a wrong level", func(f map[string]string) {
			replace(f, "TESTS.md", "| TestA | a/a_test.go | unit |", "| TestA | a/a_test.go | database |")
		}, nil,
			"the Go reader places it at unit"},
		{"an empty id cell beside the only row of a guarantee", func(f map[string]string) { replace(f, "TESTS.md", "| — | G-2 |", "|  | G-2 |") }, nil,
			"ids not filled"},
		{"a placed file's row naming a test, the only row of its ids", func(f map[string]string) {
			replace(f, "TESTS.md", "|  | scripts/check-x.sh | script | R-1 | — |", "| check | scripts/check-x.sh | script | R-1 | G-2 |")
			replace(f, "TESTS.md", "| zap | .zap/rules.tsv | scan | — | G-2 |", "| zap | .zap/rules.tsv | scan | — | — |")
		}, nil, "a files line places scripts/check-x.sh, so its row leaves Test empty"},
		{"a requirement under Guarantees, its only row", func(f map[string]string) {
			replace(f, "TESTS.md", "| FR-001, FR-002 | G-1 |", "| FR-001 | G-1, FR-002 |")
		}, nil, "FR-002 belongs in the Requirements column"},
		{"a hyphen where a range's en dash belongs", func(f map[string]string) { replace(f, "TESTS.md", "| — | G-2 |", "| — | G-2, G-1-G-2 |") }, nil,
			"G-1-G-2 is not a known id"},
		{"a path not as Git lists it", func(f map[string]string) { addRow(f, "| TestA | ./a/a_test.go | unit | FR-001 | — |") }, nil,
			"write the path as Git lists it: a/a_test.go"},
		{"a row whose file is gone", func(f map[string]string) { addRow(f, "| fuzz | tools/gone.sh | scan | — | — |") }, nil,
			"tools/gone.sh is not in Git and not on disk"},
		{"a test file whose constraint does not parse", func(f map[string]string) {
			f["a/c_test.go"] = "//go:build (database\n\npackage a\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n"
			addRow(f, "| TestC | a/c_test.go | unit | FR-001 | — |")
		}, nil, "a/c_test.go"},
		{"a Kept level without a test row", func(f map[string]string) {
			replace(f, "TESTS.md", "| FR-001 | unit, database |", "| FR-002 | unit, database |")
		}, nil,
			"no test row at unit cites FR-002"},
		{"a Kept run level", func(f map[string]string) {
			replace(f, "TESTS.md", "| FR-001 | unit, database |", "| FR-001 | unit, scan |")
		}, nil,
			"scan is a run level"},
		{"a Kept entry with one level", func(f map[string]string) {
			replace(f, "TESTS.md", "| FR-001 | unit, database |", "| FR-001 | unit, unit |")
		}, nil,
			"two distinct levels"},
		{"a Kept entry without a reason", func(f map[string]string) { replace(f, "TESTS.md", "| the database finds the lost row |", "|  |") }, nil,
			"names the fault"},
		{"a Kept id that is not known", func(f map[string]string) {
			replace(f, "TESTS.md", "| FR-001 | unit, database |", "| FR-007 | unit, database |")
		}, nil,
			"FR-007 is not a known id"},
		{"a feature not in the specification", func(f map[string]string) { delete(f, "spec/SPEC.md") }, nil,
			"FR-002 is not in spec/REQUIREMENTS.md"},
		{"a critical guarantee not in the README", func(f map[string]string) {
			replace(f, "TESTS.md", "- **FR-002**: Sign out\n", "- **FR-002**: Sign out\n- **G-5** (critical): Gone\n")
		}, nil, "G-5 is not a README guarantee"},
		{"a tracked file deleted on disk, named by two rows", func(f map[string]string) {
			f[".zap/rules.tsv"] = gittest.Deleted
			addRow(f, "| zap-full | .zap/rules.tsv | scan | — | — |")
		}, nil,
			".zap/rules.tsv is not a regular file"},
		{"a test file only another platform builds", func(f map[string]string) {
			f["a/w_test.go"] = "//go:build windows\n\npackage a\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) {}\n"
		}, nil, "builds under no go line (//go:build windows)"},
		{"a test file that does not parse", func(f map[string]string) { f["a/p_test.go"] = "package a\nfunc TestP(\n" }, nil,
			"a/p_test.go:2: does not parse"},
		{"no go line", func(f map[string]string) {
			replace(f, "TESTS.md", "go unit:\ngo database: database\n", "")
		}, nil, "Go test files are tracked and the block has no go line"},
		{"a map with a format fault stops there", func(f map[string]string) { replace(f, "TESTS.md", "| Test | File |", "| File | Test |") }, nil,
			"the table's header reads"},
		{"no map", func(f map[string]string) { delete(f, "TESTS.md") }, nil, "no TESTS.md"},
		{"a map not in Git", nil, []string{"TESTS.md"}, "TESTS.md is not in Git"},
		{"a file two levels place", func(f map[string]string) {
			replace(f, "TESTS.md", "files script: scripts/check-*.sh\n", "files script: scripts/check-*.sh\nfiles abc: scripts/check-x.sh\n")
		}, nil, "placed at abc and at script"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			if tc.edit != nil {
				tc.edit(files)
			}
			findings := runCheck(t, files, tc.untracked...)
			if len(findings) != 1 || !strings.Contains(printed(findings[0]), tc.want) {
				t.Errorf("check(%s) = %v, want one finding naming %q", tc.name, findings, tc.want)
			}
		})
	}
}

// TestCheckNamesTheRowsToExtend wants a missing row to name the rows of tests its file still holds, and no other.
func TestCheckNamesTheRowsToExtend(t *testing.T) {
	files := fixture()
	files["a/a_test.go"] += "func TestC(t *testing.T) {}\n"
	findings := runCheck(t, files)
	if len(findings) != 1 || !strings.Contains(printed(findings[0]), "extend TestA (FR-001)") {
		t.Errorf("check = %v, want the missing row to name TestA's ids to extend", findings)
	}
	files = fixture()
	replace(files, "a/a_test.go", "TestA", "TestZ")
	var all strings.Builder
	for _, f := range runCheck(t, files) {
		all.WriteString(printed(f) + "\n")
	}
	if !strings.Contains(all.String(), "TestZ has no row") || strings.Contains(all.String(), "extend") {
		t.Errorf("check(TestA renamed) =\n%s\nwant TestZ missing, with no test to extend", all.String())
	}
}

func TestCheckRefusesLinksOutOfTheRepository(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret_test.go")
	if err := os.WriteFile(outside, []byte("package a\nfunc TestSecret(t *testing.T) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := fixture()
	files["a/link_test.go"] = gittest.LinkTo + outside
	findings := runCheck(t, files)
	if len(findings) != 1 || !strings.Contains(findings[0].message, "a/link_test.go is not a regular file") ||
		strings.Contains(findings[0].message, "TestSecret") {
		t.Errorf("check(link out) = %v, want one finding naming the link and nothing from its target", findings)
	}
}

// printed is a finding as the command prints it, with its row to paste.
func printed(f finding) string {
	return f.String() + "\n" + f.row
}

func addRow(files map[string]string, line string) {
	replace(files, "TESTS.md", "| zap | .zap/rules.tsv", line+"\n| zap | .zap/rules.tsv")
}

func replace(files map[string]string, name, old, new string) {
	if !strings.Contains(files[name], old) {
		panic("fixture " + name + " lacks " + old)
	}
	files[name] = strings.Replace(files[name], old, new, 1)
}

// A README guarantee entry that names its tests is a finding at that line, the comparison still runs and reports;
// prose between entries, fences, code spans and other sections are not read.
func TestGuaranteeEntryNamingItsTestsIsAFinding(t *testing.T) {
	files := fixture()
	replace(files, "README.md", "- **trust**: G-1. Reads only.\n",
		"- **trust**: G-1. Reads only.\n  Tests: TestB.\n\nProse names Tests: here.\n\n```\n- Tests: x\n```\n")
	replace(files, "README.md", "- **cleanup**: G-2. Ends what it starts.\n",
		"- **cleanup**: G-2. Ends **Tests**: `Tests:` what it starts.\n\n## Journeys\n\n| TestE2ESignIn | Tests: |\n")
	addRow(files, "| TestGone | a/a_test.go | unit | FR-002 | — |")
	var readme []string
	gone := false
	for _, f := range runCheck(t, files) {
		if f.path == "README.md" {
			readme = append(readme, f.String())
		}
		gone = gone || strings.Contains(f.String(), "TestGone is not a test")
	}
	if len(readme) != 2 || !strings.HasPrefix(readme[0], "README.md:6: ") || !strings.HasPrefix(readme[1], "README.md:13: ") || !gone {
		t.Errorf("README findings = %q, comparison ran = %v; want lines 6 and 13 and the comparison's finding", readme, gone)
	}
}

// The README's finding survives a map that stops the comparison: one that is missing or does not read as its format.
func TestGuaranteeEntryFindingSurvivesAStoppedComparison(t *testing.T) {
	for name, change := range map[string]func(map[string]string){
		"missing map":            func(files map[string]string) { delete(files, "TESTS.md") },
		"map that does not read": func(files map[string]string) { files["TESTS.md"] = "no table\n" },
	} {
		t.Run(name, func(t *testing.T) {
			files := fixture()
			replace(files, "README.md", "- **trust**: G-1. Reads only.\n", "- **trust**: G-1. Reads only.\n  Tests: TestB.\n")
			change(files)
			var readme []string
			for _, f := range runCheck(t, files) {
				if f.path == "README.md" {
					readme = append(readme, f.String())
				}
			}
			if len(readme) != 1 || !strings.HasPrefix(readme[0], "README.md:6: ") {
				t.Errorf("README findings = %q, want the one at line 6", readme)
			}
		})
	}
}
