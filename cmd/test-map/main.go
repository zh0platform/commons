// Command test-map checks a repository's test map, TESTS.md at its top, against the tests the repository holds: every
// test and test file has its row, every row's test exists at the level its build constraint or files line gives, and
// every built feature and README guarantee is covered. The format is in docs/test-map.md.
//
// It changes nothing, reads only inside the repository it runs in, and starts only git. It uses the standard
// library alone, so any repository can run it with go run.
package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Exit statuses. workaround: `go run` reports any non-zero status as 1 and prints "exit status 2", so a caller
// through go run sees only 0 or non-zero; remove when a consumer needs the difference and builds the binary instead.
const (
	exitMatches     = 0
	exitFindings    = 1
	exitCouldNotRun = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run checks the repository holding the working directory and writes the report: the findings, then the missing
// rows ready to paste, then a count; or why it could not run.
func run(args []string, stdout, stderr io.Writer) int {
	report, status := checkReport(args)
	out := stdout
	if status == exitCouldNotRun {
		out = stderr
	}
	_, _ = io.WriteString(out, report) // nowhere left to report a lost line
	return status
}

func checkReport(args []string) (string, int) {
	if len(args) > 0 {
		return fmt.Sprintf("test-map: unknown argument %q: run test-map without arguments in the repository to check\n", args[0]), exitCouldNotRun
	}
	findings, rows, err := checkWorkingRepository()
	if err != nil {
		return fmt.Sprintf("test-map: %v\n", err), exitCouldNotRun
	}
	if len(findings) == 0 {
		return fmt.Sprintf("TESTS.md matches the repository: %d rows\n", rows), exitMatches
	}
	var report, missing strings.Builder
	for _, f := range findings {
		report.WriteString(f.String() + "\n")
		if f.row != "" {
			missing.WriteString(f.row + "\n")
		}
	}
	if missing.Len() > 0 {
		report.WriteString("\nMissing rows, ready to paste into the Tests table:\n" + missing.String())
	}
	report.WriteString("\nfindings: " + strconv.Itoa(len(findings)) + "\n")
	return report.String(), exitFindings
}

// checkWorkingRepository finds the top of the repository holding the working directory and checks its map there.
func checkWorkingRepository() ([]finding, int, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, 0, fmt.Errorf("the working directory cannot be read: %w", err)
	}
	top, err := repositoryTop(dir)
	if err != nil {
		return nil, 0, err
	}
	tracked, err := trackedFiles(top)
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return nil, 0, fmt.Errorf("the repository's top cannot be opened: %w", err)
	}
	findings, rows := check(root, tracked)
	_ = root.Close() // a folder opened only for reading has nothing to flush
	return findings, rows, nil
}
