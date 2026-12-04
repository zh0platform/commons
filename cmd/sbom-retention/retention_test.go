package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const manifestType = "application/vnd.oci.image.manifest.v1+json"

var (
	cutoff = time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	aged   = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	young  = time.Date(2026, 12, 3, 11, 30, 0, 0, time.UTC)
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// referrersTag is the tag ORAS gives a subject's referrers where the registry has no referrers API.
func referrersTag(digest string) string { return "sha256-" + strings.TrimPrefix(digest, "sha256:") }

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
	relistMisses string // its read fails, and the tag list right after it omits it
	missPending  bool
	relistFails  bool // the second tag list, the re-list after a failed read, fails
	failDelete   map[string]error
	listedTwice  map[string]bool
	listedAs     map[string]string // a second record of the version with this name carries the other name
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
		vanishOnRead: map[string]bool{}, failDelete: map[string]error{}, listedTwice: map[string]bool{}, listedAs: map[string]string{},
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
	digest := "sha256:" + sha(string(raw))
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
		created, referrersTag(subject))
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
		if name, ok := r.listedAs[v.Name]; ok {
			v.Name = name
			out = append(out, v)
		}
	}
	return out
}

func (r *fakeRegistry) listTags() ([]string, error) {
	r.tagReads++
	if r.relistFails && r.tagReads == 2 {
		return nil, errors.New("oras: tag list failed")
	}
	var out []string
	for tag := range r.tags {
		if !r.hidden[tag] && (!r.missPending || tag != r.relistMisses) {
			out = append(out, tag)
		}
	}
	r.missPending = false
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
	if ref == r.relistMisses {
		r.missPending = true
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
	if err := r.failDelete[v.Name]; err != nil {
		return err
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
	store := packageStore{
		listVersions: func() ([]version, error) { return listing, nil },
		listTags:     r.listTags, read: r.read, remove: r.remove,
	}
	err := plan.run(store, func(line string) { lines = append(lines, line) })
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
		tag := referrersTag(digest)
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
			assertGone(t, reg, append(old, this), old[:1])
			if len(reg.deleted) != 7 { // index, 2 platforms, 2 fallback indexes, 2 SBOMs
				t.Errorf("deleted %d versions, want 7: %q", len(reg.deleted), log)
			}
			assertLines(t, log, fmt.Sprintf("retention: kept %d releases (-keep %d)", keep, keep),
				"retention: kept "+commitTag("c01")+" linux/amd64:sbom linux/arm64:sbom")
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
	assertGone(t, reg, old[5:6], nil)
	assertLines(t, log, "retention: kept 16 releases (-keep 15)") // the 15 listed and the unlisted one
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
		old = append(old, reg.release(fmt.Sprintf("t%02d", i), aged, true, ociIndexType))
	}
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, old, old[:1])
}

// assertLines checks that each wanted line was printed.
func assertLines(t *testing.T, log []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(log, w) {
			t.Errorf("no line %q in %q", w, log)
		}
	}
}

// assertGone checks which of the given versions are gone.
func assertGone(t *testing.T, reg *fakeRegistry, versions, want []string) {
	t.Helper()
	var gone []string
	for _, d := range versions {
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
	assertLines(t, log, "retention: kept latest (not a release tag)")
}

func TestNestedIndexIsFollowed(t *testing.T) {
	// Each entry type is one outer index under its own tag, "0", "1", ...: those sort first, so the entries are
	// met in this order and before the inner index's own release tag is read.
	for _, tc := range []struct {
		name        string
		entryTypes  []string
		innerTagged bool
	}{
		{"declared as an index", []string{ociIndexType}, false},
		{"also tagged, met first under a manifest entry", []string{manifestType}, true},
		{"met under a manifest entry, then under an index entry", []string{manifestType, ociIndexType}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := registry(t)
			inner := reg.release("inner", aged, true, ociIndexType)
			if !tc.innerTagged {
				delete(reg.tags, commitTag("inner"))
				reg.versions[len(reg.versions)-1].Tags = nil
			}
			for i, entryType := range tc.entryTypes {
				reg.put(descriptor{"mediaType": ociIndexType, "manifests": []descriptor{{"mediaType": entryType, "digest": inner}}},
					aged, strconv.Itoa(i))
			}
			log, err := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
			if err != nil || len(reg.deleted) > 0 {
				t.Errorf("run = %v, deleted %q: %q", err, reg.deleted, log)
			}
		})
	}
}

func TestSurvivingFallbackTagKeepsItsSBOM(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	index := reg.tags[referrersTag(reg.platformsOf(old[0])[0])]
	reg.unlisted[index] = true
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, []string{index}, nil)
}

func TestYoungFallbackIndexOfARetiredPlatformKeepsItsSBOM(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, false)
	index := reg.attach(reg.platformsOf(old[0])[0], young)
	sbom := reg.platformsOf(index)[0]
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, []string{index, sbom}, nil)
}

