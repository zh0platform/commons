package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zh0platform/commons/internal/gittest"
	"github.com/zh0platform/commons/internal/repo"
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
	top := gittest.New(t)
	commitAll(t, top, "before the map")
	for name, content := range fixture() {
		gittest.Write(t, top, name, content)
	}
	gittest.Git(t, top, "add", ".")
	status, out, _ := runIn(t, filepath.Join(top, "a"))
	if status != repo.ExitClean || !strings.Contains(out, "4 rows") {
		t.Fatalf("run(matching map, from a subfolder) = %d, %q, want 0 and the row count", status, out)
	}

	gittest.Write(t, top, "scripts/check-y.sh", "")
	if status, out, _ := runIn(t, top); status != repo.ExitClean {
		t.Errorf("run(untracked match) = %d, %q, want 0: an untracked file is invisible", status, out)
	}

	gittest.Git(t, top, "add", "scripts/check-y.sh")
	gittest.Write(t, top, "a/a_test.go", fixture()["a/a_test.go"]+"func TestC(t *testing.T) {}\n")
	status, out, _ = runIn(t, top)
	pasted := "| TestC | a/a_test.go | unit |  |  |\n|  | scripts/check-y.sh | script |  |  |\n"
	if status != repo.ExitFindings || !strings.Contains(out, "ready to paste into the Tests table:\n"+pasted) {
		t.Fatalf("run(staged match, new test) = %d, %q, want 1 and both rows ready to paste", status, out)
	}

	tests := fixture()["TESTS.md"]
	gittest.Write(t, top, "TESTS.md", strings.Replace(tests, "| zap |", strings.TrimSuffix(pasted, "\n")+"\n| zap |", 1))
	status, out, _ = runIn(t, top)
	if status != repo.ExitFindings || strings.Count(out, "ids not filled") != 2 || strings.Contains(out, "no row") {
		t.Errorf("run(pasted rows) = %d, %q, want only the two rows' ids not filled", status, out)
	}

	// A row whose test is gone counts nowhere in the report: it adds no FR-001 duplicate at unit.
	pastedMap := readFile(t, top, "TESTS.md")
	gittest.Write(t, top, "TESTS.md", strings.Replace(pastedMap, "| zap |", "| TestGone | a/a_test.go | unit | FR-001 | — |\n| zap |", 1))
	status, out, _ = runIn(t, filepath.Join(top, "a"), "report")
	wantReport(t, "report(map with findings, from a subfolder)", status, out, "TESTS.md report: 7 rows\nThe check has 3 findings", "  FR-001: unit, database\n", "(5, FR-003)\n")
	if strings.Contains(out, "(1, FR-001") {
		t.Errorf("report(a row whose test is gone) =\n%s\nwant no (1, FR-001, ...) line", out)
	}
	gittest.Write(t, top, "TESTS.md", pastedMap)

	// The base reads spec/SPEC.md through a link inside its tree; the current tree drops a rule, a critical mark and
	// lists one more specification id.
	gittest.Write(t, top, "docs/spec.md", fixture()["spec/SPEC.md"])
	gittest.Git(t, top, "rm", "-qf", "spec/SPEC.md")
	gittest.Write(t, top, "spec/SPEC.md", gittest.LinkTo+"./../docs/./spec.md")
	gittest.Git(t, top, "add", ".")
	commitAll(t, top, "base")
	gittest.Write(t, top, "docs/spec.md", "FR-002 to FR-005.\n")
	current := strings.Replace(strings.Replace(readFile(t, top, "TESTS.md"), "- **R-1**: the script checks names.\n", "", 1), " (critical)", "", 1)
	current = strings.Replace(current, "| TestA | a/a_test.go | unit | FR-001 | — |", "| TestA | a/a_test.go | unit | FR-001 | G-1 |", 1)
	gittest.Write(t, top, "TESTS.md", current)
	head := strings.TrimSpace(gittest.Git(t, top, "rev-parse", "HEAD"))
	status, out, _ = runIn(t, filepath.Join(top, "a"), "report", "-base", "HEAD")
	wantReport(t, "report -base HEAD", status, out, "against HEAD ("+head+")", "(4, , scripts/check-x.sh) [new]\n",
		"(2, G-1) [new]\n", "(5, FR-003)\n", "(5, FR-005) [new]\n", "Critical marks removed since the base: FR-001\n")
	status, out, _ = runIn(t, top, "report", "-base", "HEAD~1")
	wantReport(t, "report -base <commit without a map>", status, out, "(5, FR-003) [new]\n")

	// A partial clone lacks the base's blobs; reading them must fetch nothing.
	gittest.Git(t, top, "add", ".")
	commitAll(t, top, "current")
	gittest.Git(t, top, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	gittest.Git(t, top, "clone", "-q", "--filter=blob:none", "file://"+top, clone)
	objects := gittest.Git(t, clone, "count-objects", "-v")
	status, out, errOut := runIn(t, clone, "report", "-base", "HEAD~1")
	if status != repo.ExitCouldNotRun || out != "" || !strings.HasPrefix(errOut, "test-map: ") || gittest.Git(t, clone, "count-objects", "-v") != objects {
		t.Errorf("report -base in a partial clone = %d, %q, %q, want 2 and the object store unchanged", status, out, errOut)
	}

	// The guard reads the clone's own configuration, whatever GIT_CONFIG names (it redirects only git config).
	configDir := t.TempDir()
	gittest.Write(t, configDir, "empty.gitconfig", "")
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
		if status != repo.ExitClean || !strings.Contains(out, part) {
			t.Errorf("%s = %d,\n%s\nwant 0 and %q", name, status, out, part)
		}
	}
}

