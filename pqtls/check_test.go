package pqtls

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	wanted := []want{
		{".githooks/pre-commit", 2, ruleName},
		{".githooks/pre-commit", 2, ruleDefault},
		{"a.go", 5, ruleCurves},
		{"a.go", 5, ruleNoFloor},
		{"b.sh", 1, ruleName},
		{"go.mod", 3, ruleGoLine},
		{"scripts/x.sh", 1, ruleName},
	}
	if got := project(found); !slices.Equal(got, wanted) {
		t.Errorf("got %v\nwant %v", got, wanted)
	}
}

func TestCheckPassesACleanTreeAndFailsOnceWithEveryFinding(t *testing.T) {
	clean := repository(t, map[string]string{"go.mod": cleanModule, "a.sh": "true\n"})
	if message := failure(t, clean); message != "" {
		t.Errorf("a clean tree failed: %s", message)
	}

	dirty := repository(t, map[string]string{"go.mod": cleanModule, "a.sh": "GODEBUG=tlsmlkem=0\n"})
	message := failure(t, dirty)
	want := fmt.Sprintf("pqtls: 1 departure from Go's post-quantum TLS defaults under %s:\n  a.sh:1: %s", dirty, ruleTexts[ruleName])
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
	wanted := []want{{"go.mod", 0, ruleUntracked}, {"gone.sh", 0, ruleMissing}, {"link", 0, ruleLink}}
	if got := project(found); !slices.Equal(got, wanted) {
		t.Errorf("got %v\nwant %v", got, wanted)
	}
}

func TestCheckListsTheRootsOwnIndexWhateverGitVariablesTheTestInherits(t *testing.T) {
	top := repository(t, map[string]string{"go.mod": cleanModule, "a.sh": "GODEBUG=tlsmlkem=0\n"})
	other := repository(t, map[string]string{"go.mod": cleanModule})
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))

	found, err := findings(top)
	if err != nil {
		t.Fatal(err)
	}
	if got, wanted := project(found), []want{{"a.sh", 1, ruleName}}; !slices.Equal(got, wanted) {
		t.Errorf("got %v, want %v", got, wanted)
	}
}

func TestCheckSaysItCouldNotRunOutsideAWorkTree(t *testing.T) {
	for name, root := range map[string]string{"no repository": t.TempDir(), "empty root": "", "no folder": filepath.Join(t.TempDir(), "absent")} {
		if message := failure(t, root); !strings.HasPrefix(message, "pqtls: the check could not run under ") {
			t.Errorf("%s: got %q", name, message)
		}
	}
}

func TestAPathWithAControlCharacterStaysOnOneLine(t *testing.T) {
	got := report("r", []finding{{path: "a\nb.sh", line: 1, rule: ruleName, version: -1}, {path: "go.mod", line: 3, rule: ruleGoLine, version: 21}})
	want := "pqtls: 2 departures from Go's post-quantum TLS defaults under r:\n" +
		"  \"a\\nb.sh\":1: " + ruleTexts[ruleName] + "\n" +
		"  go.mod:3: go 1.21: " + ruleTexts[ruleGoLine]
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestTheModuleKeepsGosPostQuantumTLSDefaults is commons' own run of the check.
func TestTheModuleKeepsGosPostQuantumTLSDefaults(t *testing.T) {
	Check(t, "..")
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
	command.Env = gitEnvironment()
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// failure runs Check on root and returns the message it failed with, or "" when it passed.
func failure(t *testing.T, root string) string {
	t.Helper()
	test := &fatal{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Check(test, root)
	}()
	<-done
	return test.message
}

// fatal stands in for a test Check fails: it keeps the failure's message and ends Check's goroutine, as testing does.
type fatal struct {
	testing.TB
	message string
}

func (*fatal) Helper() {}

func (f *fatal) Fatalf(format string, args ...any) {
	f.message = fmt.Sprintf(format, args...)
	runtime.Goexit()
}
