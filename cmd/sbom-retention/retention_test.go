package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

const manifestType = "application/vnd.oci.image.manifest.v1+json"

var (
	cutoff = time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	old    = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	young  = time.Date(2026, 12, 3, 11, 30, 0, 0, time.UTC)
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// commitTag is the release tag of a made-up commit.
func commitTag(commit string) string { return sha(commit)[:40] }

// fakeRegistry holds manifests by digest, tags, and GitHub's listing of the same versions; a deletion removes a
// version and its tags. Its fields that start with a verb or a condition change what the next run sees.
type fakeRegistry struct {
	blobs        map[string][]byte
	tags         map[string]string
	versions     []version
	deleted      []string
	attempts     []string
	failRead     map[string]bool
	vanishOnRead map[string]bool
	deleteStatus map[string]int
	listedTwice  map[string]bool
	unlisted     map[string]bool
	hidden       map[string]bool
	lateTag      string
	tagReads     int
	before       map[string]string
	nextID       int64
}

func newRegistry() *fakeRegistry {
	return &fakeRegistry{
		blobs: map[string][]byte{}, tags: map[string]string{}, failRead: map[string]bool{},
		vanishOnRead: map[string]bool{}, deleteStatus: map[string]int{}, listedTwice: map[string]bool{},
		unlisted: map[string]bool{}, hidden: map[string]bool{}, nextID: 1,
	}
}

// registry returns a fake registry whose surviving tags are checked when the test ends.
func registry(t *testing.T) *fakeRegistry {
	t.Helper()
	reg := newRegistry()
	t.Cleanup(func() { reg.assertIntact(t) })
	return reg
}

// put stores a document (raw bytes are stored as they are) as a listed version with the given tags.
func (r *fakeRegistry) put(doc any, created time.Time, tags ...string) string {
	raw, ok := doc.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(doc); err != nil {
			panic(err)
		}
	}
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	r.blobs[digest] = raw
	for _, tag := range tags {
		r.tags[tag] = digest
	}
	r.versions = append(r.versions, version{ID: r.nextID, Name: digest, Created: created, Tags: slices.Clone(tags)})
	r.nextID++
	return digest
}

type descriptor = map[string]any

func (r *fakeRegistry) release(commit string, created time.Time, sbom bool, mediaType string) string {
	var platforms []descriptor
	for _, arch := range []string{"amd64", "arm64"} {
		p := r.put(descriptor{"mediaType": manifestType, "layers": []any{}, "arch": arch, "commit": commit}, created)
		platforms = append(platforms, descriptor{"mediaType": manifestType, "digest": p,
			"platform": descriptor{"os": "linux", "architecture": arch}})
		if sbom {
			r.attach(p, created)
		}
	}
	index := descriptor{"manifests": platforms}
	if mediaType != "" {
		index["mediaType"] = mediaType
	}
	return r.put(index, created, commitTag(commit))
}

func (r *fakeRegistry) attach(subject string, created time.Time) string {
	s := r.put(descriptor{"mediaType": manifestType, "artifactType": "application/vnd.cyclonedx+json",
		"subject": descriptor{"digest": subject}, "n": len(r.blobs)}, created)
	return r.put(descriptor{"mediaType": ociIndexType, "manifests": []descriptor{{"mediaType": manifestType, "digest": s}}},
		created, fallback(subject))
}

// releases makes n releases c00, c01, … a day apart, all older than the cutoff.
func (r *fakeRegistry) releases(n int, sbom bool) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = r.release(fmt.Sprintf("c%02d", i), time.Date(2026, 11, 10+i, 0, 0, 0, 0, time.UTC), sbom, ociIndexType)
	}
	return out
}

func (r *fakeRegistry) versionNamed(name string) *version {
	for i := range r.versions {
		if r.versions[i].Name == name {
			return &r.versions[i]
		}
	}
	panic("no version " + name)
}

func (r *fakeRegistry) platformsOf(index string) []string {
	var doc struct{ Manifests []struct{ Digest string } }
	if err := json.Unmarshal(r.blobs[index], &doc); err != nil {
		panic(err)
	}
	var out []string
	for _, m := range doc.Manifests {
		out = append(out, m.Digest)
	}
	return out
}

