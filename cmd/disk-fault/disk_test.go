//go:build linux && diskfault

package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests mount and unmount as root, so they run only on a machine that is thrown away: CI's disk-fault job.
// The command is this test binary, started again with asCommand set.
const asCommand = "DISK_FAULT_TEST_COMMAND"

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A product's file is open throughout: it meets a full disk, a read-only one, and after each restore its data is there.
func TestAProductMeetsAFullAndAReadOnlyDisk(t *testing.T) {
	path := folder(t, base(t), "a volume")
	must(t, "create", path, "64")
	allocated(t, path)
	// The kernel zeroes a table left to it within seconds, and on a loop device that takes its blocks out of the image.
	groups := sh(t, "dumpe2fs", imageOf(path))
	if all, zeroed := strings.Count(groups, ": (Blocks "), strings.Count(groups, "ITABLE_ZEROED"); all == 0 || zeroed != all {
		t.Errorf("%d of %d inode tables were written at creation", zeroed, all)
	}
	log := filepath.Join(folder(t, path, "product"), "log")
	held, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	write := func(want error) {
		t.Helper()
		var got error
		for range 3 { // the first may still fit the file's last block
			_, err := held.Write(make([]byte, 4096))
			got = errors.Join(got, err)
		}
		if !errors.Is(got, want) {
			t.Errorf("a write to the open file: %v, want %v", got, want)
		}
		if err := held.Sync(); want != syscall.ENOSPC && !errors.Is(err, want) {
			t.Errorf("its sync: %v, want %v", err, want)
		}
	}
	fresh := func(want error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, "product/fresh"), make([]byte, 1<<20), 0o600); !errors.Is(err, want) {
			t.Errorf("a new file: %v, want %v", err, want)
		}
	}
	write(nil)
	fresh(nil)

	must(t, "fill", path)
	write(syscall.ENOSPC)
	if err := os.Remove(filepath.Join(path, "product/fresh")); err != nil {
		t.Fatal(err)
	}
	must(t, "fill", path) // again: what was freed
	fresh(syscall.ENOSPC)
	allocated(t, path)
	must(t, "restore", path) // writable, so the product keeps running
	write(nil)
	fresh(nil)

	must(t, "fill", path)
	must(t, "read-only", path)
	must(t, "read-only", path)
	write(syscall.EROFS)
	fresh(syscall.EROFS)
	before, err := os.ReadFile(log)
	if err != nil || len(before) == 0 {
		t.Errorf("a read: %d bytes, %v", len(before), err)
	}
	refused(t, "read-only", "fill", path)
	refused(t, "stop the product first", "restore", path)
	refused(t, "stop the product first", "remove", path)
	write(syscall.EROFS)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	must(t, "restore", path)
	if after, err := os.ReadFile(log); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the product's data: %d bytes, %v, want the %d from before", len(after), err, len(before))
	}
	fresh(nil)
	if _, err := os.Lstat(filepath.Join(path, filler)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the filler after restore: %v", err)
	}
	loop := filepath.Base(source(t, path))
	if recorded, err := os.ReadFile(filepath.Join("/sys/fs/ext4", loop, "errors_count")); err != nil || string(recorded) != "0\n" {
		t.Errorf("errors_count %q, %v, want 0", recorded, err)
	}
	allocated(t, path)

	must(t, "remove", path)
	if at := source(t, path); at != "" || inUse(t, path) {
		t.Errorf("after remove: %q mounted, or a loop device holds the image", at)
	}
	if _, err := os.Lstat(imageOf(path)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the image after remove: %v", err)
	}
	if left, err := os.ReadDir(path); err != nil || len(left) > 0 {
		t.Errorf("the folder after remove: %v, %v, want it empty", left, err)
	}
}

