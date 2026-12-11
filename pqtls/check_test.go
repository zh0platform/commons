package pqtls

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const cleanModule = "module m\n\ngo 1.27\n"

func TestCheckReportsEveryTrackedDepartureInOrderAndNothingElse(t *testing.T) {
	top := repository(t, map[string]string{
		"go.mod":               "module m\n\ngo 1.23\n",
		".githooks/pre-commit": "#!/bin/sh\nGODEBUG=tlsmlkem=0,default=go1.20 x\n",
		"a.go":                 "package a\n\nimport \"crypto/tls\"\n\nvar c = &tls.Config{CurvePreferences: nil}\n",
		"b.sh":                 "true\n",
		"scripts/x.sh":         "tlsmlkem tlsmlkem\n",
		"README.md":            "GODEBUG=tlsmlkem=0\n",
		"testdata/x.sh":        "GODEBUG=tlsmlkem=0\n",
	})
	write(t, top, "b.sh", "GODEBUG=tlsmlkem=0\n") // an unstaged edit of a tracked file is read
	write(t, top, "untracked.sh", "GODEBUG=tlsmlkem=0\n")

	found, err := findings(top)
	if err != nil {
		t.Fatal(err)
	}
	wanted := []finding{
		{".githooks/pre-commit", 2, ruleDefault},
		{".githooks/pre-commit", 2, ruleName},
		{"a.go", 5, ruleCurves},
		{"a.go", 5, ruleNoFloor},
		{"b.sh", 1, ruleName},
		{"go.mod", 3, ruleGoLine},
		{"scripts/x.sh", 1, ruleName},
	}
	if !slices.Equal(found, wanted) {
		t.Errorf("got %v\nwant %v", found, wanted)
	}
}

func TestCheckPassesACleanTreeAndFailsOnceWithEveryFinding(t *testing.T) {
	clean := repository(t, map[string]string{"go.mod": cleanModule, "a.sh": "true\n"})
	if message := failure(clean); message != "" {
		t.Errorf("a clean tree failed: %s", message)
	}

	dirty := repository(t, map[string]string{"go.mod": cleanModule, "a.sh": "GODEBUG=tlsmlkem=0\n"})
	message := failure(dirty)
	want := fmt.Sprintf("pqtls: departures from Go's post-quantum TLS defaults under %s (1):\n  a.sh:1: %s", dirty, ruleName)
	if message != want {
		t.Errorf("got %q\nwant %q", message, want)
	}
}

func TestCheckRefusesAnUntrackedGoModAndPathsItCannotRead(t *testing.T) {
	top := repository(t, map[string]string{"x.sh": "true\n", "gone.sh": "true\n", "link": "true\n"})
	write(t, top, "go.mod", cleanModule) // not added
	if err := os.Remove(filepath.Join(top, "gone.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("x.sh", filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	// A submodule is a folder in the work tree: its content is a dependency and is not read.
	commit := strings.TrimSpace(git(t, top, "hash-object", "-w", "x.sh"))
	git(t, top, "update-index", "--add", "--cacheinfo", "160000,"+commit+",sub")
	if err := os.Mkdir(filepath.Join(top, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	found, err := findings(top)
	if err != nil {
		t.Fatal(err)
	}
	wanted := []finding{{"go.mod", 0, ruleUntracked}, {"gone.sh", 0, ruleMissing}, {"link", 0, ruleLink}}
	if !slices.Equal(found, wanted) {
		t.Errorf("got %v\nwant %v", found, wanted)
	}
}

func TestCheckSaysItCouldNotRunOutsideAWorkTree(t *testing.T) {
	for name, root := range map[string]string{"no repository": t.TempDir(), "empty root": "", "no folder": filepath.Join(t.TempDir(), "absent")} {
		if message := failure(root); !strings.HasPrefix(message, "pqtls: the check could not run under ") {
			t.Errorf("%s: got %q", name, message)
		}
	}
}

// TestTheModuleKeepsGosPostQuantumTLSDefaults is commons' own run of the check. The check's own source names the
// setting it looks for, in its needle, its report and its documentation, so only those two files may name it.
func TestTheModuleKeepsGosPostQuantumTLSDefaults(t *testing.T) {
	found, err := findings("..")
	if err != nil {
		t.Fatal(err)
	}
	found = slices.DeleteFunc(found, func(f finding) bool {
		return f.rule == ruleName && (f.path == "pqtls/check.go" || f.path == "pqtls/pqtls.go")
	})
	if len(found) > 0 {
		t.Errorf("departures from Go's post-quantum TLS defaults: %v", found)
	}
}

// repository makes a Git repository in a temporary folder with the files given, all added to the index.
func repository(t *testing.T, files map[string]string) string {
	t.Helper()
	top := t.TempDir()
	git(t, top, "init", "-q")
	for name, content := range files {
		write(t, top, name, content)
	}
	git(t, top, "add", "-A")
	return top
}

func write(t *testing.T, top, name, content string) {
	t.Helper()
	path := filepath.Join(top, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
