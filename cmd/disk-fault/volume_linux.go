package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	images  = "/var/lib/disk-fault" // the images and the lock; root's, mode 0700
	label   = "disk-fault"          // the volume's ext4 label, the marker a person sees
	filler  = ".disk-fault-filler"  // below the volume's root
	spare   = 1 << 30               // stays free for others on the images' file system
	toolCap = 10 * time.Minute      // each tool's
	settle  = 30 * time.Second      // the kernel's, to show a read-only volume or let a loop device go
)

var errForeign = errors.New("not a volume of this command")

// place is one path and the image that belongs to it.
type place struct {
	path, image string
	lock        *os.File // held by this process and every tool it starts
}

// volume is the command's own volume mounted at a place, its root folder held open.
type volume struct {
	root *os.Root
	loop string // the loop device's name
	dev  uint64
	mount
}

func run(call, path string, mib int64) (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("it runs only as root")
	}
	if err := os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin"); err != nil { // root's tools, whatever the caller's PATH
		return "", err
	}
	for _, tool := range []string{"mkfs.ext4", "e2fsck", "mount"} {
		if _, err := exec.LookPath(tool); err != nil {
			return "", err
		}
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if err := rootsOwn(path); err != nil {
		return "", err
	}
	if call == "create" {
		if err := os.Mkdir(images, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	if err := rootsOwn(images); errors.Is(err, fs.ErrNotExist) {
		return "", errForeign // nothing was ever created
	} else if err != nil {
		return "", err
	}
	lock, err := os.OpenFile(filepath.Join(images, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", fmt.Errorf("another call is running: %w", err)
	}
	p := place{path: path, image: filepath.Join(images, fmt.Sprintf("%x", sha256.Sum256([]byte(path)))), lock: lock}
	switch call {
	case "create":
		return "created", p.create(mib << 20)
	case "fill":
		return "full", p.fill()
	case "read-only":
		return "read-only", p.readOnly()
	case "restore":
		return "restored", p.restore()
	default:
		return "removed", p.remove()
	}
}

// rootsOwn refuses a folder that another user could swap for something else between a check and its use.
func rootsOwn(path string) error {
	for {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || !info.IsDir() || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s must be a folder of root's that nobody else can write to", path)
		}
		if path == "/" {
			return nil
		}
		path = filepath.Dir(path)
	}
}

func (p place) create(size int64) error {
	if err := p.free(); err != nil {
		return err
	}
	if _, err := os.Lstat(p.image); err == nil {
		return errors.New("an image for this path exists: `restore` brings its data back, `remove` deletes it")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var on syscall.Statfs_t
	if err := syscall.Statfs(images, &on); err != nil {
		return err
	}
	if left := int64(on.Bavail) * int64(on.Bsize); left-size < spare { //nolint:gosec // no disk has 2^63 bytes
		return fmt.Errorf("%d MiB are free in %s; the volume and 1 GiB beside it need %d", left>>20, images, (size+spare)>>20)
	}
	image, err := os.OpenFile(p.image, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = syscall.EINTR
	for errors.Is(err, syscall.EINTR) {
		err = syscall.Fallocate(int(image.Fd()), 0, 0, size) // in full, so a full volume takes nothing more from the disk
	}
	err = errors.Join(err, image.Close())
	if err == nil { // discard would give the image's blocks back to the disk
		err = p.tool(1, "mkfs.ext4", "-q", "-m", "0", "-E", "nodiscard", "-L", label, p.image)
	}
	if err == nil {
		err = p.mount()
	}
	if err != nil {
		if held := p.letGo(); held != nil { // a mount that ran into its deadline may have come about
			return errors.Join(err, held)
		}
		return errors.Join(err, os.Remove(p.image))
	}
	return nil
}

func (p place) fill() error {
	v, err := p.open()
	if err != nil {
		return err
	}
	defer func() { _ = v.root.Close() }()
	if v.readOnly() {
		return errors.New("the volume is read-only; `restore` it first")
	}
	file, err := v.root.OpenFile(filler, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if errors.Is(err, fs.ErrExist) {
		if err := v.ownFiller(v.root.Lstat(filler)); err != nil { // before the open, which would block on a pipe
			return err
		}
		if file, err = v.root.OpenFile(filler, os.O_WRONLY|os.O_APPEND, 0); err == nil {
			err = v.ownFiller(file.Stat())
		}
	}
	if err == nil {
		err = fillUp(file)
	}
	if file != nil {
		err = errors.Join(err, file.Close())
	}
	return err
}

// fillUp writes ever smaller pieces until not one block is left, also of what a sync gives back.
func fillUp(file *os.File) error {
	zeros := make([]byte, 1<<20)
	size, wrote := len(zeros), 0
	for {
		n, err := file.Write(zeros[:size])
		wrote += n
		switch {
		case err == nil:
		case !errors.Is(err, syscall.ENOSPC):
			return err
		case size > 1024: // ext4's smallest block
			size /= 4
		default:
			if err := file.Sync(); err != nil || wrote == 0 {
				return err
			}
			size, wrote = len(zeros), 0
		}
	}
}

// readOnly triggers ext4's own error handling: a remount fails while a product holds a file open for writing.
func (p place) readOnly() error {
	v, err := p.open()
	if err != nil {
		return err
	}
	defer func() { _ = v.root.Close() }()
	if v.readOnly() {
		return nil
	}
	trigger, err := os.OpenFile(filepath.Join("/sys/fs/ext4", v.loop, "trigger_fs_error"), os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("the kernel cannot trigger a file system error: %w", err)
	}
	_, err = trigger.WriteString("disk-fault")
	if err = errors.Join(err, trigger.Close()); err != nil {
		return err
	}
	turned, err := until(func() (bool, error) {
		now, _, err := top(p.path)
		return now.dev == v.mount.dev && now.readOnly(), err
	})
	if err == nil && !turned {
		err = fmt.Errorf("not read-only after %v, its state is unknown; `restore` continues", settle)
	}
	return err
}

func (p place) restore() error {
	_, mounted, err := top(p.path)
	if err != nil {
		return err
	}
	if mounted {
		v, err := p.open()
		if err != nil {
			return err
		}
		recorded, err := os.ReadFile(filepath.Join("/sys/fs/ext4", v.loop, "errors_count"))
		if err == nil && !v.readOnly() && string(bytes.TrimSpace(recorded)) == "0" {
			return errors.Join(v.empty(), v.root.Close())
		}
		if err := errors.Join(err, v.root.Close()); err != nil {
			return err
		}
		if err := p.unmount("`restore`"); err != nil {
			return err
		}
	} else if err := errors.Join(p.idle(), p.free()); err != nil {
		return err
	}
	if found, err := labelOf(p.image); err != nil {
		return err
	} else if found != label {
		return errors.New("its image holds no file system of this command; `remove` deletes it")
	}
	if err := p.tool(2, "e2fsck", "-f", "-p", p.image); err != nil { // 1 is a repaired one: the recovered journal
		return fmt.Errorf("not mounted, its image is kept; `restore` tries again, `remove` deletes it: %w", err)
	}
	if err := p.mount(); err != nil {
		return fmt.Errorf("not mounted, its image is kept; `restore` tries again, `remove` deletes it: %w", err)
	}
	v, err := p.open()
	if err != nil {
		return err
	}
	return errors.Join(v.empty(), v.root.Close())
}

func (p place) remove() error {
	_, mounted, err := top(p.path)
	if err != nil {
		return err
	}
	if !mounted {
		if err := p.idle(); err != nil {
			return err
		}
		return os.Remove(p.image)
	}
	v, err := p.open()
	if err != nil {
		return err
	}
	if err := v.root.Close(); err != nil {
		return err
	}
	if err := p.unmount("`remove`"); err != nil {
		return err
	}
	return os.Remove(p.image)
}

// open finds the command's own volume at the path, or refuses what is there.
func (p place) open() (*volume, error) {
	at, mounted, err := top(p.path)
	if err != nil {
		return nil, err
	}
	if !mounted {
		if p.imageExists() == nil {
			return nil, errors.New("its volume is not mounted; `restore` mounts it, `remove` deletes it")
		}
		return nil, errForeign
	}
	device := filepath.Join("/sys/dev/block", at.dev)
	backing, err := os.ReadFile(filepath.Join(device, "loop/backing_file"))
	if err != nil || strings.TrimSuffix(string(backing), "\n") != p.image || at.kind != "ext4" || at.root != "/" {
		return nil, errForeign // no loop device, another image, or a part of the volume
	}
	name, err := os.Readlink(device)
	if err != nil {
		return nil, err
	}
	v := &volume{loop: filepath.Base(name), mount: at}
	if found, err := labelOf(filepath.Join("/dev", v.loop)); err != nil {
		return nil, err
	} else if found != label {
		return nil, errForeign
	}
	if v.root, err = os.OpenRoot(p.path); err != nil {
		return nil, err
	}
	// The folder now held open is on that device: nothing else is mounted on top.
	info, err := v.root.Stat(".")
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok {
			v.dev = uint64(stat.Dev)
		}
		if major, minor := v.dev>>8&0xfff|v.dev>>32&^0xfff, v.dev&0xff|v.dev>>12&^0xff; !ok || fmt.Sprintf("%d:%d", major, minor) != at.dev {
			err = errForeign
		}
	}
	if err != nil {
		return nil, errors.Join(err, v.root.Close())
	}
	return v, nil
}

// empty removes the filler.
func (v *volume) empty() error {
	info, err := v.root.Lstat(filler)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := v.ownFiller(info, err); err != nil {
		return err
	}
	return v.root.Remove(filler)
}

// ownFiller refuses a file under the filler's name that this command did not make.
func (v *volume) ownFiller(info fs.FileInfo, err error) error {
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode() != 0o600 || stat.Uid != 0 || stat.Nlink != 1 || uint64(stat.Dev) != v.dev {
		return fmt.Errorf("%s on the volume is not this command's file", filler)
	}
	return nil
}

func (p place) imageExists() error {
	info, err := os.Lstat(p.image)
	if errors.Is(err, fs.ErrNotExist) {
		return errForeign
	}
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is no regular file", p.image)
	}
	return err
}

// free refuses a path a volume cannot be mounted on without hiding something.
func (p place) free() error {
	if _, mounted, err := top(p.path); err != nil {
		return err
	} else if mounted {
		return errors.New("it is a mount point already")
	}
	if inside, err := os.ReadDir(p.path); err != nil {
		return err
	} else if len(inside) > 0 {
		return errors.New("it is not empty: the volume would hide what is there")
	}
	return nil
}

func (p place) mount() error {
	return p.tool(1, "mount", "-t", "ext4", "-o", "loop,errors=remount-ro", p.image, p.path)
}

// unmount also waits until the loop device has let the image go. It keeps it while a container still has the volume.
func (p place) unmount(again string) error {
	const noFollow = 8 // UMOUNT_NOFOLLOW
	err := syscall.Unmount(p.path, noFollow)
	if errors.Is(err, syscall.EBUSY) {
		return errors.New("a process still holds files on it; stop the product first")
	} else if err != nil {
		return err
	}
	if err := p.letGo(); err != nil {
		return fmt.Errorf("unmounted here, but another place still has it, perhaps a container; stop that, then %s again: %w", again, err)
	}
	return nil
}

func (p place) letGo() error {
	gone, err := until(func() (bool, error) {
		held, err := p.held()
		return !held, err
	})
	if err == nil && !gone {
		err = fmt.Errorf("a loop device still holds %s", p.image)
	}
	return err
}

// idle refuses an image that is missing or in use.
func (p place) idle() error {
	if err := p.imageExists(); err != nil {
		return err
	}
	if held, err := p.held(); err != nil {
		return err
	} else if held {
		return errors.New("its image is in use by a loop device, mounted at another place perhaps; it is kept")
	}
	return nil
}

// held says whether a loop device holds the image.
func (p place) held() (bool, error) {
	loops, err := filepath.Glob("/sys/block/loop*/loop/backing_file")
	if err != nil {
		return false, err
	}
	for _, loop := range loops {
		backing, err := os.ReadFile(loop)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENODEV) { // it was let go meanwhile
			return false, err
		}
		if strings.TrimSuffix(string(backing), "\n") == p.image {
			return true, nil
		}
	}
	return false, nil
}

// tool runs one of root's tools; an exit status below bad is success.
func (p place) tool(bad int, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), toolCap)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	cmd.ExtraFiles = []*os.File{p.lock} // the lock holds until the last tool has ended
	said, err := cmd.CombinedOutput()
	if status := cmd.ProcessState; err != nil && (status == nil || !status.Exited() || status.ExitCode() >= bad) {
		return fmt.Errorf("%s: %w: %s", name, err, said)
	}
	return nil
}

