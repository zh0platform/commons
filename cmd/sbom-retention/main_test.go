package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArgumentsThatCannotStart(t *testing.T) {
	digest := "-digest=sha256:" + strings.Repeat("a", 64)
	image, pkg := "-image=ghcr.io/o/app", "-package=orgs/o/packages/container/app"
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no image", []string{pkg, digest}, "-image"},
		{"image with a tag", []string{"-image=ghcr.io/o/app:1", pkg, digest}, "-image"},
		{"image starting with a dash", []string{"-image=-h/app", pkg, digest}, "-image"},
		{"image with a digest", []string{"-image=ghcr.io/o/app@sha256:" + strings.Repeat("a", 64), pkg, digest}, "-image"},
		{"no package", []string{image, digest}, "-package"},
		{"digest in upper case", []string{image, pkg, "-digest=sha256:" + strings.Repeat("A", 64)}, "-digest"},
		{"short digest", []string{image, pkg, "-digest=sha256:abc"}, "-digest"},
		{"keep below the floor", []string{image, pkg, digest, "-keep=2"}, "-keep"},
		{"keep not a number", []string{image, pkg, digest, "-keep=x"}, "-keep"},
		{"extra argument", []string{image, pkg, digest, "now"}, "now"},
		{"deleting in another package", []string{image, "-package=orgs/o/packages/container/other", digest, "-delete"}, "agree"},
		{"deleting with another owner", []string{image, "-package=users/p/packages/container/app", digest, "-delete"}, "agree"},
		{"deleting from another registry", []string{"-image=docker.io/o/app", pkg, digest, "-delete"}, "agree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseArgs(tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parseArgs(%q) = %v, want an error naming %q", tc.args, err, tc.want)
			}
		})
	}
}

func TestArgumentsThatStart(t *testing.T) {
	digest := "-digest=sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct {
		name string
		args []string
		want options
	}{
		{"plan only by default, keeping 15", []string{"-image=ghcr.io/o/app", "-package=orgs/o/packages/container/app", digest},
			options{image: "ghcr.io/o/app", pkg: "orgs/o/packages/container/app", keep: 15}},
		{"plan only accepts any pair", []string{"-image=localhost:5000/app", "-package=orgs/o/packages/container/x", digest, "-keep=3"},
			options{image: "localhost:5000/app", pkg: "orgs/o/packages/container/x", keep: 3}},
		{"deleting with names that agree, case and %2F aside", []string{"-image=ghcr.io/o/team/app",
			"-package=users/O/packages/container/team%2fApp", digest, "-delete"},
			options{image: "ghcr.io/o/team/app", pkg: "users/O/packages/container/team%2fApp", keep: 15, delete: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.digest = strings.TrimPrefix(digest, "-digest=")
			if got, err := parseArgs(tc.args); err != nil || got != tc.want {
				t.Errorf("parseArgs(%q) = %+v, %v, want %+v", tc.args, got, err, tc.want)
			}
		})
	}
}

func TestPlatformListRule(t *testing.T) {
	a, b := "sha256:"+sha("a"), "sha256:"+sha("b")
	entry := func(digest, os, arch string) string {
		return `{"mediaType": "` + manifestType + `", "digest": "` + digest + `", "platform": {"os": "` + os +
			`", "architecture": "` + arch + `"}}`
	}
	index := func(entries ...string) []byte {
		return []byte(`{"mediaType": "` + ociIndexType + `", "manifests": [` + strings.Join(entries, ", ") + `]}`)
	}
	got, err := platformsOf("i", index(entry(a, "linux", "amd64"), entry(b, "linux", "arm64")))
	if err != nil || len(got) != 2 || got[1].Digest != b || got[1].Platform.Architecture != "arm64" {
		t.Errorf("platformsOf(two platforms) = %+v, %v", got, err)
	}
	for name, raw := range map[string][]byte{
		"a platform manifest":        []byte(`{"mediaType": "` + manifestType + `", "layers": []}`),
		"no entries":                 index(),
		"an attestation entry":       index(entry(a, "linux", "amd64"), entry(b, "unknown", "unknown")),
		"an unknown architecture":    index(entry(a, "linux", "unknown")),
		"an empty architecture":      index(entry(a, "linux", "")),
		"an architecture with a /":   index(entry(a, "linux", "arm/v7")),
		"an entry without platform":  index(`{"mediaType": "` + manifestType + `", "digest": "` + a + `"}`),
		"a repeated architecture":    index(entry(a, "linux", "amd64"), entry(b, "windows", "amd64")),
		"an entry with a bad digest": index(entry("sha256:abc", "linux", "amd64")),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := platformsOf("i", raw); err == nil || !strings.Contains(err.Error(), "--provenance=false") {
				t.Errorf("platformsOf(%s) = %v, want an error naming --provenance=false", raw, err)
			}
		})
	}
}

func TestSBOMContentCheck(t *testing.T) {
	p := "sha256:" + sha("c")
	valid := `{"bomFormat": "CycloneDX", "metadata": {"component": {"bom-ref": "pkg:oci/app@` + strings.Replace(p, ":", "%3A", 1) +
		`?arch=amd64#` + p + `"}}, "components": [{"purl": "pkg:golang/example.com/m@v1"}, {"purl": "pkg:deb/debian/base-files@13"}]}`
	if !describes([]byte(valid), p) {
		t.Errorf("describes(%s, %s) = false, want true", valid, p)
	}
	for name, doc := range map[string]string{
		"not CycloneDX":       strings.Replace(valid, "CycloneDX", "SPDX", 1),
		"bom-ref without P":   strings.ReplaceAll(valid, p, "sha256:"+sha("d")),
		"no metadata":         `{"bomFormat": "CycloneDX", "components": [{"purl": "pkg:golang/m@v1"}, {"purl": "pkg:deb/d/b@1"}]}`,
		"no Go module":        strings.Replace(valid, "pkg:golang/", "pkg:npm/", 1),
		"no Debian package":   strings.Replace(valid, "pkg:deb/", "pkg:apk/", 1),
		"components null":     `{"bomFormat": "CycloneDX", "metadata": {"component": {"bom-ref": "` + p + `"}}, "components": null}`,
		"not a JSON document": `{"bomFormat"`,
	} {
		t.Run(name, func(t *testing.T) {
			if describes([]byte(doc), p) {
				t.Errorf("describes(%s) = true, want false", doc)
			}
		})
	}
}