// G-16: whatever is at the path and not the command's own volume stays as it is.
func TestAnythingElseIsRefusedUntouched(t *testing.T) {
	root := base(t)
	made := func(t *testing.T, name string) string {
		t.Helper()
		path := folder(t, root, name)
		must(t, "create", path, "64")
		return path
	}
	byHand := func(t *testing.T, name, image string, options ...string) string {
		t.Helper()
		path := folder(t, root, name)
		sh(t, "truncate", "-s", "64M", image)
		sh(t, "mkfs.ext4", append(options, "-q", image)...)
		mountAt(t, path, "-o", "loop", image)
		return path
	}
	every := []string{"fill", "read-only", "restore", "remove"}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, name string) string
		calls []string
	}{
		{"a plain folder", func(t *testing.T, name string) string { return folder(t, root, name) }, every},
		{"a volume without the label", func(t *testing.T, name string) string { return byHand(t, name, filepath.Join(root, "unlabelled")) }, every},
		{"a volume with the label and the image's name", func(t *testing.T, name string) string {
			image := filepath.Join(folder(t, root, "images"), filepath.Base(imageOf(filepath.Join(root, name))))
			return byHand(t, name, image, "-L", label)
		}, every},
		{"the image of another path", func(t *testing.T, name string) string {
			own, path := made(t, "its own path"), folder(t, root, name)
			unmountAt(t, own)
			mountAt(t, path, "-o", "loop", imageOf(own))
			before := look(t, path)
			refused(t, "in use", "restore", own)
			refused(t, "in use", "remove", own)
			if after := look(t, path); after != before {
				t.Errorf("a call at the image's own path changed it:\n%s\nbefore:\n%s", after, before)
			}
			return path
		}, every},
		{"a mount on top of its volume", func(t *testing.T, name string) string {
			path := made(t, name)
			mountAt(t, path, "-t", "tmpfs", "-o", "mode=755", "tmpfs") // refused for what it is, not for its mode
			return path
		}, every},
		{"a mount where only the image is", func(t *testing.T, name string) string {
			path := made(t, name)
			unmountAt(t, path)
			mountAt(t, path, "-t", "tmpfs", "-o", "mode=755", "tmpfs") // refused for what it is, not for its mode
			return path
		}, every},
		{"its volume with another label", func(t *testing.T, name string) string {
			path := made(t, name)
			sh(t, "e2label", source(t, path), "other")
			t.Cleanup(func() { sh(t, "e2label", source(t, path), label) }) // so that the cleanup can remove it
			return path
		}, every},
		{"a folder others can write to", func(t *testing.T, name string) string {
			parent := folder(t, root, "shared")
			path := folder(t, parent, name)
			must(t, "create", path, "64")
			chmod(t, parent, 0o777)
			t.Cleanup(func() { chmod(t, parent, 0o755) })
			return path
		}, every},
		{"a link as the filler", func(t *testing.T, name string) string {
			path := made(t, name)
			if err := os.Symlink("product", filepath.Join(path, filler)); err != nil {
				t.Fatal(err)
			}
			return path
		}, []string{"fill", "restore"}},
		{"a mount as the filler", func(t *testing.T, name string) string {
			path := made(t, name)
			touch(t, filepath.Join(path, filler))
			touch(t, filepath.Join(root, "mounted"))
			mountAt(t, filepath.Join(path, filler), "--bind", filepath.Join(root, "mounted"))
			return path
		}, []string{"fill", "restore"}},
		{"a hard link as the filler", func(t *testing.T, name string) string {
			path := made(t, name)
			touch(t, filepath.Join(path, "linked"))
			if err := os.Link(filepath.Join(path, "linked"), filepath.Join(path, filler)); err != nil {
				t.Fatal(err)
			}
			return path
		}, []string{"fill", "restore"}},
		{"a product's file as the filler", func(t *testing.T, name string) string {
			path := made(t, name)
			touch(t, filepath.Join(path, filler))
			chmod(t, filepath.Join(path, filler), 0o644)
			return path
		}, []string{"fill", "restore"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := c.setup(t, c.name)
			touch(t, filepath.Join(path, "product"))
			before := look(t, path)
			for _, call := range c.calls {
				refused(t, "", call, path)
				if after := look(t, path); after != before {
					t.Fatalf("%s changed it:\n%s\nbefore:\n%s", call, after, before)
				}
			}
			refused(t, "", "create", path, "64")
			if after := look(t, path); after != before {
				t.Errorf("create changed it:\n%s\nbefore:\n%s", after, before)
			}
			touch(t, filepath.Join(path, "product")) // still writable
		})
	}
}

