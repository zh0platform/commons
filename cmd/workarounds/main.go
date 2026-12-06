// Command workarounds lists a repository's workaround markers and squawk ignores, and fails on a marker that is not
// in the one form `workaround: <limit>; remove when <exit>` and on a limit (a Go duration or limit constant, a Dart
// Duration constant, a TypeScript limit constant, a workflow's timeout-minutes) without a `measured:` or `derived:`
// note or a marker. The forms and each reader's rule are in docs/workarounds.md.
//
// It changes nothing, reads only tracked regular files inside the repository it runs in (no link, no submodule), and
// starts only git. It uses the standard library and the module's shared packages alone (internal/repo: the Git calls,
// the plain read and the exit statuses; internal/format: the Markdown fence rule and the test map's declaration
// block), so any repository can run it with go run.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zh0platform/commons/internal/format"
	"github.com/zh0platform/commons/internal/repo"
)

const usage = "run workarounds [-squawk-floor <migration>] [-limits-max <count>] [-choices-max <count>] in the repository to check"

var generatedLine = regexp.MustCompile(`^(Code generated .* DO NOT EDIT\.|GENERATED CODE - DO NOT MODIFY BY HAND)$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run checks the repository holding the working directory and writes the report on standard output, or one line on
// standard error saying why it could not run.
func run(args []string, stdout, stderr io.Writer) int {
	found, err := check(args)
	if err != nil {
		reason := strings.ReplaceAll(err.Error(), "\n", " ")    // a path or Git's message may break the one line
		_, _ = fmt.Fprintf(stderr, "workarounds: %s\n", reason) // nowhere left to report a lost line
		return repo.ExitCouldNotRun
	}
	_, _ = io.WriteString(stdout, found.String()) // nowhere left to report a lost line
	if len(found.problems) > 0 {
		return repo.ExitFindings
	}
	return repo.ExitClean
}

// check reads every tracked file of the repository holding the working directory with the reader its name calls for.
func check(args []string) (*report, error) {
	flags := flag.NewFlagSet("workarounds", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var floor *string
	flags.Func("squawk-floor", "the newest frozen migration", func(value string) error {
		floor = &value
		return nil
	})
	limitsMax, choicesMax := countFlag(flags, "limits"), countFlag(flags, "choices")
	if err := flags.Parse(args); err != nil {
		return nil, fmt.Errorf("%w: %s", err, usage)
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("unknown argument %q: %s", flags.Arg(0), usage)
	}
	top, root, err := repo.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }() // a folder opened only for reading has nothing to flush
	entries, err := repo.Entries(top)
	if err != nil {
		return nil, err
	}
	var below map[string]bool
	if floor != nil {
		tracked := make([]string, 0, len(entries))
		for _, entry := range entries {
			tracked = append(tracked, entry.Path)
		}
		if below, err = belowFloor(*floor, tracked); err != nil {
			return nil, err
		}
	}
	var fileLines []format.FileLine
	if slices.ContainsFunc(entries, func(entry repo.Entry) bool { return entry.Path == "TESTS.md" && !linked(entry) }) {
		fileLines = declaredFiles(root)
	}
	found := &report{limits: map[kind]int{}, limitsMax: *limitsMax, choicesMax: *choicesMax}
	for _, entry := range entries {
		if linked(entry) || ownedElsewhere(entry.Path) {
			continue
		}
		read, err := readEntry(root, entry.Path, below[entry.Path], fileLines)
		if err != nil {
			return nil, err
		}
		found.add(entry.Path, read)
	}
	found.resolveMargins()
	found.checkCeilings()
	found.sort()
	return found, nil
}

// countFlag defines the flag `-<counted>-max`, the most of the counted things the repository may have, and returns
// where its value is kept: nil until it is given.
func countFlag(flags *flag.FlagSet, counted string) **int {
	var ceiling *int
	flags.Func(counted+"-max", "the most "+counted+" the repository may have", func(value string) error {
		count, err := strconv.Atoi(value)
		if err != nil || count < 0 {
			return errors.New("give the number of " + counted + " the repository has")
		}
		ceiling = &count
		return nil
	})
	return &ceiling
}

// ownedElsewhere reports whether a path lies under a `vendor` or `testdata` folder: not the repository's own settings.
func ownedElsewhere(name string) bool {
	folders := strings.Split(path.Dir(name), "/")
	return slices.Contains(folders, "vendor") || slices.Contains(folders, "testdata")
}

// readEntry reads one tracked file: nothing from a link, a binary or a generated file; a finding when it is missing on
// disk; the squawk ignores of a migration below the floor, not judged; else what its reader finds.
func readEntry(root *os.Root, name string, frozen bool, fileLines []format.FileLine) (reading, error) {
	text, err := repo.ReadText(root, name)
	switch {
	case errors.Is(err, repo.ErrSkipped), errors.Is(err, repo.ErrBinary):
		return reading{}, nil
	case errors.Is(err, fs.ErrNotExist):
		return reading{problems: []problem{{0, missingKind, "missing on disk: the check needs a full checkout"}}}, nil
	case err != nil:
		return reading{}, fmt.Errorf("a tracked file cannot be read: %w", err)
	}
	switch {
	case frozen:
		return reading{frozen: squawkDirectives(text)}, nil
	case path.Ext(name) == ".go":
		return goMarkers(text), nil
	case generated(text, path.Ext(name) == ".sql"):
		return reading{}, nil
	}
	return textMarkers(name, text, fileLines), nil
}

// generated reports whether a file that is not Go says it is generated in one of its leading comment lines.
func generated(text string, sql bool) bool {
	for _, line := range format.Lines(text) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		comment, _, isComment := commentText(trimmed, sql)
		if !isComment {
			return false
		}
		if generatedLine.MatchString(strings.TrimSpace(comment)) {
			return true
		}
	}
	return false
}

// linked reports whether Git holds the entry as a link or a submodule, which are never read, whatever the disk holds.
func linked(entry repo.Entry) bool {
	return entry.Mode == "120000" || entry.Mode == "160000"
}

// declaredFiles returns the `files` lines of the tracked test map's declaration block, which place TypeScript test
// files. An unreadable map, or one without a closed block before its first heading, declares none; lines that do not
// read are left out. test-map reports both.
func declaredFiles(root *os.Root) []format.FileLine {
	text, err := repo.ReadText(root, "TESTS.md")
	if err != nil {
		return nil
	}
	blocks := format.ReadMarkdown(text).LeadingFences("testmap")
	if len(blocks) == 0 || !blocks[0].Closed {
		return nil
	}
	declaration, _ := format.ParseDeclaration(blocks[0].Body)
	return declaration.FileLines
}
