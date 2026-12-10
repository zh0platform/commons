package withdb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// maxRunName is one DNS label, which a run's name, its network's, stays within (maxProject).
const maxRunName = 63

// runName is the form of a run's name (startStack): a Project, the owner tag, the runner's process ID and 8 base32
// characters.
var runName = regexp.MustCompile(`^[a-z][a-z0-9-]*-([0-9a-f]{8})-([0-9]{1,7})-[a-z2-7]{8}$`)

// checkRun accepts a cleanup stage's inputs only for a run of this machine under an absolute, clean temporary folder.
func checkRun(name, temp string) error {
	found := runName.FindStringSubmatch(name)
	switch {
	case found == nil || len(name) > maxRunName:
		return fmt.Errorf("%q is not a run's name", name)
	case found[1] != ownerTag():
		return fmt.Errorf("%s is not a run of this machine", name)
	case !filepath.IsAbs(temp) || filepath.Clean(temp) != temp:
		return fmt.Errorf("the temporary folder %q is not absolute and clean", temp)
	}
	return nil
}

// armingLine is what a runner writes into the liveness pipe before it starts its cleanup process.
func armingLine(name string) string {
	return "withdb-reap:" + name + "\n"
}

// readArming reads the arming line from the liveness pipe and accepts only this run's: a cleanup process that no
// runner armed for its run never acts.
func readArming(r io.Reader, name string) error {
	want := armingLine(name)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != want {
		return fmt.Errorf("the liveness pipe does not arm %s", name)
	}
	return nil
}

// init runs a cleanup stage when WITHDB_REAPER names one, before anything of the product runs.
func init() { //nolint:gochecknoinits // a stage must run before the product's main, which may run other modes before Run (core's runner); Go has no earlier hook
	if value, set := os.LookupEnv(reaperVariable); set {
		os.Exit(cleanupStage(value))
	}
}

// readyFile is the cleanup stages' descriptor 3: the ready pipe back to the runner. Standard output is not used, as a
// package init that runs before withdb's may print there.
var readyFile = os.NewFile(3, "ready")

// cleanupStage runs the stage WITHDB_REAPER names, detach or reap, and answers its exit status: 2, with nothing done,
// for anything else, and for inputs that do not validate.
func cleanupStage(value string) int {
	stage, name, _ := strings.Cut(value, ":")
	err := fmt.Errorf("%s=%q is not a cleanup stage", reaperVariable, value)
	if stage == "detach" || stage == "reap" {
		err = validStage(name, os.Getenv("TMPDIR"))
	}
	if err != nil {
		report(fmt.Errorf("the cleanup process: %w; nothing done", err))
		return 2
	}
	if stage == "detach" {
		return detach(name)
	}
	return reap(name)
}

// validStage checks what a stage can check without reading: its standard input and descriptor 3 are pipes, as a
// runner gives them, and the run is of this machine.
func validStage(name, temp string) error {
	for _, f := range []*os.File{os.Stdin, readyFile} {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errors.New("its standard input and descriptor 3 are not pipes")
		}
	}
	return checkRun(name, temp)
}

// detach starts reap in a session of its own, outside the runner's process tree, with its pipes.
func detach(name string) int {
	self, err := os.Executable()
	if err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w", name, err))
		return 1
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), reaperVariable+"=reap:"+name)
	cmd.Stdin, cmd.Stderr, cmd.ExtraFiles = os.Stdin, os.Stderr, []*os.File{readyFile}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w", name, err))
		return 1
	}
	return 0
}

// reap waits on the liveness pipe (its standard input) for the runner's byte; at its end without one, the runner is
// gone without its cleanup, and reap removes the run. Its descriptor 3 is the ready pipe.
func reap(name string) int {
	temp := os.Getenv("TMPDIR")
	container, err := armed(name)
	if err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w; nothing done", name, err))
		return 2
	}
	_, _ = readyFile.Write([]byte{1})
	_ = readyFile.Close()
	if n, _ := os.Stdin.Read(make([]byte, 1)); n == 1 {
		return 0
	}
	// Its Docker calls print nothing (no output): its one line is the only one.
	s := &stack{name: name, folder: filepath.Join(temp, name), container: container, product: Product{Root: "/"}}
	s.base = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, reaperVariable+"=") })
	if err := s.remove(false); err != nil {
		report(err)
		return 1
	}
	_, _ = fmt.Fprintf(os.Stderr, "withdb: removed %s after its runner ended without its cleanup\n", name)
	return 0
}

// armed reads the arming line (validStage checked the rest), moves to /, which holds no Compose file, and answers the
// id of the container reap runs in, empty on the host.
func armed(name string) (string, error) {
	if err := readArming(os.Stdin, name); err != nil {
		return "", err
	}
	if err := os.Chdir("/"); err != nil {
		return "", err
	}
	return ownContainer()
}

// startCleanup starts the run's cleanup process (package documentation): the liveness pipe, armed for this run, whose
// write end the stack keeps and hands every Docker call, and the ready byte back within callBound. On a failure the
// caller's finish tells a cleanup process that came to exist to end without acting.
func (s *stack) startCleanup() error {
	live, armed, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = live.Close() }()
	s.live = armed
	ready, readyEnd, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = ready.Close(); _ = readyEnd.Close() }()
	if _, err := io.WriteString(armed, armingLine(s.name)); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.stop, callBound)
	defer cancel()
	detach := exec.CommandContext(ctx, self)
	detach.Env = append(slices.Clone(s.base), reaperVariable+"=detach:"+s.name, "TMPDIR="+filepath.Dir(s.folder))
	detach.Stdin, detach.Stderr, detach.ExtraFiles = live, os.Stderr, []*os.File{readyEnd}
	err = detach.Run()
	_ = readyEnd.Close()
	if err != nil {
		return err
	}
	// The read ends at the bound or at a stop, whichever comes first.
	deadline, _ := ctx.Deadline()
	_ = ready.SetReadDeadline(deadline)
	defer context.AfterFunc(ctx, func() { _ = ready.SetReadDeadline(time.Now()) })()
	_, err = io.ReadFull(ready, make([]byte, 1))
	return err
}

// release tells the cleanup process that the runner's own removal ran, so it ends without acting. A cleanup process
// already gone changes nothing: the removal ran.
func (s *stack) release() {
	if s.live != nil {
		_, _ = s.live.Write([]byte{1})
		_ = s.live.Close()
		s.live = nil
	}
}