func TestCreateRefusesAndCleansUp(t *testing.T) {
	root := base(t)
	path := folder(t, root, "volume")
	none := func(what string) {
		t.Helper()
		if _, err := os.Lstat(imageOf(path)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s left an image: %v", what, err)
		}
	}
	for _, args := range [][]string{
		{}, {"create", path}, {"create", path, "63"}, {"create", path, "16385"}, {"create", path, "64M"}, {"fill", path, "64"},
		{"create", "volume", "64"}, {"empty", path},
	} {
		if exit, out, said := start(command(args...)); exit != 2 || out != "" || strings.Count(said, "\n") != 1 {
			t.Errorf("%q: exit %d, %q, %q, want 2 and one line", args, exit, out, said)
		}
	}
	reachable := filepath.Join(root, "disk-fault")
	sh(t, "cp", command().Path, reachable)
	nobody := command("create", path, "64")
	nobody.Path = reachable
	nobody.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	if exit, _, said := start(nobody); exit != 1 || !strings.Contains(said, "only as root") {
		t.Errorf("without root: exit %d, %q", exit, said)
	}
	none("a call without root")
	refused(t, "no such file", "create", filepath.Join(root, "missing"), "64")

	var on syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(images), &on); err != nil {
		t.Fatal(err)
	}
	ballast := filepath.Join(root, "ballast")                                       // leaves 1 GiB, and the volume needs its own size beside it
	sh(t, "fallocate", "-l", fmt.Sprint(on.Bavail*uint64(on.Bsize)-spare), ballast) //nolint:gosec // a block size is positive
	refused(t, "MiB are free", "create", path, "64")
	none("too little space")
	if err := os.Remove(ballast); err != nil {
		t.Fatal(err)
	}

	// Without this one capability the image is made and formatted, and the mount fails.
	unable := command("create", path, "64")
	unable.Args = append([]string{"setpriv", "--inh-caps=-sys_admin", "--bounding-set=-sys_admin"}, unable.Args...)
	unable.Path = "/usr/bin/setpriv"
	if exit, _, said := start(unable); exit != 1 || !strings.Contains(said, "mount:") {
		t.Errorf("a mount that fails: exit %d, %q", exit, said)
	}
	none("a mount that failed")
}

// What a killed call leaves, built by hand; and two volumes whose folders have one name.
func TestCallsGoByTheStateTheyFind(t *testing.T) {
	root := base(t)
	path, other := folder(t, folder(t, root, "one"), "volume"), folder(t, folder(t, root, "two"), "volume")
	must(t, "create", path, "64")
	must(t, "create", other, "64")
	touch(t, filepath.Join(path, "product"))
	must(t, "fill", path)
	touch(t, filepath.Join(other, "product")) // it is another volume, not full

	unmountAt(t, path)
	refused(t, "`restore`", "create", path, "64")
	refused(t, "not mounted", "fill", path)
	refused(t, "not mounted", "read-only", path)
	touch(t, filepath.Join(path, "beneath"))
	refused(t, "not empty", "restore", path)
	if err := os.Remove(filepath.Join(path, "beneath")); err != nil {
		t.Fatal(err)
	}
	must(t, "restore", path)
	if _, err := os.Lstat(filepath.Join(path, "product")); err != nil {
		t.Error(err)
	}
	unmountAt(t, path)
	must(t, "remove", path)
	refused(t, "not a volume", "remove", path)

	for _, size := range []string{"0", "64M"} { // killed before it had its size, and before it was formatted
		sh(t, "truncate", "-s", size, imageOf(path))
		refused(t, "`remove`", "restore", path)
		must(t, "remove", path)
	}
	must(t, "create", path, "64")
}

func TestOneCallAtATimeHoldsTheVolume(t *testing.T) {
	path := folder(t, base(t), "volume")
	must(t, "create", path, "1024")
	running := command("fill", path)
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- running.Wait() }()
	again := time.NewTicker(time.Millisecond)
	defer again.Stop()
	for begun := false; !begun; { // the filler shows that the call has the volume
		select {
		case err := <-ended:
			t.Fatalf("the fill ended before it was seen: %v", err)
		case <-again.C:
			_, err := os.Lstat(filepath.Join(path, filler))
			begun = err == nil
		}
	}
	if err := running.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	refused(t, "another call", "restore", path)
	if said, err := exec.Command("umount", path).CombinedOutput(); err == nil {
		t.Errorf("an unmount under a running fill passed: %s", said)
	}
	if err := running.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err == nil {
		t.Error("the fill ended before it was killed")
	}
	must(t, "restore", path) // from what the killed fill left
}

