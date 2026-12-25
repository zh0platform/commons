package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// tree is a tested snapshot of one checkout: its folder, head commit and, for each path that differs from it, its status
// and content.
type tree struct {
	dir    string
	commit string
	dirty  []string // "<status> <path> <blob or deleted>"
}

// snapshot reads a checkout's working tree as qa is about to test it; ignored files are not part of it.
func snapshot(dir string) (tree, error) {
	commit, err := output("git", "-C", dir, "rev-parse", "HEAD")
	if err != nil {
		return tree{}, err
	}
	status, err := output("git", "-C", dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return tree{}, err
	}
	t := tree{dir: dir, commit: commit}
	for entry := range strings.SplitSeq(status, "\x00") {
		if len(entry) < 4 {
			continue
		}
		content := "deleted"
		if _, err := os.Lstat(filepath.Join(dir, entry[3:])); err == nil {
			if content, err = output("git", "-C", dir, "hash-object", "--", entry[3:]); err != nil {
				return tree{}, err
			}
		}
		t.dirty = append(t.dirty, entry+" "+content)
	}
	return t, nil
}

// counts are go test's own: packages that passed and failed, and failing tests, subtests included.
type counts struct{ passed, failed, failingTests int }

var (
	packagePassed = regexp.MustCompile(`^ok\s+\S`)
	packageFailed = regexp.MustCompile(`^FAIL\s+\S`)
	testFailed    = regexp.MustCompile(`^\s*--- FAIL: `)
)

// countOf counts go test's result lines in a run's output.
func countOf(log io.Reader) counts {
	var c counts
	lines := bufio.NewScanner(log)
	lines.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for lines.Scan() {
		switch line := lines.Text(); {
		case packagePassed.MatchString(line):
			c.passed++
		case packageFailed.MatchString(line):
			c.failed++
		case testFailed.MatchString(line):
			c.failingTests++
		}
	}
	return c
}

// record is one run of qa in the container.
type record struct {
	trees          []tree // the repository's, then each other module of the Go workspace
	changed        bool   // a tree's commit or dirty paths differed after qa from before it
	command        string
	image, imageID string
	goVersion      string
	limits         limits
	started        time.Time
	duration       time.Duration
	status         int
	counts         counts
	log            string
}

// verdict is "pass" only for exit status 0 with packages tested, none failed, on a clean tree that stayed as it was;
// otherwise each reason it is not.
func (r record) verdict() string {
	var reasons []string
	switch {
	case r.status != 0:
		reasons = append(reasons, fmt.Sprintf("fail: exit status %d", r.status))
	case r.counts.failed > 0 || r.counts.failingTests > 0:
		reasons = append(reasons, "fail: go test counted failures")
	case r.counts.passed == 0:
		reasons = append(reasons, "fail: no go test package ran")
	}
	for _, t := range r.trees {
		if len(t.dirty) > 0 {
			reasons = append(reasons, "not a pass: the tree was dirty")
			break
		}
	}
	if r.changed {
		reasons = append(reasons, "not a pass: the tree changed during the run")
	}
	if len(reasons) == 0 {
		return "pass"
	}
	return strings.Join(reasons, "; ")
}

// write counts the log into r, then writes the record to path.
func (r *record) write(path string) error {
	log, err := os.ReadFile(r.log)
	if err != nil {
		return err
	}
	r.counts = countOf(strings.NewReader(string(log)))
	sum := sha256.Sum256(log)
	var b strings.Builder
	b.WriteString("qa-linux run record\n")
	for i, t := range r.trees {
		if i > 0 {
			fmt.Fprintf(&b, "workspace module: %s\n", t.dir)
		}
		state := "clean"
		if len(t.dirty) > 0 {
			state = "dirty"
		}
		fmt.Fprintf(&b, "commit: %s\ntree: %s\n", t.commit, state)
		for _, entry := range t.dirty {
			fmt.Fprintf(&b, "dirty: %s\n", entry)
		}
	}
	if r.changed {
		b.WriteString("changed during the run: yes\n")
	}
	fmt.Fprintf(&b, "command: %s\nplatform: %s\nimage: %s\nqa image: %s\ngo: %s\nlimits: %s\nstarted: %s\nduration: %s\n",
		r.command, platform, r.image, r.imageID, r.goVersion, r.limits, r.started.Format(time.RFC3339), r.duration)
	fmt.Fprintf(&b, "exit status: %d\ngo test: %d packages ok, %d failed, %d failing tests\n",
		r.status, r.counts.passed, r.counts.failed, r.counts.failingTests)
	fmt.Fprintf(&b, "log: %s, %d bytes, sha256 %s\nresult: %s\n",
		filepath.Base(r.log), len(log), hex.EncodeToString(sum[:]), r.verdict())
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

// goLine is the version of go.mod's go line.
func goLine(goMod string) (string, error) {
	content, err := os.ReadFile(goMod)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(content), "\n") {
		if version, ok := strings.CutPrefix(strings.TrimSpace(line), "go "); ok {
			return strings.TrimSpace(version), nil
		}
	}
	return "", fmt.Errorf("%s has no go line", goMod)
}

// envValue is a variable's value in NAME=value lines, empty when absent.
func envValue(lines, name string) string {
	for line := range strings.SplitSeq(lines, "\n") {
		if value, ok := strings.CutPrefix(line, name+"="); ok {
			return value
		}
	}
	return ""
}

// minor is a Go version's major.minor part: 1.27 of 1.27.4.
func minor(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return version
	}
	return parts[0] + "." + parts[1]
}
