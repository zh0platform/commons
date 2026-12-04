package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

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

// runGit runs one Git command to its end and returns its output, or an error carrying Git's own message.
func runGit(command *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("git %s: %s", command.Args[1], strings.TrimSpace(stderr.String()))
	}
	if err != nil {
		return "", fmt.Errorf("git could not be started: %w", err)
	}
	return stdout.String(), nil
}