// base is a folder of root's that is removed with every volume below it.
func base(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatal("these tests need root, on a machine that is thrown away")
	}
	root, err := os.MkdirTemp("/var/lib", "disk-fault-test-")
	if err != nil {
		t.Fatal(err)
	}
	chmod(t, root, 0o755)
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	return root
}

// folder makes a folder, and removes the command's volume there when the test ends.
func folder(t *testing.T, parent, name string) string {
	t.Helper()
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0o755); err != nil { //nolint:gosec // an ordinary folder, as a product has
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Lstat(imageOf(path)); err == nil {
			must(t, "remove", path)
		}
	})
	return path
}

func imageOf(path string) string {
	return fmt.Sprintf("/var/lib/disk-fault/%x", sha256.Sum256([]byte(path)))
}

func mountAt(t *testing.T, path string, args ...string) {
	t.Helper()
	sh(t, "mount", append(args, path)...)
	t.Cleanup(func() { sh(t, "umount", path) })
}

// unmountAt unmounts the command's volume by hand and waits until its image is free.
func unmountAt(t *testing.T, path string) {
	t.Helper()
	sh(t, "umount", path)
	if err := (place{image: imageOf(path)}).letGo(); err != nil {
		t.Fatal(err)
	}
}

// inUse says whether a loop device holds the path's image.
func inUse(t *testing.T, path string) bool {
	t.Helper()
	return strings.Contains(sh(t, "losetup", "--list", "--noheadings", "--output", "BACK-FILE"), imageOf(path))
}

// source is the device of the topmost mount at the path, empty without one.
func source(t *testing.T, path string) string {
	t.Helper()
	said, err := exec.Command("findmnt", "-rno", "SOURCE", "--mountpoint", path).Output()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		t.Fatal(err)
	}
	lines := strings.Fields(string(said))
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// allocated checks that the image takes its full size from the disk, whatever the volume holds.
func allocated(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(imageOf(path))
	if err != nil {
		t.Fatal(err)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || info.Size() != 64<<20 || stat.Blocks*512 < info.Size() {
		t.Errorf("the image has %d bytes and %+v, want all of 64 MiB allocated", info.Size(), info.Sys())
	}
}

// look describes a path: what is mounted there and how, its entries with their content, and its free space.
func look(t *testing.T, path string) string {
	t.Helper()
	sh(t, "sync", "-f", path)
	var on syscall.Statfs_t
	if err := syscall.Statfs(path, &on); err != nil {
		t.Fatal(err)
	}
	mounts, _ := exec.Command("findmnt", "-rno", "SOURCE,FSTYPE,OPTIONS", "--mountpoint", path).Output() // status 1: none
	free := fmt.Sprint(on.Bfree)
	if len(mounts) == 0 {
		free = "the machine's own" // others write there too
	}
	return fmt.Sprintf("%s%s\nfree %s", mounts, sh(t, "sh", "-c", `cd "$1" && ls -la --time-style=full-iso && find . -type f -exec sha256sum {} +`, "sh", path), free)
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	said, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v: %s", name, args, err, said)
	}
	return string(said)
}

// command is disk-fault with these arguments.
func command(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), asCommand+"=1", "GORACE=atexit_sleep_ms=0") // the race detector holds every exit for a second
	return cmd
}

func start(cmd *exec.Cmd) (exit int, out, said string) {
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); cmd.ProcessState == nil {
		return -1, "", err.Error()
	}
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func must(t *testing.T, args ...string) {
	t.Helper()
	if exit, out, said := start(command(args...)); exit != 0 || said != "" || strings.Count(out, "\n") != 1 {
		t.Fatalf("%q: exit %d, %q, %q, want 0 and one line", args, exit, out, said)
	}
}

func refused(t *testing.T, why string, args ...string) {
	t.Helper()
	if exit, out, said := start(command(args...)); exit != 1 || out != "" || strings.Count(said, "\n") != 1 || !strings.Contains(said, why) {
		t.Errorf("%q: exit %d, %q, %q, want 1 and one line with %q", args, exit, out, said, why)
	}
}
