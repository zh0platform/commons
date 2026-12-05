package repo

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/zh0platform/commons/internal/gittest"
)

func TestGitListsTrackedFilesFromTheTop(t *testing.T) {
	top := gittest.New(t)
	gittest.Write(t, top, "a b/x_test.go", "package x\n")
	gittest.Write(t, top, "sub/y.sh", "")
	gittest.Write(t, top, "sub/untracked.sh", "")
	gittest.Git(t, top, "add", "a b/x_test.go", "sub/y.sh")

	found, err := Top(filepath.Join(top, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Tracked(found)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a b/x_test.go", "sub/y.sh"}; !slices.Equal(files, want) {
		t.Errorf("trackedFiles = %q, want %q", files, want)
	}
}

func TestGitListsAConflictedPathOnce(t *testing.T) {
	top := gittest.New(t)
	gittest.Write(t, top, "a.sh", "one\n")
	gittest.Git(t, top, "add", "a.sh")
	blob := strings.TrimSpace(gittest.Git(t, top, "hash-object", "-w", "a.sh"))
	stages := ""
	for stage := 1; stage <= 3; stage++ {
		stages += "100644 " + blob + " " + string(rune('0'+stage)) + "\tc.sh\n"
	}
	command := exec.Command("git", "update-index", "--index-info")
	command.Dir, command.Stdin = top, strings.NewReader(stages)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git update-index: %v\n%s", err, out)
	}
	files, err := Tracked(top)
	if err != nil || !slices.Equal(files, []string{"a.sh", "c.sh"}) {
		t.Errorf("trackedFiles = %q, %v, want a.sh and c.sh once", files, err)
	}
}

func TestEntriesCarryTheIndexModeOfEachPathOnce(t *testing.T) {
	top := gittest.New(t)
	gittest.Write(t, top, "a.sh", "one\n")
	gittest.Write(t, top, "link.sh", gittest.LinkTo+"a.sh")
	gittest.Git(t, top, "add", "a.sh", "link.sh")
	blob := strings.TrimSpace(gittest.Git(t, top, "hash-object", "-w", "a.sh"))
	gittest.Git(t, top, "update-index", "--add", "--cacheinfo", "160000,"+blob+",sub")
	for stage := 1; stage <= 2; stage++ {
		command := exec.Command("git", "update-index", "--index-info")
		command.Dir, command.Stdin = top, strings.NewReader("100644 "+blob+" "+string(rune('0'+stage))+"\tc.sh\n")
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git update-index: %v\n%s", err, out)
		}
	}
	entries, err := Entries(top)
	want := []Entry{{"a.sh", "100644"}, {"c.sh", "100644"}, {"link.sh", "120000"}, {"sub", "160000"}}
	if err != nil || !slices.Equal(entries, want) {
		t.Errorf("Entries = %v, %v, want %v", entries, err, want)
	}
}

func TestReadPlainFollowsNoLinkAndOpensOnlyRegularFiles(t *testing.T) {
	top := t.TempDir()
	gittest.Write(t, top, "dir/a.txt", "text\n")
	gittest.Write(t, top, "link.txt", gittest.LinkTo+"dir/a.txt")
	gittest.Write(t, top, "linked", gittest.LinkTo+"dir")
	if err := syscall.Mkfifo(filepath.Join(top, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if text, err := ReadPlain(root, "dir/a.txt"); text != "text\n" || err != nil {
		t.Errorf("ReadPlain(dir/a.txt) = %q, %v, want its text", text, err)
	}
	for _, name := range []string{"link.txt", "linked/a.txt", "pipe", "dir"} {
		if _, err := ReadPlain(root, name); !errors.Is(err, ErrSkipped) {
			t.Errorf("ReadPlain(%s) = %v, want ErrSkipped", name, err)
		}
	}
	for _, name := range []string{"gone.txt", "dir/a.txt/b.go"} { // the second's folder is a file now
		if _, err := ReadPlain(root, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ReadPlain(%s) = %v, want a missing file", name, err)
		}
	}
}

func TestReadTextStopsAtANulByteInTheProbe(t *testing.T) {
	top := t.TempDir()
	late := strings.Repeat("x", BinaryProbe) + "\x00"
	gittest.Write(t, top, "binary", "x\x00"+strings.Repeat("x", BinaryProbe))
	gittest.Write(t, top, "late", late)
	root, err := os.OpenRoot(top)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if _, err := ReadText(root, "binary"); !errors.Is(err, ErrBinary) {
		t.Errorf("ReadText(binary) = %v, want ErrBinary", err)
	}
	if text, err := ReadText(root, "late"); text != late || err != nil {
		t.Errorf("ReadText(late) = %d bytes, %v, want all %d: the NUL lies past the probe", len(text), err, len(late))
	}
}