func TestFailedReadWhoseTagIsGoneIsSkipped(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	reg.vanishOnRead[commitTag("c05")] = true
	reg.vanishOnRead[referrersTag(reg.platformsOf(old[6])[0])] = true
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
	assertLines(t, log, "retention: kept "+commitTag("c06")+" linux/amd64:no-sbom linux/arm64:sbom")
}

func TestFailedReadWhoseTagIsPresentStops(t *testing.T) {
	cannotRead := func(ref string) string { return "retention: cannot read " + ref + " (" }
	// Each case breaks one read and returns the start of the stop line.
	for _, tc := range []struct {
		name      string
		breakRead func(reg *fakeRegistry, old []string, inner string) string
	}{
		{"tag", func(reg *fakeRegistry, _ []string, _ string) string {
			return cannotRead(failRead(reg, commitTag("c05")))
		}},
		{"index under an index", func(reg *fakeRegistry, _ []string, inner string) string { return cannotRead(failRead(reg, inner)) }},
		{"tag the next tag list misses", func(reg *fakeRegistry, _ []string, _ string) string {
			reg.relistMisses = commitTag("c05")
			return cannotRead(reg.relistMisses) + "its read failed, and the last tag list has it); nothing deleted"
		}},
		{"tag whose re-list fails", func(reg *fakeRegistry, _ []string, _ string) string {
			failRead(reg, commitTag("c05"))
			reg.relistFails = true
			return "retention: oras: tag list failed; nothing deleted"
		}},
		// The tag "0" sorts first, so the platform is read under it before its release reaches it.
		{"fallback tag of a manifest read under a tag", func(reg *fakeRegistry, old []string, _ string) string {
			platform := reg.platformsOf(old[10])[0]
			reg.tags["0"] = platform
			return cannotRead(failRead(reg, referrersTag(platform)))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := registry(t)
			old := reg.releases(16, true)
			inner := reg.put(descriptor{"mediaType": ociIndexType, "manifests": []any{}}, aged)
			reg.put(descriptor{"mediaType": ociIndexType, "manifests": []descriptor{{"mediaType": ociIndexType, "digest": inner}}},
				aged, "outer")
			stop := tc.breakRead(reg, old, inner)
			log, err := reg.run(old[15], 15, true)
			if err == nil || len(reg.deleted) > 0 {
				t.Errorf("run = %v, deleted %q, want a stop and nothing deleted", err, reg.deleted)
			}
			if last := log[len(log)-1]; !strings.HasPrefix(last, stop) {
				t.Errorf("last line %q", last)
			}
		})
	}
}

func failRead(reg *fakeRegistry, ref string) string {
	reg.failRead[ref] = true
	return ref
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
			reg.put(doc, aged, "odd")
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
	assertLines(t, log, "retention: kept "+commitTag("bare")+" linux/amd64:sbom linux/arm64:sbom")
	assertGone(t, reg, old[2:3], old[2:3])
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
			reg.hidden[referrersTag(reg.platformsOf(old[5])[0])] = true
			return old[15]
		}},
		{"this run unlisted", func(reg *fakeRegistry, old []string) string {
			this := reg.release("this", aged, true, ociIndexType)
			reg.unlisted[this] = true
			reg.hidden[commitTag("this")] = true
			return this
		}},
		{"tag only on a repeated record", func(reg *fakeRegistry, old []string) string {
			reg.put(descriptor{"odd": 1}, aged, "odd")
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
	assertGone(t, reg, old[:2], old[1:2]) // this run's image old[0] stays
}

func TestVersionWhoseNameIsNotADigestIsKeptWithAWarning(t *testing.T) {
	reg := registry(t)
	reg.put(descriptor{"odd": 1}, aged)
	reg.versions[len(reg.versions)-1].Name = "odd"
	log, err := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing", err, reg.deleted)
	}
	assertLines(t, log, `::warning::retention: version 1 is named "odd", not a digest; kept`)
}

func TestUnreferencedOldVersionsGoAndYoungOnesStay(t *testing.T) {
	reg := registry(t)
	orphan := reg.put(descriptor{"orphan": 1}, aged)
	youngOne := reg.put(descriptor{"young": 1}, young)
	loose := reg.attach("sha256:"+strings.Repeat("0", 64), aged)
	_, _ = reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	assertGone(t, reg, []string{youngOne, orphan, loose}, []string{orphan, loose})
	if len(reg.deleted) != 3 { // the orphan, the orphaned fallback index and its SBOM
		t.Errorf("deleted %q, want 3 versions", reg.deleted)
	}
}

func TestLegacyReleaseWithoutSBOMsIsKept(t *testing.T) {
	reg := registry(t)
	legacy := reg.release("legacy", aged, false, ociIndexType)
	log, err := reg.run(reg.release("new", young, true, ociIndexType), 15, true)
	if err != nil || len(reg.deleted) > 0 {
		t.Errorf("run = %v, deleted %q, want nil and nothing", err, reg.deleted)
	}
	assertLines(t, log, "retention: kept "+commitTag("legacy")+" linux/amd64:no-sbom linux/arm64:no-sbom")
	assertGone(t, reg, []string{legacy}, nil)
}

