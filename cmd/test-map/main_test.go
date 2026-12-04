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
}

func TestCommandCouldNotRun(t *testing.T) {
	top := newRepository(t)
	cases := []struct {
		name, dir string
		args      []string
		want      string
	}{
		{"an argument it does not know", top, []string{"report"}, `test-map: unknown argument "report"`},
		{"outside a work tree", filepath.Join(top, ".git"), nil, "test-map: git rev-parse: fatal: this operation must be run in a work tree"},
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
