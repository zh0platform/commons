package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// go test's own lines decide the counts: a package's ok or FAIL line and each failing test, subtests included; the
// bare FAIL that ends a failed run and a test's log lines count for nothing.
func TestCountsReadGoTestsOwnLines(t *testing.T) {
	log := "ok  \tgithub.com/x/a\t1.2s\n" +
		"?   \tgithub.com/x/b\t[no test files]\n" +
		"--- FAIL: TestC (0.01s)\n" +
		"    --- FAIL: TestC/case (0.00s)\n" +
		"        c_test.go:9: ok is not FAIL\n" +
		"FAIL\n" +
		"FAIL\tgithub.com/x/c\t0.3s\n" +
		"ok  \tgithub.com/x/d\t(cached)\n"
	got := countOf(strings.NewReader(log))
	if want := (counts{passed: 2, failed: 1, failingTests: 2}); got != want {
		t.Errorf("countOf = %+v, want %+v", got, want)
	}
}

// Only exit status 0, with packages tested, none failed and every tree clean (a workspace module's too) and unchanged
// until the end, is a pass; anything else says why it is not.
func TestVerdictIsPassOnlyForACleanGreenRun(t *testing.T) {
	green := counts{passed: 3}
	for name, c := range map[string]struct {
		status  int
		counts  counts
		dirty   []string
		changed bool
		want    string
	}{
		"green and clean":        {0, green, nil, false, "pass"},
		"non-zero exit":          {2, green, nil, false, "fail: exit status 2"},
		"dirty tree":             {0, green, []string{" M a.go"}, false, "not a pass: the tree was dirty"},
		"changed during the run": {0, green, nil, true, "not a pass: the tree changed during the run"},
		"failures under exit 0":  {0, counts{passed: 3, failed: 1}, nil, false, "fail: go test counted failures"},
		"nothing tested":         {0, counts{}, nil, false, "fail: no go test package ran"},
		"failed and dirty, both": {1, green, []string{"?? b.go"}, false, "fail: exit status 1; not a pass: the tree was dirty"},
	} {
		r := record{status: c.status, counts: c.counts, trees: []tree{{}, {dirty: c.dirty}}, changed: c.changed}
		if got := r.verdict(); got != c.want {
			t.Errorf("%s: verdict = %q, want %q", name, got, c.want)
		}
	}
}

// The verdict qa-linux prints after writing the record is the record's own: the counts write reads from the log stay
// on the record it was called on.
func TestWrittenVerdictIsTheRecordsOwn(t *testing.T) {
	dir := t.TempDir()
	r := record{log: filepath.Join(dir, "run.log"), trees: []tree{{commit: "abc"}}}
	if err := os.WriteFile(r.log, []byte("ok  \tgithub.com/x/a\t1.2s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "run.txt")
	if err := r.write(path); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "result: " + r.verdict() + "\n"; !strings.HasSuffix(string(written), want) || r.verdict() != "pass" {
		t.Errorf("write(%s) then verdict() = %q, want pass, the record's own; the record:\n%s", path, r.verdict(), written)
	}
}
