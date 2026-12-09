package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newRepository makes a Git repository in a temporary folder and returns its top.
func newRepository(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	gitIn(t, top, "init", "-q")
	return top
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, top, name, content string) {
	t.Helper()
	path := filepath.Join(top, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	var err error
	switch target, isLink := strings.CutPrefix(content, linkTo); {
	case content == deleted:
	case isLink:
		err = os.Symlink(target, path)
	default:
		err = os.WriteFile(path, []byte(content), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestGitListsTrackedFilesFromTheTop(t *testing.T) {
	top := newRepository(t)
	writeFile(t, top, "a b/x_test.go", "package x\n")
	writeFile(t, top, "sub/y.sh", "")
	writeFile(t, top, "sub/untracked.sh", "")
	gitIn(t, top, "add", "a b/x_test.go", "sub/y.sh")

	found, err := repositoryTop(filepath.Join(top, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := trackedFiles(found)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a b/x_test.go", "sub/y.sh"}; !slices.Equal(files, want) {
		t.Errorf("trackedFiles = %q, want %q", files, want)
	}
}

func TestGitListsAConflictedPathOnce(t *testing.T) {
	top := newRepository(t)
	writeFile(t, top, "a.sh", "one\n")
	gitIn(t, top, "add", "a.sh")
	blob := strings.TrimSpace(gitIn(t, top, "hash-object", "-w", "a.sh"))
	stages := ""
	for stage := 1; stage <= 3; stage++ {
		stages += "100644 " + blob + " " + string(rune('0'+stage)) + "\tc.sh\n"
	}
	command := exec.Command("git", "update-index", "--index-info")
	command.Dir, command.Stdin = top, strings.NewReader(stages)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git update-index: %v\n%s", err, out)
	}
	files, err := trackedFiles(top)
	if err != nil || !slices.Equal(files, []string{"a.sh", "c.sh"}) {
		t.Errorf("trackedFiles = %q, %v, want a.sh and c.sh once", files, err)
	}
}

// A failed command's error is one line, however many lines it wrote on standard error: a finding is one line.
func TestGitErrorIsOneLine(t *testing.T) {
	_, err := runGit(exec.Command("sh", "-c", "printf 'fatal: one\\r\\nhint: two\\n' >&2; exit 1"))
	if err == nil || err.Error() != "git -c: fatal: one hint: two" {
		t.Errorf("runGit(two lines on stderr) = %q, want them on one line", err)
	}
}
