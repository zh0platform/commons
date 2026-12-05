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
	if len(args) > 0 && args[0] == "report" {
		return overlapReport(args[1:])
	}
	if len(args) > 0 {
		return fmt.Sprintf("test-map: unknown argument %q: run test-map, or test-map report [-base <ref>], in the repository to check\n", args[0]), exitCouldNotRun
	}
	_, root, tracked, err := openWorkingRepository()
	if err != nil {
		return fmt.Sprintf("test-map: %v\n", err), exitCouldNotRun
	}
	defer func() { _ = root.Close() }() // a folder opened only for reading has nothing to flush
	findings, rows := check(root, tracked)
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

// overlapReport prints the report of `test-map report [-base <ref>]`: it exits 0 whatever it finds, and 2 when it
// cannot start.
func overlapReport(args []string) (string, int) {
	hasBase := len(args) == 2 && args[0] == "-base"
	if len(args) > 0 && !hasBase {
		unknown := args[0]
		if unknown == "-base" && len(args) > 2 {
			unknown = args[2]
		}
		return fmt.Sprintf("test-map: unknown argument %q: run test-map report [-base <ref>]\n", unknown), exitCouldNotRun
	}
	couldNotRun := func(err error) (string, int) { return fmt.Sprintf("test-map: %v\n", err), exitCouldNotRun }
	top, root, tracked, err := openWorkingRepository()
	if err != nil {
		return couldNotRun(err)
	}
	c, stop := compare(root, tracked)
	_ = root.Close() // a folder opened only for reading has nothing to flush
	if c == nil {
		return couldNotRun(fmt.Errorf("the check stops before its comparison, so there is no report:\n%s", printedFindings(sortFindings(stop), "")))
	}
	if c.specProblem != nil {
		return couldNotRun(fmt.Errorf("the specification cannot be read: %s", c.specProblem))
	}
	var base *baseTree
	if hasBase {
		if base, err = readBase(top, args[1]); err != nil {
			return couldNotRun(err)
		}
	}
	return formatReport(c.tree(), len(c.findings), base), exitMatches
}

// readBase reads the map and the specification of the commit ref names, from Git alone.
func readBase(top, ref string) (*baseTree, error) {
	if err := readsWithoutFetching(top); err != nil {
		return nil, err
	}
	commit, err := baseCommit(top, ref)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, name := range append([]string{mapFile}, specFiles...) {
		text, err := baseFile(top, commit, name)
		if err != nil {
			return nil, fmt.Errorf("-base %q: %w", ref, err)
		}
		texts = append(texts, text)
	}
	base, findings := writtenTree(texts[0], texts[1:]...)
	if len(findings) > 0 {
		return nil, fmt.Errorf("the base map does not read as the format:\n%s", printedFindings(sortFindings(findings), ref+":"))
	}
	return &baseTree{tree: base, ref: ref, commit: commit}, nil
}

func printedFindings(findings []finding, prefix string) string {
	var lines []string
	for _, f := range findings {
		lines = append(lines, prefix+f.String())
	}
	return strings.Join(lines, "\n")
}

// openWorkingRepository finds the top of the repository holding the working directory, lists its tracked files and
// opens a root there, which the caller closes.
func openWorkingRepository() (top string, root *os.Root, tracked []string, err error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", nil, nil, fmt.Errorf("the working directory cannot be read: %w", err)
	}
	if top, err = repositoryTop(dir); err != nil {
		return "", nil, nil, err
	}
	if tracked, err = trackedFiles(top); err != nil {
		return "", nil, nil, err
	}
	if root, err = os.OpenRoot(top); err != nil {
		return "", nil, nil, fmt.Errorf("the repository's top cannot be opened: %w", err)
	}
	return top, root, tracked, nil
}
