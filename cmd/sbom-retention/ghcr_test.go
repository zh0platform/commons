//go:build ghcr

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test package, written only by this test: .github/workflows/retention.yml runs it, one run at a time (make ghcr).
const (
	testImage   = "ghcr.io/zh0platform/commons-retention-test"
	testPackage = "orgs/zh0platform/packages/container/commons-retention-test"
	// anchorTag holds one permanent version, which retention keeps as a stray tag: GitHub hides a package whose every
	// version is deleted, so the cleanup never empties it.
	anchorTag  = "anchor"
	configType = "application/vnd.oci.image.config.v1+json"
	// settleWithin bounds each wait for GitHub's listing to show what the registry did.
	settleWithin = time.Minute
)

// seeding pushes the run's versions and records each digest with the tags GitHub should list for it, before the push,
// so the cleanup finds whatever a failed run left.
type seeding struct {
	t     *testing.T
	tools tools
	store packageStore
	run   string
	want  map[string][]string // digest to its tags
	tags  map[string]bool
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func newSeeding(t *testing.T) *seeding {
	t.Helper()
	oras, err := filepath.Abs("../../bin/oras")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(oras); err != nil {
		t.Fatalf("%s is not an executable file: run make ghcr, which installs it", oras)
	}
	gh, err := exec.LookPath("gh")
	if err != nil {
		t.Fatal("gh is not on PATH")
	}
	if os.Getenv("GH_TOKEN") == "" {
		t.Fatal("GH_TOKEN is empty: it must write and delete versions of " + testPackage)
	}
	tl := tools{oras: oras, gh: gh, temp: t.TempDir()}
	return &seeding{t: t, tools: tl, store: tl.store(testImage, testPackage), run: randomHex(t, 8),
		want: map[string][]string{}, tags: map[string]bool{}}
}

func (s *seeding) oras(dir string, args ...string) string {
	s.t.Helper()
	out, err := run(dir, s.tools.oras, args...)
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func (s *seeding) file(name string, raw []byte) string {
	s.t.Helper()
	path := filepath.Join(s.tools.temp, name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		s.t.Fatal(err)
	}
	return path
}

// pushed is a manifest the run pushed, with the descriptor an index lists it by.
type pushed struct {
	digest string
	desc   descriptor
}

// push pushes a manifest under its tags (by digest when it has none).
func (s *seeding) push(doc map[string]any, tags ...string) pushed {
	s.t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		s.t.Fatal(err)
	}
	digest := digestFor(raw)
	ref := testImage + "@" + digest
	if len(tags) > 0 {
		ref = testImage + ":" + strings.Join(tags, ",")
	}
	if !slices.Contains(tags, anchorTag) {
		s.want[digest] = tags
		for _, tag := range tags {
			s.tags[tag] = true
		}
	}
	s.oras("", "manifest", "push", ref, s.file(strings.TrimPrefix(digest, "sha256:")+".json", raw))
	return pushed{digest, descriptor{"mediaType": doc["mediaType"], "digest": digest, "size": len(raw)}}
}

// platform pushes an untagged platform manifest unique to the run.
func (s *seeding) platform(arch, name string) pushed {
	s.t.Helper()
	config := []byte(`{"architecture":"` + arch + `","os":"linux","rootfs":{"type":"layers","diff_ids":[]}}`)
	s.oras("", "blob", "push", testImage+"@"+digestFor(config), s.file("config-"+arch+".json", config))
	p := s.push(map[string]any{
		"schemaVersion": 2, "mediaType": manifestType,
		"config":      descriptor{"mediaType": configType, "digest": digestFor(config), "size": len(config)},
		"layers":      []descriptor{},
		"annotations": map[string]string{"org.opencontainers.image.description": "retention test " + s.run + " " + name},
	})
	p.desc["platform"] = map[string]string{"os": "linux", "architecture": arch}
	return p
}

// release pushes an index of the platforms under a new release tag and returns its digest.
func (s *seeding) release(platforms ...pushed) string {
	s.t.Helper()
	var manifests []descriptor
	for _, p := range platforms {
		manifests = append(manifests, p.desc)
	}
	return s.push(map[string]any{"schemaVersion": 2, "mediaType": ociIndexType, "manifests": manifests},
		randomHex(s.t, 20)).digest
}

// sbom attaches an SBOM to the platform manifest as a publish does, and returns the SBOM manifest and its fallback
// index.
func (s *seeding) sbom(platform pushed) []string {
	s.t.Helper()
	subject := platform.digest
	tag := fallback(subject)
	s.tags[tag] = true
	file := "sbom-" + strings.TrimPrefix(subject, "sha256:") + ".cdx.json"
	s.file(file, []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","metadata":{"component":{"bom-ref":"`+subject+`"}}}`))
	sbom := s.oras(s.tools.temp, "attach", "--distribution-spec", "v1.1-referrers-tag", "--artifact-type", cycloneDXType,
		"--format", "go-template", "--template", "{{.digest}}", testImage+"@"+subject, file+":"+cycloneDXType)
	s.want[sbom] = []string{}
	raw, err := s.store.read(tag)
	if err != nil {
		s.t.Fatal(err)
	}
	s.want[digestFor(raw)] = []string{tag}
	return []string{sbom, digestFor(raw)}
}

func (s *seeding) ours(v version) bool {
	_, ok := s.want[v.Name]
	return ok || slices.ContainsFunc(v.Tags, func(t string) bool { return s.tags[t] })
}

// settle runs check on a ticker until it reports nothing outstanding, at most settleWithin.
func settle(check func() (outstanding []string, err error)) error {
	deadline := time.NewTimer(settleWithin)
	defer deadline.Stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		outstanding, err := check()
		if err != nil || len(outstanding) == 0 {
			return err
		}
		select {
		case <-deadline.C:
			return fmt.Errorf("after %s: %s", settleWithin, strings.Join(outstanding, "; "))
		case <-tick.C:
		}
	}
}

// cleanUp deletes every version of the run until GitHub lists none. A version the listing shows only later is old and
// unreached when the next run's retention reads it, so that run deletes it.
func (s *seeding) cleanUp() {
	err := settle(func() ([]string, error) {
		listing, err := s.store.listVersions()
		if err != nil {
			return nil, err
		}
		var left []string
		for _, v := range listing {
			if !s.ours(v) {
				continue
			}
			left = append(left, v.Name+" still listed")
			if err := s.store.remove(v); err != nil && !errors.Is(err, errGone) {
				return nil, err
			}
		}
		return left, nil
	})
	if err != nil {
		s.t.Errorf("cleanup: %v", err)
		return
	}
	s.t.Logf("cleanup: GitHub lists none of the run's %d versions", len(s.want))
}

// TestRetentionOnGHCRDeletesOnlyWhatNoKeptReleaseReaches seeds four releases (two platforms each, every platform
// manifest with an SBOM, the oldest two sharing one) and an orphan, runs retention with -keep 3 on the real registry
// and GitHub's listing, and checks that everything a kept release reaches stays while the rest is gone.
func TestRetentionOnGHCRDeletesOnlyWhatNoKeptReleaseReaches(t *testing.T) {
	s := newSeeding(t)
	t.Cleanup(s.cleanUp)
	empty := []byte("{}")
	s.oras("", "blob", "push", testImage+"@"+digestFor(empty), s.file("empty.json", empty))
	s.push(map[string]any{"schemaVersion": 2, "mediaType": manifestType,
		"config":      descriptor{"mediaType": "application/vnd.oci.empty.v1+json", "digest": digestFor(empty), "size": 2},
		"layers":      []descriptor{},
		"annotations": map[string]string{"org.opencontainers.image.source": "https://github.com/zh0platform/commons"},
	}, anchorTag)

	gone := []string{s.platform("amd64", "orphan").digest}
	shared, retiredOwn := s.platform("amd64", "shared"), s.platform("arm64", "retired")
	gone = append(gone, s.release(shared, retiredOwn), retiredOwn.digest)
	gone = append(gone, s.sbom(retiredOwn)...)
	kept := append([]string{shared.digest}, s.sbom(shared)...)
	var newest string
	for _, name := range []string{"third", "second", "newest"} {
		platforms := []pushed{shared, s.platform("arm64", name)}
		if name != "third" {
			platforms[0] = s.platform("amd64", name)
		}
		newest = s.release(platforms...)
		kept = append(kept, newest)
		for i, p := range platforms {
			if name == "third" && i == 0 {
				continue // the shared manifest has its SBOM already
			}
			kept = append(kept, p.digest)
			kept = append(kept, s.sbom(p)...)
		}
	}

	// A version GitHub does not list yet, or lists without its tags, would be kept or misranked.
	if err := settle(func() ([]string, error) {
		listing, err := s.store.listVersions()
		if err != nil {
			return nil, err
		}
		listed := map[string][]string{}
		for _, v := range listing {
			listed[v.Name] = v.Tags
		}
		var outstanding []string
		for digest, tags := range s.want {
			if got, ok := listed[digest]; !ok || !slices.Equal(slices.Sorted(slices.Values(got)), tags) {
				outstanding = append(outstanding, fmt.Sprintf("%s listed as %v, want %v", digest, got, tags))
			}
		}
		return outstanding, nil
	}); err != nil {
		t.Fatalf("GitHub's listing does not show the seeded versions: %v", err)
	}

	plan := retention{this: newest, keep: 3, cutoff: time.Now().Add(time.Minute), delete: true}
	if err := plan.run(s.store, func(line string) { t.Log(line) }); err != nil {
		t.Fatal(err)
	}

	listed := map[string]bool{}
	if err := settle(func() ([]string, error) {
		listing, err := s.store.listVersions()
		if err != nil {
			return nil, err
		}
		clear(listed)
		for _, v := range listing {
			listed[v.Name] = true
		}
		var left []string
		for _, d := range gone {
			if listed[d] {
				left = append(left, d+" is still listed")
			}
		}
		return left, nil
	}); err != nil {
		t.Errorf("the retired release, its own platform manifest and SBOM, and the orphan were not all deleted: %v", err)
	}
	for _, d := range kept {
		if !listed[d] {
			t.Errorf("%s, which a kept release reaches, is gone from GitHub's listing", d)
		}
		if _, err := s.store.read(d); err != nil {
			t.Errorf("oras manifest fetch %s@%s, which a kept release reaches: %v", testImage, d, err)
		}
	}
}
