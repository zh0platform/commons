package pqtls

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Check fails t once, listing every departure from Go's post-quantum TLS defaults in the files Git tracks under root,
// the folder that holds the module's go.mod (a repository's top for a module there). Each finding is one line,
// path:line: rule, or path: rule for the whole file, paths relative to root; no file content is printed.
//
// The files are those in Git's index under root, read from the work tree, except any under a testdata folder and
// Markdown (.md). A Go file is judged by its //go:debug directives and its syntax; any other file by its bytes. The
// rules:
//
//   - the name tlsmlkem, the setting that turns X25519MLKEM768 off, in a file or a directive (tlsmlkem=1 and a guard
//     script naming it are reported too: the name is not to appear);
//   - default=go1.N with N below 24, in a file or a directive, and a go.mod or go.work whose go line is before 1.24,
//     unreadable or missing: such GODEBUG defaults turn it off (tlsmlkem, Changed: 24, Go's
//     internal/godebugs/table.go);
//   - any identifier CurvePreferences, tests included;
//   - a tls.Config composite literal without MinVersion, tests included;
//   - outside _test.go files, MinVersion set other than to tls.VersionTLS12 or tls.VersionTLS13, and MaxVersion set
//     other than to tls.VersionTLS13, by a key or a plain assignment (a compound assignment, ++ and -- count as set
//     otherwise);
//   - a Go file that does not parse; root's go.mod not tracked; a tracked path that is a link or is missing from the
//     work tree; a tracked file that cannot be read.
//
// Not reported: tlsmlkem in a Go string or comment (Go code that sets GODEBUG is not looked for), tlssecpmlkem,
// tlsdemote256ecc, tlskex, tlsauth and fips140, none of which turns X25519MLKEM768 off. A tracked folder (a submodule)
// is skipped. The syntax rules use names, not types, so they miss new(tls.Config), var c tls.Config, a type alias, a
// literal whose type is elided, a config a library builds, a range clause that sets a version, and a local name that
// shadows the import; and they report a product's own field named CurvePreferences, MinVersion or MaxVersion, and a
// tls.Config literal whose floor is assigned on a later line. A //go:debug directive in a library package or a nested
// module, which cannot change a program, is reported anyway. A go.work above root is out of reach.
//
// Check needs git 2.31 or later and a full, stable work tree (a sparse checkout reports its missing files). Git lists
// the files, so the test cache does not see a newly tracked file: run the test with -count=1. Each file is read whole,
// so memory follows the largest tracked file.
func Check(t testing.TB, root string) {
	t.Helper()
	found, err := findings(root)
	if err != nil {
		t.Fatalf("pqtls: the check could not run under %s: %v", root, err)
	}
	if len(found) > 0 {
		t.Fatalf("%s", report(root, found))
	}
}

// findings judges every tracked file under root; the error says why the files could not be listed.
func findings(root string) ([]finding, error) {
	if root == "" {
		return nil, errors.New("no root given")
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = files.Close() }()
	names, err := tracked(root)
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		return slices.Contains(strings.Split(name, "/"), "testdata") || strings.EqualFold(path.Ext(name), ".md")
	})
	var found []finding
	if !slices.Contains(names, "go.mod") {
		found = append(found, finding{path: "go.mod", rule: ruleUntracked, version: -1})
	}
	for _, name := range names {
		whole := func(r rule) { found = append(found, finding{path: name, rule: r, version: -1}) }
		info, err := files.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			whole(ruleMissing)
		case err != nil:
			whole(ruleUnreadable)
		case info.Mode()&fs.ModeSymlink != 0:
			whole(ruleLink)
		case info.IsDir(): // a submodule
		default:
			content, err := files.ReadFile(name)
			if err != nil {
				whole(ruleUnreadable)
				continue
			}
			found = append(found, judge(name, content)...)
		}
	}
	slices.SortFunc(found, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line), cmp.Compare(a.rule, b.rule))
	})
	return found, nil
}

// tracked lists the paths in Git's index under root, relative to it; a path in conflict is listed once.
func tracked(root string) ([]string, error) {
	command := exec.Command("git", "ls-files", "-z", "--deduplicate")
	command.Dir = root
	command.Env = gitEnvironment()
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		if message := strings.Join(strings.Fields(stderr.String()), " "); message != "" {
			return nil, fmt.Errorf("git ls-files: %s", message)
		}
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	if stdout.Len() == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(stdout.String(), "\x00"), "\x00"), nil
}

// gitEnvironment is the test's environment without the variables that point Git at another repository or index, so
// Git reads the one that holds its working folder.
func gitEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_CONFIG"}, name)
	})
}

// report is Check's failure message: a heading, then one finding a line.
func report(root string, found []finding) string {
	noun := "departures"
	if len(found) == 1 {
		noun = "departure"
	}
	lines := []string{fmt.Sprintf("pqtls: %d %s from Go's post-quantum TLS defaults under %s:", len(found), noun, root)}
	for _, f := range found {
		where := f.path
		if strings.ContainsFunc(where, unicode.IsControl) {
			where = strconv.Quote(where)
		}
		if f.line > 0 {
			where += ":" + strconv.Itoa(f.line)
		}
		text := ruleTexts[f.rule]
		switch {
		case f.version < 0:
		case f.rule == ruleGoLine:
			text = fmt.Sprintf("go 1.%d: %s", f.version, text)
		case f.rule == ruleDefault:
			text = fmt.Sprintf("default=go1.%d: %s", f.version, text)
		}
		lines = append(lines, "  "+where+": "+text)
	}
	return strings.Join(lines, "\n")
}