func TestPlatformSharedByKeptAndRetiredReleaseIsKept(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	var shared []descriptor
	for _, p := range reg.platformsOf(old[0]) {
		shared = append(shared, descriptor{"mediaType": manifestType, "digest": p})
	}
	reg.put(descriptor{"mediaType": ociIndexType, "manifests": shared, "x": 1}, aged, commitTag("share"))
	_, _ = reg.run(old[15], 15, true)
	assertGone(t, reg, old[:1], old[:1])
}

func TestDelete404IsDoneAndOtherFailureStops(t *testing.T) {
	reg := registry(t)
	old := reg.releases(17, true)
	reg.failDelete[old[1]] = errGone // retired releases go newest first: old[1], then old[0]
	reg.failDelete[old[0]] = errors.New("server error")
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
	missing := reg.tags[referrersTag(reg.platformsOf(this)[0])]
	reg.unlisted[missing] = true
	reg.listedAs[this] = missing // a repeated record counts once, under its first name
	log, err := reg.run(this, 15, true)
	if err != nil {
		t.Fatal(log)
	}
	warnings := slices.DeleteFunc(slices.Clone(log), func(l string) bool {
		return !strings.HasPrefix(l, "::warning::retention: the SBOM of")
	})
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "::warning::retention: the SBOM of "+reg.platformsOf(this)[0]+" is not in GitHub's listing") {
		t.Errorf("SBOM warnings %q, want one for %s only", warnings, reg.platformsOf(this)[0])
	}
}

func TestPlanOnlyNeverCallsTheDeleter(t *testing.T) {
	reg := registry(t)
	old := reg.releases(16, true)
	log, err := reg.run(old[15], 15, false)
	if err != nil || len(reg.attempts) > 0 {
		t.Errorf("run = %v, delete attempts %q, want nil and none", err, reg.attempts)
	}
	var kinds []string // the retired release's index, then each platform after its SBOM's fallback tag
	for _, l := range log {
		if f := strings.Fields(l); len(f) == 6 && f[1] == "would" {
			kinds = append(kinds, f[4])
		}
	}
	if want := []string{"release", "tagged", "untagged", "untagged", "tagged", "untagged", "untagged"}; !slices.Equal(kinds, want) {
		t.Errorf("kinds %q, want %q", kinds, want)
	}
	if last := log[len(log)-1]; last != "retention: 7 versions to delete" {
		t.Errorf("last line %q, want the plan's count", last)
	}
}

func TestListingWithoutRequiredFieldsStops(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct{ name, line, want string }{
		{"no creation time", `{"id": 7, "name": "` + digest + `"}`, "GitHub's listing has version 7 without a valid created_at"},
		{"unparseable creation time", `{"id": 7, "name": "` + digest + `", "created_at": "yesterday"}`,
			"GitHub's listing has version 7 without a valid created_at"},
		{"no id", `{"name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z"}`,
			"GitHub's listing has version at line 1 without a valid id"},
		{"id zero", `{"id": 0, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z"}`,
			"GitHub's listing has version at line 1 without a valid id"},
		{"no name", `{"id": 7, "created_at": "2026-12-01T00:00:00Z"}`, "GitHub's listing has version 7 without a name"},
		{"name null", `{"id": 7, "name": null, "created_at": "2026-12-01T00:00:00Z"}`,
			"GitHub's listing has version 7 without a name"},
		{"not JSON", `{"id": 7`, "GitHub's listing line 1 is not a version"},
		{"metadata not an object", `{"id": 7, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": "x"}`,
			"GitHub's listing line 1 is not a version"},
		{"metadata null", `{"id": 7, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": null}`,
			"GitHub's listing has version 7 without metadata.container"},
		{"container null", `{"id": 7, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": {"container": null}}`,
			"GitHub's listing has version 7 without metadata.container"},
		{"tags missing", `{"id": 7, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": {"container": {}}}`,
			"GitHub's listing has version 7 without metadata.container.tags"},
		{"tags null", `{"id": 7, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": {"container": {"tags": null}}}`,
			"GitHub's listing has version 7 without metadata.container.tags"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseListing([]byte(tc.line + "\n")); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("parseListing(%s) = %v, want %q", tc.line, err, tc.want)
			}
		})
	}
}

func TestListingReadsTagsAndNames(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	got, err := parseListing([]byte(`{"id": 1, "name": "` + digest + `", "created_at": "2026-12-01T00:00:00Z", "metadata": {"container": {"tags": ["x"]}}}
{"id": 2, "name": "latest", "created_at": "2026-12-01T00:00:01Z", "metadata": {"container": {"tags": []}}}
`))
	want := []version{
		{ID: 1, Name: digest, Created: aged, Tags: []string{"x"}},
		{ID: 2, Name: "latest", Created: aged.Add(time.Second), Tags: []string{}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseListing = %+v, %v, want %+v", got, err, want)
	}
}