func (r *fakeRegistry) listing() []version {
	var out []version
	for _, v := range r.versions {
		if !r.unlisted[v.Name] {
			v.Tags = slices.Clone(v.Tags)
			out = append(out, v)
		}
	}
	for _, v := range slices.Clone(out) {
		if r.listedTwice[v.Name] {
			out = append(out, v)
		}
	}
	return out
}

func (r *fakeRegistry) listTags() ([]string, error) {
	r.tagReads++
	var out []string
	for tag := range r.tags {
		if !r.hidden[tag] {
			out = append(out, tag)
		}
	}
	slices.Sort(out)
	if r.lateTag != "" && r.tagReads > 1 {
		out = append(out, r.lateTag)
	}
	return out, nil
}

func (r *fakeRegistry) read(ref string) ([]byte, error) {
	digest, ok := r.tags[ref]
	if !ok {
		digest = ref
	}
	if r.vanishOnRead[ref] {
		delete(r.tags, ref)
		return nil, errors.New("not found")
	}
	if r.failRead[ref] {
		return nil, errors.New("unreadable")
	}
	raw, ok := r.blobs[digest]
	if !ok {
		return nil, errors.New("not found")
	}
	return raw, nil
}

func (r *fakeRegistry) remove(v version) error {
	r.attempts = append(r.attempts, v.Name)
	switch r.deleteStatus[v.Name] {
	case 0:
	case 404:
		return errGone
	default:
		return errors.New("server error")
	}
	r.deleted = append(r.deleted, v.Name)
	delete(r.blobs, v.Name)
	r.versions = slices.DeleteFunc(r.versions, func(w version) bool { return w.ID == v.ID })
	for _, tag := range v.Tags {
		delete(r.tags, tag)
	}
	return nil
}

// run runs retention on the registry's current listing and returns the lines it printed, the error's line last,
// and its error.
func (r *fakeRegistry) run(this string, keep int, deleting bool) ([]string, error) {
	listing := r.listing()
	r.before = maps.Clone(r.tags)
	var lines []string
	plan := retention{this: this, keep: keep, cutoff: cutoff, delete: deleting}
	err := plan.run(listing, packageStore{listTags: r.listTags, read: r.read, remove: r.remove},
		func(line string) { lines = append(lines, line) })
	if err != nil {
		lines = append(lines, err.Error())
	}
	return lines, err
}

// assertIntact checks that every surviving tag resolves, and that everything it reaches survives: an index's manifests
// at any depth, and the fallback tag (the SBOM) of each reached manifest that had one before the run.
func (r *fakeRegistry) assertIntact(t *testing.T) {
	t.Helper()
	seen := map[string]bool{}
	var reach func(digest, via string)
	reach = func(digest, via string) {
		if seen[digest] {
			return
		}
		seen[digest] = true
		raw, ok := r.blobs[digest]
		if !ok {
			t.Errorf("%s lost %s", via, digest)
			return
		}
		var doc struct{ Manifests []struct{ Digest string } }
		_ = json.Unmarshal(raw, &doc) // a manifest that is not an index has nothing to follow
		for _, m := range doc.Manifests {
			reach(m.Digest, via)
		}
		tag := fallback(digest)
		if _, had := r.before[tag]; had && !r.vanishOnRead[tag] {
			if _, has := r.tags[tag]; !has {
				t.Errorf("%s lost the fallback tag of %s", via, digest)
			}
		}
	}
	for tag, digest := range maps.Clone(r.tags) {
		reach(digest, "tag "+tag)
	}
}

func count(lines []string, match func(string) bool) int {
	n := 0
	for _, line := range lines {
		if match(line) {
			n++
		}
	}
	return n
}

func TestKeepsTheNewestReleasesWithTheirSBOMsAndRetiresTheNext(t *testing.T) {
	for _, keep := range []int{15, 3} {
		t.Run(fmt.Sprint(keep), func(t *testing.T) {
			reg := registry(t)
			old := reg.releases(keep, true)
			this := reg.release("new", young, true, ociIndexType)
			log, err := reg.run(this, keep, true)
			if err != nil {
				t.Fatal(log)
			}
			if _, ok := reg.blobs[old[0]]; ok {
				t.Errorf("the oldest release %s survived", old[0])
			}
			if len(reg.deleted) != 7 { // index, 2 platforms, 2 fallback indexes, 2 SBOMs
				t.Errorf("deleted %d versions, want 7: %q", len(reg.deleted), log)
			}
			for _, d := range append(old[1:], this) {
				if _, ok := reg.blobs[d]; !ok {
					t.Errorf("lost %s", d)
				}
			}
			for _, want := range []string{
				fmt.Sprintf("retention: kept %d releases (-keep %d)", keep, keep),
				"retention: kept " + commitTag("c01") + " linux/amd64:sbom linux/arm64:sbom",
			} {
				if !slices.Contains(log, want) {
					t.Errorf("no line %q in %q", want, log)
				}
			}
		})
	}
}

