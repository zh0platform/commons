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
)

// Check fails t once, listing every departure from Go's post-quantum TLS defaults in the files Git tracks under root,
// the folder that holds the module's go.mod: one line each, path:line: rule, paths relative to root.
//
// It reads the files in Git's index under root, from the work tree, but testdata folders and Markdown, and reports:
//
//   - tlsmlkem, anywhere in a file (Go strings and comments included) but a _test.go file, where only a //go:debug
//     directive counts;
//   - default=go1.N with N below 24, in a file or a directive, and a go.mod or go.work whose go line is before 1.24 or
//     missing;
//   - CurvePreferences, and a tls.Config literal without MinVersion, tests included;
//   - outside _test.go files, MinVersion set other than to tls.VersionTLS12 or tls.VersionTLS13, and MaxVersion other
//     than to tls.VersionTLS13, by a key or a plain assignment;
//   - a Go file that does not parse; an untracked go.mod; a tracked link, missing file or unreadable file.
//
// Misses: Go code that sets GODEBUG without the whole name, such as to old defaults or a name built from parts;
// new(tls.Config), var c tls.Config, a dot import of crypto/tls, a type alias, an elided literal type, a config a
// library builds; ++, -- or a range clause on a version; a local name that shadows the import; a submodule's files; a
// go.work above root; with GIT_DIR or GIT_INDEX_FILE set (as in a hook), Git lists that repository instead.
//
// Over-reports: tlsmlkem=1, and a script, a Go comment or a Go string outside tests naming tlsmlkem; a product's own
// field named CurvePreferences, MinVersion or MaxVersion; a literal whose floor is assigned on a later line; a
// //go:debug directive in a library package or a nested module.
//
// It needs git 2.31 or later and a full work tree. Run it with -count=1: the test cache does not see a newly tracked
// file.
func Check(t testing.TB, root string) {
	t.Helper()
	if message := failure(root); message != "" {
		t.Fatal(message)
	}
}

// failure is Check's message, or "" when root keeps the defaults.
func failure(root string) string {
	found, err := findings(root)
	if err != nil {
		return fmt.Sprintf("pqtls: the check could not run under %s: %v", root, err)
	}
	if len(found) == 0 {
		return ""
	}
	lines := []string{fmt.Sprintf("pqtls: departures from Go's post-quantum TLS defaults under %s (%d):", root, len(found))}
	for _, f := range found {
		where := f.path
		if f.line > 0 {
			where += ":" + strconv.Itoa(f.line)
		}
		lines = append(lines, "  "+where+": "+string(f.rule))
	}
	return strings.Join(lines, "\n")
}

// findings judges every tracked file under root, sorted and each once; the error says why the files could not be
// listed.
func findings(root string) ([]finding, error) {
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = files.Close() }()
	command := exec.Command("git", "ls-files", "-z", "--deduplicate")
	command.Dir = root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	names := slices.DeleteFunc(strings.Split(string(out), "\x00"), func(name string) bool {
		return name == "" || slices.Contains(strings.Split(name, "/"), "testdata") || strings.EqualFold(path.Ext(name), ".md")
	})
	var found []finding
	if !slices.Contains(names, "go.mod") {
		found = append(found, finding{"go.mod", 0, ruleUntracked})
	}
	for _, name := range names {
		info, err := files.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			found = append(found, finding{name, 0, ruleMissing})
		case err != nil:
			found = append(found, finding{name, 0, ruleUnreadable})
		case info.Mode()&fs.ModeSymlink != 0:
			found = append(found, finding{name, 0, ruleLink})
		case info.IsDir(): // a submodule
		default:
			content, err := files.ReadFile(name)
			if err != nil {
				found = append(found, finding{name, 0, ruleUnreadable})
				continue
			}
			found = append(found, judge(name, content)...)
		}
	}
	slices.SortFunc(found, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line), strings.Compare(string(a.rule), string(b.rule)))
	})
	return slices.Compact(found), nil
}
