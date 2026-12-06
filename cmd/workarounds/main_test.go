package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zh0platform/commons/internal/gittest"
	"github.com/zh0platform/commons/internal/repo"
)

// runIn runs the command with the working directory dir and returns its exit status and output.
func runIn(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	status := run(args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

// fixture is a repository holding every kind of tracked entry the command reads or skips.
func fixture(t *testing.T, outside string) string {
	t.Helper()
	top := gittest.New(t)
	for name, content := range map[string]string{
		"a.go":                     "package a\n\nimport \"time\"\n\n// workaround: the runner is slow; remove when it is replaced\nconst waitTimeout = time.Second\n\n// measured: 2s at most. choice: poller, a poll needs a period\nconst pollWait = time.Second\n",
		"b.go":                     "package a\n\nimport \"time\"\n\nconst stopWait = pollWait + time.Second // derived: x\n",
		"broken.go":                "package a\n\nconst = \n",
		"db/001_a.sql":             "-- squawk-ignore ban-drop-column -- the column is unused; remove when v2 ships\nALTER TABLE a DROP COLUMN b;\n",
		"db/002_b.sql":             "-- squawk-ignore-file\nSELECT 1;\n",
		"tab\tname.sh":             "# workaround: a; remove when b\n",
		"vendor/x.go":              "package x\n\nimport \"time\"\n\nconst a = time.Second\n",
		"pkg/testdata/y.ts":        "const RETRY_LIMIT = 5;\n",
		"gen.dart":                 "// GENERATED CODE - DO NOT MODIFY BY HAND\nconst limit = Duration(seconds: 1);\n",
		"blob.bin":                 "# workaround: a, remove when b\n\x00",
		"bench/load.ts":            "export const RETRY_LIMIT = 5;\n",
		"web/retry.ts":             "export const RETRY_LIMIT = 5;\n",
		"missing.go":               "package a\n",
		"linked.go":                gittest.LinkTo + filepath.Join(outside, "secret.go"),
		"TESTS.md":                 "# Tests\n\n```testmap\nfiles bench: bench/*.ts\n```\n",
		".github/workflows/ci.yml": "jobs:\n  a:\n    timeout-minutes: 5 # derived: two runs of 2m\n",
	} {
		gittest.Write(t, top, name, content)
	}
	gittest.Git(t, top, "add", ".")
	gittest.Git(t, top, "update-index", "--add", "--cacheinfo", "160000,4b825dc642cb6eb9a060e54bf8d69288fbee4904,sub")
	if err := os.Remove(filepath.Join(top, "missing.go")); err != nil {
		t.Fatal(err)
	}
	gittest.Write(t, top, "untracked.go", "package a\n\nimport \"time\"\n\nconst a = time.Second\n")
	return top
}

func TestCommandInARealRepository(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.go"), []byte("package s\n\n// workaround: secret, remove when b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	top := fixture(t, outside)
	want := strings.Join([]string{
		"Workarounds:",
		"a.go:5: workaround: the runner is slow; remove when it is replaced",
		"db/001_a.sql:1: squawk-ignore: the column is unused; remove when v2 ships",
		`"tab\tname.sh":1: workaround: a; remove when b`,
		"db/002_b.sql:1: squawk-ignore gives no reason in the one form <limit>; remove when <exit>; write it on the comment lines beside it, or after a second -- on its line",
		"",
		"Limits without a stated basis:",
		"web/retry.ts:1: RETRY_LIMIT has no basis; record its basis beside it (measured: ..., derived: ... or choice: <who>, <why>), or mark it workaround: <limit>; remove when <exit>",
		"",
		"Limits set as a margin on another:",
		"b.go:5: stopWait is pollWait plus or minus a number, a margin on a limit of the same package; use pollWait itself, or give stopWait a value and basis of its own, or mark it workaround: <limit>; remove when <exit>",
		"",
		"Files not read:",
		"broken.go:3: the file does not parse; fix it, so its comments and limits can be read",
		"missing.go: missing on disk: the check needs a full checkout",
		"",
		"workarounds: markers 2, squawk ignores 1, below the floor 0; findings 1",
		"limits without a stated basis: Go 0 of 3, Dart 0 of 0, TypeScript 1 of 1, workflow 0 of 1; limits 5",
		"choices 1",
		"files not read: missing 1, not parsing 1",
		"",
	}, "\n")
	status, out, errOut := runIn(t, filepath.Join(top, "db"))
	if status != repo.ExitFindings || out != want || errOut != "" {
		t.Errorf("run(fixture, from a subfolder) = %d, %q, %q\nwant 1 and\n%s", status, out, errOut, want)
	}

	status, out, _ = runIn(t, top, "-squawk-floor", "db/002_b.sql")
	if status != repo.ExitFindings || !strings.Contains(out, "\ndb/001_a.sql:1: squawk-ignore ban-drop-column (below the floor, not judged)\ndb/002_b.sql:1: squawk-ignore-file (below the floor, not judged)\n\nLimits") ||
		strings.Contains(out, "db/002_b.sql:1: squawk-ignore gives") || !strings.Contains(out, "squawk ignores 0, below the floor 2; findings 0\n") {
		t.Errorf("run(-squawk-floor db/002_b.sql) = %d, %q, want both ignores below the floor, not judged", status, out)
	}

	status, out, _ = runIn(t, top, "-limits-max", "4")
	if status != repo.ExitFindings || !strings.Contains(out, "\nLimits over the ceiling:\n-limits-max: 5 limits, more than 4; remove one no longer needed, or raise -limits-max in the same change") ||
		!strings.Contains(out, "; limits 5, at most 4\n") {
		t.Errorf("run(-limits-max 4) = %d, %q, want the ceiling's finding and the count against it", status, out)
	}
	if _, out, _ = runIn(t, top, "-limits-max", "5"); strings.Contains(out, "ceiling") || !strings.Contains(out, "; limits 5, at most 5\n") {
		t.Errorf("run(-limits-max 5) = %q, want no ceiling finding", out)
	}
	status, out, _ = runIn(t, top, "-choices-max", "0", "-limits-max", "5")
	if status != repo.ExitFindings || !strings.Contains(out, "\nLimits over the ceiling:\n-choices-max: 1 choices, more than 0; remove one no longer needed, or raise -choices-max in the same change") ||
		!strings.Contains(out, "; limits 5, at most 5\nchoices 1, at most 0\n") {
		t.Errorf("run(-choices-max 0) = %d, %q, want the choices ceiling's finding and the count against it", status, out)
	}
	if _, out, _ = runIn(t, top, "-choices-max", "1"); strings.Contains(out, "ceiling") || !strings.Contains(out, "\nchoices 1, at most 1\n") {
		t.Errorf("run(-choices-max 1) = %q, want no ceiling finding", out)
	}

	clean := gittest.New(t)
	gittest.Write(t, clean, "a.go", "package a\n\n// workaround: x; remove when y\nvar a = 1\n")
	gittest.Git(t, clean, "add", ".")
	if status, out, _ := runIn(t, clean); status != repo.ExitClean || out != "Workarounds:\na.go:3: workaround: x; remove when y\n\nworkarounds: markers 1, squawk ignores 0, below the floor 0; findings 0\n"+
		"limits without a stated basis: Go 0 of 0, Dart 0 of 0, TypeScript 0 of 0, workflow 0 of 0; limits 0\nchoices 0\nfiles not read: missing 0, not parsing 0\n" {
		t.Errorf("run(clean repository) = %d, %q, want 0, the marker and the counts", status, out)
	}
}

func TestCommandCouldNotRun(t *testing.T) {
	top := gittest.New(t)
	gittest.Write(t, top, "db/notes.sql", "SELECT 1;\n")
	gittest.Write(t, top, "db/003_c.sql", "SELECT 1;\n")
	gittest.Git(t, top, "add", ".")
	unreadable := gittest.New(t) // a tracked name too long for the file system, holding a line break
	gittest.Write(t, unreadable, "a.go", "package a\n")
	blob := strings.TrimSpace(gittest.Git(t, unreadable, "hash-object", "-w", "a.go"))
	gittest.Git(t, unreadable, "update-index", "--add", "--cacheinfo", "100644,"+blob+",a\n"+strings.Repeat("b", 300)+".go")
	for _, tc := range []struct {
		name, dir string
		args      []string
		want      string
	}{
		{"an argument it does not know", top, []string{"bogus"}, `workarounds: unknown argument "bogus": run workarounds [-squawk-floor <migration>] [-limits-max <count>] [-choices-max <count>] in the repository to check`},
		{"a flag it does not know", top, []string{"-x"}, "workarounds: flag provided but not defined: -x: run workarounds [-squawk-floor <migration>]"},
		{"a floor without its value", top, []string{"-squawk-floor"}, "workarounds: flag needs an argument: -squawk-floor: run workarounds [-squawk-floor <migration>]"},
		{"outside a work tree", filepath.Join(top, ".git"), nil, "workarounds: git rev-parse: fatal: this operation must be run in a work tree"},
		{"an untracked floor", top, []string{"-squawk-floor", "db/004_d.sql"}, `workarounds: -squawk-floor db/004_d.sql is not a tracked .sql file: name the newest frozen migration`},
		{"a floor without a number", top, []string{"-squawk-floor", "db/notes.sql"}, "workarounds: -squawk-floor db/notes.sql has no leading number"},
		{"a ceiling that is no count", top, []string{"-limits-max", "-1"}, `workarounds: invalid value "-1" for flag -limits-max: give the number of limits the repository has`},
		{"a choices ceiling that is no count", top, []string{"-choices-max", "x"}, `workarounds: invalid value "x" for flag -choices-max: give the number of choices the repository has`},
		{"a tracked file that cannot be read", unreadable, nil, "workarounds: a tracked file cannot be read: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, out, errOut := runIn(t, tc.dir, tc.args...)
			if status != repo.ExitCouldNotRun || out != "" || !strings.HasPrefix(errOut, tc.want) || strings.Count(errOut, "\n") != 1 {
				t.Errorf("run(%s) = %d, %q, %q, want 2 and one line starting %q", tc.name, status, out, errOut, tc.want)
			}
		})
	}
}

// A test map Git holds as a link places no file, whatever the disk holds at its path (G-16).
func TestAMapIndexedAsALinkPlacesNoFile(t *testing.T) {
	top := gittest.New(t)
	gittest.Write(t, top, "bench/load.ts", "export const RETRY_LIMIT = 5;\n")
	gittest.Write(t, top, "TESTS.md", gittest.LinkTo+"elsewhere.md")
	gittest.Git(t, top, "add", ".")
	if err := os.Remove(filepath.Join(top, "TESTS.md")); err != nil {
		t.Fatal(err)
	}
	gittest.Write(t, top, "TESTS.md", "# Tests\n\n```testmap\nfiles bench: bench/*.ts\n```\n")
	if _, out, _ := runIn(t, top); !strings.Contains(out, "bench/load.ts:1: RETRY_LIMIT has no basis") {
		t.Errorf("run(map indexed as a link) = %q, want bench/load.ts judged", out)
	}
}