func TestResult(t *testing.T) {
	stopped := errors.New("retention: cannot read x (gone); nothing deleted")
	for _, tc := range []struct {
		name       string
		failed     []string
		retention  error
		wantStatus int
		wantLines  []string
	}{
		{"both fine", nil, nil, 0, nil},
		{"an SBOM failed, retention fine", []string{"linux/amd64"}, nil, 1,
			[]string{"sbom: no SBOM attached for linux/amd64 (rerun this job)"}},
		{"SBOMs fine, retention stopped", nil, stopped, 1, []string{stopped.Error()}},
		{"both failed", []string{"linux/amd64", "linux/arm64"}, stopped, 1,
			[]string{stopped.Error(), "sbom: no SBOM attached for linux/amd64 linux/arm64 (rerun this job)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lines []string
			status := finish(tc.failed, tc.retention, func(line string) { lines = append(lines, line) })
			if status != tc.wantStatus || !slices.Equal(lines, tc.wantLines) {
				t.Errorf("finish(%q, %v) = %d printing %q, want %d printing %q", tc.failed, tc.retention, status, lines,
					tc.wantStatus, tc.wantLines)
			}
		})
	}
}

func TestReferrersList(t *testing.T) {
	d := "sha256:" + sha("e")
	for _, tc := range []struct {
		name, out string
		want      []string
		fails     bool
	}{
		{"one referrer", `{"referrers": [{"digest": "` + d + `"}]}`, []string{d}, false},
		{"none", `{"referrers": []}`, nil, false},
		{"null counts as none", `{"referrers": null}`, nil, false},
		{"no referrers key", `{}`, nil, true},
		{"a referrer without a digest", `{"referrers": [{"mediaType": "x"}]}`, nil, true},
		{"not JSON", `referrers`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := referrersOf([]byte(tc.out))
			if (err != nil) != tc.fails || !slices.Equal(got, tc.want) {
				t.Errorf("referrersOf(%s) = %q, %v; want %q, failing %v", tc.out, got, err, tc.want, tc.fails)
			}
		})
	}
}

// standIn writes a gh that records each call's arguments in the file $calls names and then runs script.
func standIn(t *testing.T, script string) (tool, calls string) {
	dir := t.TempDir()
	tool, calls = filepath.Join(dir, "gh"), filepath.Join(dir, "calls")
	text := "#!/bin/sh\ncalls='" + calls + "'\necho \"$*\" >> \"$calls\"\n" + script
	if err := os.WriteFile(tool, []byte(text), 0o700); err != nil { //nolint:gosec // the stand-in runs as a program, so its owner needs the execute bit
		t.Fatal(err)
	}
	return tool, calls
}

// callsOf returns the recorded calls that hold word.
func callsOf(t *testing.T, calls, word string) []string {
	raw, err := os.ReadFile(calls)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return slices.DeleteFunc(strings.Split(string(raw), "\n"), func(line string) bool { return !strings.Contains(line, word) })
}

func TestACallWithoutAnAnswerWithinItsBoundFails(t *testing.T) {
	const bound = 300 * time.Millisecond
	t.Run("a hung listing deletes nothing", func(t *testing.T) {
		gh, _ := standIn(t, "exec sleep 60\n")
		reg := newRegistry()
		reg.releases(5, true)
		this := reg.release("new", young, true, ociIndexType)
		store := tools{gh: gh, bound: bound}.store("img", "pkg")
		store.listTags, store.read, store.remove = reg.listTags, reg.read, reg.remove
		started := time.Now()
		err := retention{this: this, keep: 3, cutoff: cutoff, delete: true}.run(store, func(string) {})
		if err == nil || !strings.Contains(err.Error(), "no answer within 300ms") || len(reg.attempts) > 0 {
			t.Errorf("run = %v after deletes %q, want the listing failed by its bound and nothing deleted", err, reg.attempts)
		}
		if took := time.Since(started); took > bound+waitDelay+time.Second {
			t.Errorf("the hung listing ended after %v, want its bound", took)
		}
	})
	t.Run("a delete that hangs after a 404 line stops the rest", func(t *testing.T) {
		gh, calls := standIn(t, "[ \"$(grep -c DELETE \"$calls\")\" = 1 ] && exit 0\necho '(HTTP 404)' >&2\nexec sleep 60\n")
		reg := newRegistry()
		reg.releases(5, true)
		this := reg.release("new", young, true, ociIndexType)
		listing := reg.listing()
		store := tools{gh: gh, bound: bound}.store("img", "pkg")
		store.listVersions, store.listTags, store.read = func() ([]version, error) { return listing, nil }, reg.listTags, reg.read
		err := retention{this: this, keep: 3, cutoff: cutoff, delete: true}.run(store, func(string) {})
		if deletes := callsOf(t, calls, "DELETE"); err == nil || !strings.Contains(err.Error(), "no answer within") || len(deletes) != 2 {
			t.Errorf("run = %v after deletes %q, want the first kept, the second failed by its bound, no third", err, deletes)
		}
	})
}
