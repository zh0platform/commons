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
)

// maxRunName is one DNS label, which a run's name, its network's, stays within (maxProject).
const maxRunName = 63

// runName is the form of a run's name (startStack): a Project, the owner tag, the runner's process ID and 8 base32
// characters.
var runName = regexp.MustCompile(`^[a-z][a-z0-9-]*-([0-9a-f]{8})-[0-9]{1,7}-[a-z2-7]{8}$`)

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

// cleanupStage runs the stage WITHDB_REAPER names, detach or reap, and answers its exit status: 2, with nothing done,
// for anything else.
func cleanupStage(value string) int {
	stage, name, _ := strings.Cut(value, ":")
	switch stage {
	case "detach":
		return detach(name)
	case "reap":
		return reap(name)
	}
	report(fmt.Errorf("%s=%q is not a cleanup stage; nothing done", reaperVariable, value))
	return 2
}

// detach starts reap in a session of its own, outside the runner's process tree, with its standard files.
func detach(name string) int {
	self, err := os.Executable()
	if err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w", name, err))
		return 1
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), reaperVariable+"=reap:"+name)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w", name, err))
		return 1
	}
	return 0
}

// reap waits on the liveness pipe (its standard input) for the runner's byte; at its end without one, the runner is
// gone without its cleanup, and reap removes the run. Its standard output is the ready pipe.
func reap(name string) int {
	s := &stack{name: name, product: Product{Root: "/"}}
	s.base = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, reaperVariable+"=") })
	temp := os.Getenv("TMPDIR")
	err := pipes()
	if err == nil {
		err = readArming(os.Stdin, name)
	}
	if err == nil {
		err = checkRun(name, temp)
	}
	if err == nil {
		s.container, err = ownContainer()
	}
	if err == nil {
		err = os.Chdir("/")
	}
	if err != nil {
		report(fmt.Errorf("the cleanup process of %s: %w; nothing done", name, err))
		return 2
	}
	s.folder = filepath.Join(temp, name)
	_, _ = os.Stdout.Write([]byte{1})
	_ = os.Stdout.Close()
	if n, _ := os.Stdin.Read(make([]byte, 1)); n == 1 {
		return 0
	}
	// The removal's Docker calls print nothing: its one line goes to the runner's standard error, kept here.
	line := os.Stderr
	if os.Stderr, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0); err != nil {
		os.Stderr = line
	}
	err = s.remove(false)
	os.Stderr = line
	if err != nil {
		report(err)
		return 1
	}
	_, _ = fmt.Fprintf(os.Stderr, "withdb: removed %s after its runner ended without its cleanup\n", name)
	return 0
}

// pipes says whether reap's standard input and output are pipes, as a runner gives them.
func pipes() error {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errors.New("its standard input and output are not pipes")
		}
	}
	return nil
}

// startCleanup starts the run's cleanup process (package documentation): the liveness pipe, armed for this run, whose
// write end the stack keeps and hands every Docker call, and the ready byte back within callBound. On any failure it
// tells a cleanup process that came to exist to end without acting.
func (s *stack) startCleanup() (err error) {
	live, armed, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = live.Close() }()
	s.live = armed
	defer func() {
		if err != nil {
			s.release()
		}
	}()
	ready, readyEnd, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = ready.Close() }()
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
	detach.Env = append(slices.Clone(s.base), reaperVariable+"=detach:"+s.name, "TMPDIR="+filepath.Clean(os.TempDir()))
	detach.Stdin, detach.Stdout, detach.Stderr = live, readyEnd, os.Stderr
	err = detach.Run()
	_ = readyEnd.Close()
	if err == nil {
		deadline, _ := ctx.Deadline()
		_ = ready.SetReadDeadline(deadline)
		var n int
		if n, err = ready.Read(make([]byte, 1)); n == 1 {
			err = nil
		} else if err == nil {
			err = io.ErrUnexpectedEOF
		}
	}
	if s.stop.Err() != nil {
		return errStopped
	}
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