// commitAll commits what is staged, as a fixed author, without signing.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	gittest.Git(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", message)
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
	top := gittest.New(t)
	based := gittest.New(t)
	gittest.Write(t, based, "TESTS.md", "# Map\n\n```testmap\ngo unit:\n```\n\n## Tests\n\n| Test | File |\n")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map that does not read")
	gittest.Git(t, based, "tag", "badmap")
	gittest.Write(t, based, "TESTS.md", "# Map\n\n## Tests\n\n```testmap\ngo unit:\n```\n")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map whose block comes after a heading")
	gittest.Git(t, based, "tag", "latemap")
	gittest.Git(t, based, "rm", "-q", "TESTS.md")
	gittest.Write(t, based, "TESTS.md", gittest.LinkTo+"../outside.md")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map linked out of the tree")
	gittest.Git(t, based, "tag", "linkout")
	gittest.Git(t, based, "rm", "-q", "TESTS.md")
	gittest.Write(t, based, "map.md", fixture()["TESTS.md"])
	gittest.Write(t, based, "TESTS.md", gittest.LinkTo+"missing/../map.md")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map linked through a path the tree does not hold")
	gittest.Git(t, based, "tag", "linkdetour")
	gittest.Git(t, based, "rm", "-q", "TESTS.md")
	gittest.Write(t, based, "TESTS.md", gittest.LinkTo+"map.md/.")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map linked to a file as if it were a folder")
	gittest.Git(t, based, "tag", "linkdot")
	gittest.Git(t, based, "rm", "-q", "TESTS.md", "map.md")
	gittest.Write(t, based, "TESTS.md", gittest.LinkTo+"TESTS.md")
	gittest.Git(t, based, "add", ".")
	commitAll(t, based, "a map linked to itself")
	gittest.Git(t, based, "tag", "linkloop")
	gittest.Git(t, based, "rm", "-q", "TESTS.md")
	for name, content := range fixture() {
		gittest.Write(t, based, name, content)
	}
	gittest.Git(t, based, "add", ".")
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
			if status != repo.ExitCouldNotRun || out != "" || !strings.HasPrefix(errOut, tc.want) {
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
	top := gittest.New(t)
	gittest.Write(t, top, "TESTS.md", gittest.LinkTo+filepath.Join(outside, "TESTS.md"))
	gittest.Git(t, top, "add", "TESTS.md")
	status, out, _ := runIn(t, top)
	if status != repo.ExitFindings || !strings.Contains(out, "TESTS.md is not a regular file") || strings.Contains(out, "secret") {
		t.Errorf("run(map linked out) = %d, %q, want finding 11 and nothing of the target", status, out)
	}
}
