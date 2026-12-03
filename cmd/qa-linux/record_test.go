package main

import (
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

// Only exit status 0, with packages tested, none failed and every tree clean (a workspace module's too), is a pass;
// anything else says why it is not.
func TestVerdictIsPassOnlyForACleanGreenRun(t *testing.T) {
	green := counts{passed: 3}
	for name, c := range map[string]struct {
		status int
		counts counts
		dirty  []string
		want   string
	}{
		"green and clean":        {0, green, nil, "pass"},
		"non-zero exit":          {2, green, nil, "fail: exit status 2"},
		"dirty tree":             {0, green, []string{" M a.go"}, "not a pass: the tree was dirty"},
		"failures under exit 0":  {0, counts{passed: 3, failed: 1}, nil, "fail: go test counted failures"},
		"nothing tested":         {0, counts{}, nil, "fail: no go test package ran"},
		"failed and dirty, both": {1, green, []string{"?? b.go"}, "fail: exit status 1; not a pass: the tree was dirty"},
	} {
		r := record{status: c.status, counts: c.counts, trees: []tree{{}, {dirty: c.dirty}}}
		if got := r.verdict(); got != c.want {
			t.Errorf("%s: verdict = %q, want %q", name, got, c.want)
		}
	}
}