func TestYoungReleasesBeyondKeepStay(t *testing.T) {
	reg := registry(t)
	var last string
	for i := range 17 {
		last = reg.release(fmt.Sprintf("y%d", i), young, true, ociIndexType)
	}
	if log, err := reg.run(last, 15, true); err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing: %q", err, reg.deleted, log)
	}
}

func TestKeptReleaseMissingFromTheListingKeepsEverything(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	reg.unlisted[old[5]] = true
	log, _ := reg.run(old[15], 15, true)
	if _, ok := reg.blobs[old[5]]; !ok {
		t.Error("the unlisted release was deleted")
	}
	if want := "retention: kept 16 releases (-keep 15)"; !slices.Contains(log, want) { // the 15 listed and the unlisted one
		t.Errorf("no line %q in %q", want, log)
	}
}

func TestVersionListedTwiceCountsOnce(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	reg.listedTwice[old[15]] = true
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, old, old[:1])
}

func TestSameSecondTiesRankByID(t *testing.T) {
	reg := registry(t)
	var old []string
	for i := range 16 {
		old = append(old, reg.release(fmt.Sprintf("t%02d", i), old0(), true, ociIndexType))
	}
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, old, old[:1])
}

func old0() time.Time { return old }

// assertGone checks which of the releases are gone.
func assertGone(t *testing.T, reg *fakeRegistry, releases, want []string) {
	t.Helper()
	var gone []string
	for _, d := range releases {
		if _, ok := reg.blobs[d]; !ok {
			gone = append(gone, d)
		}
	}
	if !slices.Equal(gone, want) {
		t.Errorf("gone %q, want %q", gone, want)
	}
}

func TestStrayAndMixedTagsAreRoots(t *testing.T) {
	reg := registry(t)
	old := reg.releases(17, true)
	reg.tags["latest"] = old[0]
	mixed := reg.versionNamed(old[1])
	mixed.Tags = append(mixed.Tags, "x")
	reg.tags["x"] = old[1]
	log, err := reg.run(old[16], 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing: %q", err, reg.deleted, log)
	}
	if want := "retention: kept latest (not a release tag)"; !slices.Contains(log, want) {
		t.Errorf("no line %q in %q", want, log)
	}
}

func TestNestedIndexIsFollowed(t *testing.T) {
	reg := registry(t)
	inner := reg.release("inner", old, true, ociIndexType)
	delete(reg.tags, commitTag("inner"))
	reg.versions[len(reg.versions)-1].Tags = nil
	reg.put(descriptor{"mediaType": ociIndexType, "manifests": []descriptor{{"mediaType": ociIndexType, "digest": inner}}},
		old, "outer")
	log, _ := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if len(reg.deleted) > 0 {
		t.Errorf("deleted %q: %q", reg.deleted, log)
	}
}

func TestSurvivingFallbackTagKeepsItsSBOM(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	fallback := reg.tags[fallback(reg.platformsOf(old[0])[0])]
	reg.unlisted[fallback] = true
	_, _ = reg.run(old[15], 15, true)
	if _, ok := reg.blobs[fallback]; !ok {
		t.Error("the fallback index was deleted")
	}
}

func TestYoungFallbackIndexOfARetiredPlatformKeepsItsSBOM(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, false)
	index := reg.attach(reg.platformsOf(old[0])[0], young)
	sbom := reg.platformsOf(index)[0]
	_, _ = reg.run(old[15], 15, true)
	for _, d := range []string{index, sbom} {
		if _, ok := reg.blobs[d]; !ok {
			t.Errorf("lost %s", d)
		}
	}
}

