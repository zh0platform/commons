package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runIn runs the command with the working directory dir and returns its exit status and output.
func runIn(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	status := run(args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func TestCommandInARealRepository(t *testing.T) {
	top := newRepository(t)
	commitAll(t, top, "before the map")
	for name, content := range fixture() {
		writeFile(t, top, name, content)
	}
	gitIn(t, top, "add", ".")
	status, out, _ := runIn(t, filepath.Join(top, "a"))
	if status != exitMatches || !strings.Contains(out, "4 rows") {
		t.Fatalf("run(matching map, from a subfolder) = %d, %q, want 0 and the row count", status, out)
	}

	writeFile(t, top, "scripts/check-y.sh", "")
	if status, out, _ := runIn(t, top); status != exitMatches {
		t.Errorf("run(untracked match) = %d, %q, want 0: an untracked file is invisible", status, out)
	}

	gitIn(t, top, "add", "scripts/check-y.sh")
	writeFile(t, top, "a/a_test.go", fixture()["a/a_test.go"]+"func TestC(t *testing.T) {}\n")
	status, out, _ = runIn(t, top)
	pasted := "| TestC | a/a_test.go | unit |  |  |\n|  | scripts/check-y.sh | script |  |  |\n"
	if status != exitFindings || !strings.Contains(out, "ready to paste into the Tests table:\n"+pasted) {
		t.Fatalf("run(staged match, new test) = %d, %q, want 1 and both rows ready to paste", status, out)
	}

	tests := fixture()["TESTS.md"]
	writeFile(t, top, "TESTS.md", strings.Replace(tests, "| zap |", strings.TrimSuffix(pasted, "\n")+"\n| zap |", 1))
	status, out, _ = runIn(t, top)
	if status != exitFindings || strings.Count(out, "ids not filled") != 2 || strings.Contains(out, "no row") {
		t.Errorf("run(pasted rows) = %d, %q, want only the two rows' ids not filled", status, out)
	}

	// A row whose test is gone counts nowhere in the report: it adds no FR-001 duplicate at unit.
	pastedMap := readFile(t, top, "TESTS.md")
	writeFile(t, top, "TESTS.md", strings.Replace(pastedMap, "| zap |", "| TestGone | a/a_test.go | unit | FR-001 | — |\n| zap |", 1))
	status, out, _ = runIn(t, filepath.Join(top, "a"), "report")
	wantReport(t, "report(map with findings, from a subfolder)", status, out, "TESTS.md report: 7 rows\nThe check has 3 findings", "  FR-001: unit, database\n", "(5, FR-003)\n")
	if strings.Contains(out, "(1, FR-001") {
		t.Errorf("report(a row whose test is gone) =\n%s\nwant no (1, FR-001, ...) line", out)
	}
	writeFile(t, top, "TESTS.md", pastedMap)

	// The base reads spec/SPEC.md through a link inside its tree; the current tree drops a rule, a critical mark and
	// lists one more specification id.
	writeFile(t, top, "docs/spec.md", fixture()["spec/SPEC.md"])
	gitIn(t, top, "rm", "-qf", "spec/SPEC.md")
	writeFile(t, top, "spec/SPEC.md", linkTo+"./../docs/./spec.md")
	gitIn(t, top, "add", ".")
	commitAll(t, top, "base")
	writeFile(t, top, "docs/spec.md", "FR-002 to FR-005.\n")
	current := strings.Replace(strings.Replace(readFile(t, top, "TESTS.md"), "- **R-1**: the script checks names.\n", "", 1), " (critical)", "", 1)
	current = strings.Replace(current, "| TestA | a/a_test.go | unit | FR-001 | — |", "| TestA | a/a_test.go | unit | FR-001 | G-1 |", 1)
	writeFile(t, top, "TESTS.md", current)
	head := strings.TrimSpace(gitIn(t, top, "rev-parse", "HEAD"))
	status, out, _ = runIn(t, filepath.Join(top, "a"), "report", "-base", "HEAD")
	wantReport(t, "report -base HEAD", status, out, "against HEAD ("+head+")", "(4, , scripts/check-x.sh) [new]\n",
		"(2, G-1) [new]\n", "(5, FR-003)\n", "(5, FR-005) [new]\n", "Critical marks removed since the base: FR-001\n")
	status, out, _ = runIn(t, top, "report", "-base", "HEAD~1")
	wantReport(t, "report -base <commit without a map>", status, out, "(5, FR-003) [new]\n")

	// A partial clone lacks the base's blobs; reading them must fetch nothing.
	gitIn(t, top, "add", ".")
	commitAll(t, top, "current")
	gitIn(t, top, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, top, "clone", "-q", "--filter=blob:none", "file://"+top, clone)
	objects := gitIn(t, clone, "count-objects", "-v")
	status, out, errOut := runIn(t, clone, "report", "-base", "HEAD~1")
	if status != exitCouldNotRun || out != "" || !strings.HasPrefix(errOut, "test-map: ") || gitIn(t, clone, "count-objects", "-v") != objects {
		t.Errorf("report -base in a partial clone = %d, %q, %q, want 2 and the object store unchanged", status, out, errOut)
	}

	// The guard reads the clone's own configuration, whatever GIT_CONFIG names (it redirects only git config).
	configDir := t.TempDir()
	writeFile(t, configDir, "empty.gitconfig", "")
	t.Setenv("GIT_CONFIG", filepath.Join(configDir, "empty.gitconfig"))
	for dir, want := range map[string]bool{top: false, clone: true} {
		if partial, err := partialClone(dir); partial != want || err != nil {
			t.Errorf("partialClone(%s) = %t, %v, want %t", dir, partial, err, want)
		}
	}
}

func wantReport(t *testing.T, name string, status int, out string, want ...string) {
	t.Helper()
	for _, part := range want {
		if status != exitMatches || !strings.Contains(out, part) {
			t.Errorf("%s = %d,\n%s\nwant 0 and %q", name, status, out, part)
		}
	}
}

// commitAll commits what is staged, as a fixed author, without signing.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	gitIn(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", message)
}

func readFile(t *testing.T, top, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(top, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestCommandCouldNotRun(t *testing.T) {
	top := newRepository(t)
	based := newRepository(t)
	writeFile(t, based, "TESTS.md", "# Map\n\n```testmap\ngo unit:\n```\n\n## Tests\n\n| Test | File |\n")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map that does not read")
	gitIn(t, based, "tag", "badmap")
	writeFile(t, based, "TESTS.md", "# Map\n\n## Tests\n\n```testmap\ngo unit:\n```\n")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map whose block comes after a heading")
	gitIn(t, based, "tag", "latemap")
	gitIn(t, based, "rm", "-q", "TESTS.md")
	writeFile(t, based, "TESTS.md", linkTo+"../outside.md")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map linked out of the tree")
	gitIn(t, based, "tag", "linkout")
	gitIn(t, based, "rm", "-q", "TESTS.md")
	writeFile(t, based, "map.md", fixture()["TESTS.md"])
	writeFile(t, based, "TESTS.md", linkTo+"missing/../map.md")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map linked through a path the tree does not hold")
	gitIn(t, based, "tag", "linkdetour")
	gitIn(t, based, "rm", "-q", "TESTS.md")
	writeFile(t, based, "TESTS.md", linkTo+"map.md/.")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map linked to a file as if it were a folder")
	gitIn(t, based, "tag", "linkdot")
	gitIn(t, based, "rm", "-q", "TESTS.md", "map.md")
	writeFile(t, based, "TESTS.md", linkTo+"TESTS.md")
	gitIn(t, based, "add", ".")
	commitAll(t, based, "a map linked to itself")
	gitIn(t, based, "tag", "linkloop")
	gitIn(t, based, "rm", "-q", "TESTS.md")
	for name, content := range fixture() {
		writeFile(t, based, name, content)
	}
	gitIn(t, based, "add", ".")
	cases := []struct {
		name, dir string
		args      []string
		want      string
	}{
		{"an argument it does not know", top, []string{"bogus"}, `test-map: unknown argument "bogus"`},
		{"a report argument it does not know", based, []string{"report", "-base"}, `test-map: unknown argument "-base": run test-map report [-base <ref>]`},
		{"a word after the base", based, []string{"report", "-base", "HEAD", "extra"}, `test-map: unknown argument "extra"`},
		{"outside a work tree", filepath.Join(top, ".git"), nil, "test-map: git rev-parse: fatal: this operation must be run in a work tree"},
		{"a report without a map", top, []string{"report"}, "test-map: the check stops before its comparison, so there is no report:\nTESTS.md: no TESTS.md"},
		{"a ref the clone lacks", based, []string{"report", "-base", "nope"}, `test-map: -base "nope" does not name a commit in this clone (fetch it, or pass a commit)`},
		{"an empty ref", based, []string{"report", "-base", ""}, `test-map: -base "" does not name a commit in this clone`},
		{"a base map that does not read", based, []string{"report", "-base", "badmap"}, "test-map: the base map does not read as the format:\nbadmap:TESTS.md:9: "},
		{"a base map whose block comes after a heading", based, []string{"report", "-base", "latemap"}, "test-map: the base map does not read as the format:\nlatemap:TESTS.md:1: no `testmap` block"},
		{"a base map linked out of the tree", based, []string{"report", "-base", "linkout"}, `test-map: -base "linkout": TESTS.md links to ../outside.md, outside the tree`},
		{"a base map linked through a path that is not plain", based, []string{"report", "-base", "linkdetour"}, `test-map: -base "linkdetour": TESTS.md links to "missing/../map.md", which is not a plain path`},
		{"a base map linked to a file as a folder", based, []string{"report", "-base", "linkdot"}, `test-map: -base "linkdot": TESTS.md links to "map.md/.", which is not a plain path`},
		{"a base map linked to itself", based, []string{"report", "-base", "linkloop"}, `test-map: -base "linkloop": TESTS.md: more than 40 links in a row`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, out, errOut := runIn(t, tc.dir, tc.args...)
			if status != exitCouldNotRun || out != "" || !strings.HasPrefix(errOut, tc.want) {
				t.Errorf("run(%s) = %d, %q, %q, want 2 and %q", tc.name, status, out, errOut, tc.want)
			}
		})
	}
}

func TestCommandReadsNoLinkOutOfTheRepository(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "TESTS.md"), []byte("secret map\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	top := newRepository(t)
	writeFile(t, top, "TESTS.md", linkTo+filepath.Join(outside, "TESTS.md"))
	gitIn(t, top, "add", "TESTS.md")
	status, out, _ := runIn(t, top)
	if status != exitFindings || !strings.Contains(out, "TESTS.md is not a regular file") || strings.Contains(out, "secret") {
		t.Errorf("run(map linked out) = %d, %q, want finding 11 and nothing of the target", status, out)
	}
}
