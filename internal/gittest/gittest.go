// Package gittest builds Git repositories in temporary folders for the module's tests.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Deleted and LinkTo are fixture contents Write turns into a missing file and a symbolic link to the rest.
const (
	Deleted = "\x00deleted"
	LinkTo  = "\x00link:"
)

// New makes a Git repository in a temporary folder and returns its top.
func New(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	Git(t, top, "init", "-q")
	return top
}

// Git runs one git command in dir and returns its combined output; a failure ends the test.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// Write puts content at name below top, making its folders; Deleted writes nothing, LinkTo+target a link to target.
func Write(t *testing.T, top, name, content string) {
	t.Helper()
	path := filepath.Join(top, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	var err error
	switch target, isLink := strings.CutPrefix(content, LinkTo); {
	case content == Deleted:
	case isLink:
		err = os.Symlink(target, path)
	default:
		err = os.WriteFile(path, []byte(content), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
