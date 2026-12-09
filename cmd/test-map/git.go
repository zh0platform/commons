package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
)

// maxLinkHops bounds the links followed to one base file. derived: Linux's MAXSYMLINKS, the bound a checkout of the
// tree meets.
const maxLinkHops = 40

// partialCloneKey matches the configuration names (Git lowers section and key) that make a clone partial: a promisor
// remote, a remote's filter, or the partial-clone extension.
var partialCloneKey = regexp.MustCompile(`^(remote\..+\.(promisor|partialclonefilter)|extensions\.partialclone)$`)

// repositoryTop asks Git for the top of the work tree that holds dir.
func repositoryTop(dir string) (string, error) {
	command := exec.Command("git", "rev-parse", "--show-toplevel")
	command.Dir = dir
	out, err := runGit(command)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// trackedFiles lists the files Git tracks, as paths from the top; a path in conflict is listed once.
func trackedFiles(top string) ([]string, error) {
	command := exec.Command("git", "ls-files", "-z", "--deduplicate")
	command.Dir = top
	out, err := runGit(command)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// baseCommit resolves the ref a caller passes to the commit it names; only that commit's id reaches later commands.
func baseCommit(top, ref string) (string, error) {
	command := exec.Command("git", "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	command.Dir = top
	out, err := runGit(command)
	if err != nil {
		return "", fmt.Errorf("-base %q does not name a commit in this clone (fetch it, or pass a commit): %w", ref, err)
	}
	return strings.TrimSpace(out), nil
}

// readsWithoutFetching refuses a partial clone under a Git before 2.45, which lacks --no-lazy-fetch and would fetch
// the base's missing objects.
func readsWithoutFetching(top string) error {
	partial, err := partialClone(top)
	if err != nil || !partial {
		return err
	}
	probe := exec.Command("git", "--no-lazy-fetch", "version")
	if _, err := runGit(probe); err != nil {
		return errors.New("this is a partial clone: -base needs Git 2.45 or later, which reads without fetching")
	}
	return nil
}

// partialClone reports whether the clone at top has a promisor remote, a remote's filter or the partial-clone
// extension in any configuration Git reads there.
func partialClone(top string) (bool, error) {
	command := exec.Command("git", "config", "--list", "--name-only", "-z")
	command.Dir = top
	out, err := runGit(command)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(strings.Split(out, "\x00"), partialCloneKey.MatchString), nil
}

// baseFile returns the text at name in the commit's tree, following links while they stay inside the tree, or ""
// when the tree has no such path.
func baseFile(top, commit, name string) (string, error) {
	linked := false
	for range maxLinkHops + 1 {
		command := exec.Command("git", "ls-tree", "-z", "--end-of-options", commit, "--", name)
		command.Dir = top
		out, err := runGit(command)
		if err != nil {
			return "", err
		}
		mode, object := treeEntry(out, name)
		switch {
		case mode == "" && linked:
			return "", fmt.Errorf("a link leads to %s, which the tree does not hold", name)
		case mode == "":
			return "", nil
		case mode == "100644" || mode == "100755":
			return blob(top, object)
		case mode != "120000":
			return "", fmt.Errorf("%s is a folder or a submodule, not a file", name)
		}
		target, err := blob(top, object)
		if err != nil {
			return "", err
		}
		if !plainLink(target) {
			return "", fmt.Errorf("%s links to %q, which is not a plain path inside the tree: write the link without .. after a folder name, ending in the file's name", name, target)
		}
		next := path.Join(path.Dir(name), target)
		if path.IsAbs(target) || next == ".." || strings.HasPrefix(next, "../") {
			return "", fmt.Errorf("%s links to %s, outside the tree", name, target)
		}
		name, linked = next, true
	}
	return "", fmt.Errorf("%s: more than %d links in a row", name, maxLinkHops)
}

// plainLink reports whether a link target can be resolved by joining it to the link's folder: a checkout passes
// through every folder a target names, so a .. after a folder name, which a join cancels without looking, or a last
// part that is no name (a closing slash, . or ..), which a file cannot have, would read another file than a checkout
// does. Leading .. climb folders the tree lookup already found.
func plainLink(target string) bool {
	if last := path.Base("/" + target); target == "" || strings.HasSuffix(target, "/") || last == "." || last == ".." {
		return false
	}
	named := false
	for part := range strings.SplitSeq(target, "/") {
		switch part {
		case "", ".":
		case "..":
			if named {
				return false
			}
		default:
			named = true
		}
	}
	return true
}

// treeEntry finds name among ls-tree -z records ("<mode> <type> <object>\t<path>") and returns its mode and object.
func treeEntry(out, name string) (string, string) {
	for record := range strings.SplitSeq(out, "\x00") {
		meta, entryPath, _ := strings.Cut(record, "\t")
		if fields := strings.Fields(meta); entryPath == name && len(fields) == 3 {
			return fields[0], fields[2]
		}
	}
	return "", ""
}

func blob(top, object string) (string, error) {
	command := exec.Command("git", "cat-file", "blob", "--end-of-options", object)
	command.Dir = top
	return runGit(command)
}

// runGit runs one Git command to its end, with lazy fetching off, and returns its output, or an error carrying Git's
// own message. GIT_NO_LAZY_FETCH keeps a partial clone from fetching (Git 2.45 and later; an older Git ignores it).
// GIT_CONFIG is dropped: it redirects only git config, which would then miss the clone's own configuration.
func runGit(command *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	environment := slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_CONFIG=") })
	command.Env = append(environment, "GIT_NO_LAZY_FETCH=1")
	err := command.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		message := strings.Join(strings.Fields(stderr.String()), " ")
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