func TestFailedReadWhoseTagIsGoneIsSkipped(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	reg.vanishOnRead[commitTag("c05")] = true
	reg.vanishOnRead[fallback(reg.platformsOf(old[6])[0])] = true
	reg.tags["stray"] = old[7]
	reg.vanishOnRead["stray"] = true
	log, err := reg.run(old[15], 15, true)
	if err != nil {
		t.Fatal(log)
	}
	if n := count(log, func(l string) bool { return strings.Contains(l, "skipped") }); n != 3 {
		t.Errorf("%d skipped lines, want 3: %q", n, log)
	}
	if slices.Contains(log, "retention: kept stray (not a release tag)") {
		t.Errorf("a vanished stray tag is shown as kept: %q", log)
	}
	if want := "retention: kept " + commitTag("c06") + " linux/amd64:no-sbom linux/arm64:sbom"; !slices.Contains(log, want) {
		t.Errorf("no line %q in %q", want, log)
	}
}

func TestFailedReadWhoseTagIsPresentStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  func(inner string) string
	}{
		{"tag", func(string) string { return commitTag("c05") }},
		{"index under an index", func(inner string) string { return inner }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := registry(t)
			old := reg.releases(16, true)
			inner := reg.put(descriptor{"mediaType": ociIndexType, "manifests": []any{}}, old0())
			reg.put(descriptor{"mediaType": ociIndexType, "manifests": []descriptor{{"mediaType": ociIndexType, "digest": inner}}},
				old0(), "outer")
			reg.failRead[tc.ref(inner)] = true
			log, err := reg.run(old[15], 15, true)
			if err == nil || len(reg.deleted) > 0 {
				t.Errorf("run = %v, deleted %q, want a stop and nothing deleted", err, reg.deleted)
			}
			if last := log[len(log)-1]; !strings.HasPrefix(last, "retention: cannot read "+tc.ref(inner)+" (") {
				t.Errorf("last line %q", last)
			}
		})
	}
}

func TestMalformedManifestStops(t *testing.T) {
	zero := "sha256:" + strings.Repeat("0", 64)
	for name, doc := range map[string]any{
		"not JSON":                        []byte("{"),
		"JSON null":                       []byte("null"),
		"not an object":                   []byte("[]"),
		"manifests null":                  []byte(`{"manifests": null}`),
		"descriptor without a media type": descriptor{"manifests": []descriptor{{"digest": zero}}},
		"descriptor without a digest":     descriptor{"manifests": []descriptor{{"mediaType": manifestType}}},
		"media type not a string":         descriptor{"manifests": []descriptor{{"digest": zero, "mediaType": []string{"x"}}}},
		"manifests not a list":            descriptor{"mediaType": ociIndexType, "manifests": descriptor{}},
	} {
		t.Run(name, func(t *testing.T) {
			reg := newRegistry() // the tag of a malformed manifest cannot be checked for what it reaches
			old := reg.releases(16, true)
			reg.put(doc, old0(), "odd")
			log, err := reg.run(old[15], 15, true)
			if err == nil || len(reg.deleted) > 0 {
				t.Errorf("run = %v, deleted %q, want a stop and nothing deleted", err, reg.deleted)
			}
			if last := log[len(log)-1]; !strings.HasSuffix(last, "; nothing deleted") {
				t.Errorf("last line %q", last)
			}
		})
	}
}

func TestIndexWithoutAMediaTypeKeepsItsPlatforms(t *testing.T) {
	reg := registry(t)
	old := reg.releases(17, true)
	bare := reg.release("bare", young, true, "")
	log, err := reg.run(bare, 15, true)
	if err != nil {
		t.Fatal(log)
	}
	if want := "retention: kept " + commitTag("bare") + " linux/amd64:sbom linux/arm64:sbom"; !slices.Contains(log, want) {
		t.Errorf("no line %q in %q", want, log)
	}
	if _, ok := reg.blobs[old[2]]; ok {
		t.Error("the third oldest release survived")
	}
}

func TestTagListMissingAListedTagDeletesNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(reg *fakeRegistry, old []string) string
	}{
		{"empty", func(reg *fakeRegistry, old []string) string {
			for tag := range reg.tags {
				reg.hidden[tag] = true
			}
			return old[15]
		}},
		{"kept release", func(reg *fakeRegistry, old []string) string {
			reg.hidden[commitTag("c05")] = true
			return old[15]
		}},
		{"kept platform's SBOM", func(reg *fakeRegistry, old []string) string {
			reg.hidden[fallback(reg.platformsOf(old[5])[0])] = true
			return old[15]
		}},
		{"this run unlisted", func(reg *fakeRegistry, old []string) string {
			this := reg.release("this", old0(), true, ociIndexType)
			reg.unlisted[this] = true
			reg.hidden[commitTag("this")] = true
			return this
		}},
		{"tag only on a repeated record", func(reg *fakeRegistry, old []string) string {
			reg.put(descriptor{"odd": 1}, old0(), "odd")
			last := len(reg.versions) - 1
			reg.versions[last].Name = "odd"
			untagged := reg.versions[last]
			untagged.Tags = nil
			reg.versions = slices.Insert(reg.versions, last, untagged)
			reg.hidden["odd"] = true
			return old[15]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := registry(t)
			old := reg.releases(16, true)
			log, err := reg.run(tc.prepare(reg, old), 15, true)
			if err == nil || len(reg.deleted) > 0 {
				t.Errorf("run = %v, deleted %q, want a stop and nothing deleted: %q", err, reg.deleted, log)
			}
			if last := log[len(log)-1]; !strings.HasSuffix(last, "; nothing deleted (rerun this job)") {
				t.Errorf("last line %q", last)
			}
		})
	}
}

func TestNewTagBetweenTheReadsDeletesNothing(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	reg.lateTag = "late"
	log, err := reg.run(old[15], 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing", err, reg.deleted)
	}
	if count(log, func(l string) bool { return strings.HasPrefix(l, "::warning::") }) == 0 {
		t.Errorf("no warning in %q", log)
	}
}

func TestThisRunsImageIsKeptWhenOldAndRankedPastKeep(t *testing.T) {
	reg := registry(t)
	old := reg.releases(17, true)
	if log, err := reg.run(old[0], 15, true); err != nil {
		t.Fatal(log)
	}
	if _, ok := reg.blobs[old[0]]; !ok {
		t.Error("this run's image was deleted")
	}
	if _, ok := reg.blobs[old[1]]; ok {
		t.Error("the second oldest release survived")
	}
}

func TestVersionWhoseNameIsNotADigestIsKeptWithAWarning(t *testing.T) {
	reg := registry(t)
	reg.put(descriptor{"odd": 1}, old)
	reg.versions[len(reg.versions)-1].Name = "odd"
	reg.put(descriptor{"null": 1}, old)
	reg.versions[len(reg.versions)-1].Name = ""
	reg.versions[len(reg.versions)-1].Tags = nil
	log, err := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing", err, reg.deleted)
	}
	for _, want := range []string{
		`::warning::retention: version 1 is named "odd", not a digest; kept`,
		`::warning::retention: version 2 is named "", not a digest; kept`,
	} {
		if !slices.Contains(log, want) {
			t.Errorf("no line %q in %q", want, log)
		}
	}
}

func TestUnreferencedOldVersionsGoAndYoungOnesStay(t *testing.T) {
	reg := registry(t)
	orphan := reg.put(descriptor{"orphan": 1}, old)
	youngOne := reg.put(descriptor{"young": 1}, young)
	loose := reg.attach("sha256:"+strings.Repeat("0", 64), old)
	_, _ = reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if _, ok := reg.blobs[youngOne]; !ok {
		t.Error("the young version was deleted")
	}
	for _, d := range []string{orphan, loose} {
		if _, ok := reg.blobs[d]; ok {
			t.Errorf("%s survived", d)
		}
	}
	if len(reg.deleted) != 3 { // the orphan, the orphaned fallback index and its SBOM
		t.Errorf("deleted %q, want 3 versions", reg.deleted)
	}
}

func TestLegacyReleaseWithoutSBOMsIsKept(t *testing.T) {
	reg := registry(t)
	legacy := reg.release("legacy", old, false, ociIndexType)
	log, err := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing", err, reg.deleted)
	}
	if want := "retention: kept " + commitTag("legacy") + " linux/amd64:no-sbom linux/arm64:no-sbom"; !slices.Contains(log, want) {
		t.Errorf("no line %q in %q", want, log)
	}
	if _, ok := reg.blobs[legacy]; !ok {
		t.Error("the legacy release was deleted")
	}
}

