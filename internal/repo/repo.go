// Package repo is what the module's checks share about running in a repository: the Git commands they start, with
// the environment rule they share, the read that follows no link, and their exit statuses.
package repo

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Exit statuses. workaround: `go run` reports any non-zero status as 1 and prints "exit status 2", so a caller
// through go run sees only 0 or non-zero; remove when a consumer needs the difference and builds the binary instead.
const (
	ExitClean       = 0
	ExitFindings    = 1
	ExitCouldNotRun = 2
)

// Open finds the top of the repository holding the working directory and opens a root there, through which every read
// stays inside it; the caller closes the root.
func Open() (string, *os.Root, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", nil, fmt.Errorf("the working directory cannot be read: %w", err)
	}
	top, err := Top(dir)
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return "", nil, fmt.Errorf("the repository's top cannot be opened: %w", err)
	}
	return top, root, nil
}

// Top asks Git for the top of the work tree that holds dir.
func Top(dir string) (string, error) {
	command := exec.Command("git", "rev-parse", "--show-toplevel")
	command.Dir = dir
	out, err := Git(command)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// Tracked lists the files Git tracks, as paths from the top; a path in conflict is listed once.
func Tracked(top string) ([]string, error) {
	command := exec.Command("git", "ls-files", "-z", "--deduplicate")
	command.Dir = top
	out, err := Git(command)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// Entry is a tracked path and the mode the index holds for it: 120000 for a link, 160000 for a submodule.
type Entry struct {
	Path, Mode string
}

// Entries lists the tracked paths with their index modes, in Git's order; a path in conflict is listed once.
func Entries(top string) ([]Entry, error) {
	command := exec.Command("git", "ls-files", "--stage", "-z")
	command.Dir = top
	out, err := Git(command)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for record := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		meta, name, found := strings.Cut(record, "\t")
		mode, _, _ := strings.Cut(meta, " ")
		if found && (len(entries) == 0 || entries[len(entries)-1].Path != name) {
			entries = append(entries, Entry{Path: name, Mode: mode})
		}
	}
	return entries, nil
}

// ErrSkipped is ReadPlain's answer for a path it does not open: a link, a path below a linked folder, or no regular
// file.
var ErrSkipped = errors.New("not a regular file below the top without links")

// ReadPlain returns the text of name, a path from the root's top, without following any link: no part of the path
// may be a link, and the last must be a regular file both before it is opened (so a pipe cannot block the read) and
// as opened. A path missing on disk gives an error wrapping fs.ErrNotExist.
func ReadPlain(root *os.Root, name string) (string, error) {
	parts := strings.Split(name, "/")
	for index := range parts {
		info, err := root.Lstat(strings.Join(parts[:index+1], "/"))
		if err != nil {
			return "", err
		}
		last := index == len(parts)-1
		if info.Mode()&fs.ModeSymlink != 0 || (last && !info.Mode().IsRegular()) {
			return "", ErrSkipped
		}
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", cmp.Or(err, ErrSkipped)
	}
	content, err := io.ReadAll(file)
	return string(content), err
}

// Git runs one Git command to its end, with lazy fetching off, and returns its output, or an error carrying Git's
// own message. GIT_NO_LAZY_FETCH keeps a partial clone from fetching (Git 2.45 and later; an older Git ignores it).
// GIT_CONFIG is dropped: it redirects only git config, which would then miss the clone's own configuration.
func Git(command *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	environment := slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_CONFIG=") })
	command.Env = append(environment, "GIT_NO_LAZY_FETCH=1")
	err := command.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = fmt.Sprintf("exit status %d", exit.ExitCode())
		}
		return "", fmt.Errorf("git %s: %s", command.Args[1], message)
	}
	if err != nil {
		return "", fmt.Errorf("git could not be started: %w", err)
	}
	return stdout.String(), nil
}