// until looks again until the kernel's state is as wanted, which nothing reports.
func until(reached func() (bool, error)) (bool, error) {
	again := time.NewTicker(50 * time.Millisecond)
	defer again.Stop()
	end := time.NewTimer(settle)
	defer end.Stop()
	for {
		if ok, err := reached(); ok || err != nil {
			return ok, err
		}
		select {
		case <-again.C:
		case <-end.C:
			return false, nil
		}
	}
}

// labelOf reads the ext4 label of an image or a device; empty when it holds no ext4 file system.
func labelOf(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	super := make([]byte, 136) // the superblock's start, at byte 1024
	if _, err := file.ReadAt(super, 1024); err != nil {
		return "", err
	}
	if super[56] != 0x53 || super[57] != 0xef {
		return "", nil
	}
	return string(bytes.TrimRight(super[120:136], "\x00")), nil
}

// mount is one line of the kernel's mount table.
type mount struct {
	dev, root, kind string
	options         []string
}

func (m mount) readOnly() bool {
	return slices.Contains(m.options, "ro") || slices.Contains(m.options, "emergency_ro")
}

// top is the last mount at exactly this path.
func top(path string) (at mount, mounted bool, err error) {
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return mount{}, false, err
	}
	for line := range strings.Lines(string(table)) {
		f := strings.Fields(line)
		end := slices.Index(f, "-")
		if end < 6 || len(f) < end+4 {
			return mount{}, false, fmt.Errorf("a mount table line it cannot read: %q", line)
		}
		if strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[4]) == path {
			at = mount{dev: f[2], root: f[3], kind: f[end+1], options: strings.Split(f[5]+","+f[end+3], ",")}
			mounted = true
		}
	}
	return at, mounted, nil
}