func TestPlatformSharedByKeptAndRetiredReleaseIsKept(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	var shared []descriptor
	for _, p := range reg.platformsOf(old[0]) {
		shared = append(shared, descriptor{"mediaType": manifestType, "digest": p})
	}
	reg.put(descriptor{"mediaType": ociIndexType, "manifests": shared, "x": 1}, old0(), commitTag("share"))
	_, _ = reg.run(old[15], 15, true)
	if _, ok := reg.blobs[old[0]]; ok {
		t.Error("the retired release survived")
	}
}

func TestDelete404IsDoneAndOtherFailureStops(t *testing.T) {
	reg := registry(t)
	old := reg.releases(17, true)
	reg.deleteStatus[old[1]] = 404 // retired releases go newest first: old[1], then old[0]
	reg.deleteStatus[old[0]] = 500
	log, err := reg.run(old[16], 15, true)
	if err == nil || len(reg.deleted) > 0 || !slices.Equal(reg.attempts, []string{old[1], old[0]}) {
		t.Errorf("run = %v, deleted %q, attempts %q, want a stop, nothing, [%s %s]", err, reg.deleted, reg.attempts, old[1], old[0])
	}
	if count(log, func(l string) bool {
		return strings.HasPrefix(l, "retention: already gone") && strings.HasSuffix(l, "release "+old[1])
	}) != 1 {
		t.Errorf("no already-gone line for %s in %q", old[1], log)
	}
}

func TestMissingSBOMOfThisRunInListingWarns(t *testing.T) {
	reg := registry(t)
	this := reg.release("new", young, true, ociIndexType)
	reg.unlisted[reg.tags[fallback(reg.platformsOf(this)[0])]] = true
	log, err := reg.run(this, 15, true)
	if err != nil {
		t.Fatal(log)
	}
	if count(log, func(l string) bool {
		return strings.HasPrefix(l, "::warning::retention: the SBOM of "+reg.platformsOf(this)[0]+" is not in GitHub's listing")
	}) != 1 {
		t.Errorf("no warning in %q", log)
	}
}

func TestPlanOnlyNeverCallsTheDeleter(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	log, err := reg.run(old[15], 15, false)
	if err != nil || len(reg.attempts) > 0 {
		t.Errorf("run = %v, delete attempts %q, want nil and none", err, reg.attempts)
	}
	if n := count(log, func(l string) bool { return strings.HasPrefix(l, "retention: would delete") }); n != 7 {
		t.Errorf("%d would-delete lines, want 7: %q", n, log)
	}
}

func TestListingWithoutAnIDOrCreationTimeStops(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct{ name, line, want string }{
		{"no creation time", `{"id": 7, "name": "` + digest + `"}`, "GitHub's listing has version 7 without a valid created_at"},
		{"unparseable creation time", `{"id": 7, "name": "` + digest + `", "created_at": "yesterday"}`,
			"GitHub's listing has version 7 without a valid created_at"},
		{"no id", `{"name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z"}`,
			"GitHub's listing has version at line 1 without a valid id"},
		{"id zero", `{"id": 0, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z"}`,
			"GitHub's listing has version at line 1 without a valid id"},
		{"not JSON", `{"id": 7`, "GitHub's listing line 1 is not a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseListing([]byte(tc.line + "\n")); err == nil || err.Error() != tc.want {
				t.Errorf("parseListing(%s) = %v, want %q", tc.line, err, tc.want)
			}
		})
	}
}

func TestListingReadsTagsAndNames(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	got, err := parseListing([]byte(`{"id": 1, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": {"container": {"tags": ["x"]}}}
{"id": 2, "name": null, "created_at": "2026-12-01T00:00:01Z", "metadata": {"container": {"tags": null}}}
`))
	want := []version{
		{ID: 1, Name: digest, Created: old, Tags: []string{"x"}},
		{ID: 2, Name: "", Created: old.Add(time.Second)},
	}
	if err != nil || !slices.EqualFunc(got, want, func(a, b version) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Created.Equal(b.Created) && slices.Equal(a.Tags, b.Tags)
	}) {
		t.Errorf("parseListing = %+v, %v, want %+v", got, err, want)
	}
}
