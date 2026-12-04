package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

const ociIndexType = "application/vnd.oci.image.index.v1+json"

// indexTypes are the media types of a list of manifests; an entry declared as one is read to follow it.
var indexTypes = map[string]bool{
	ociIndexType: true,
	"application/vnd.docker.distribution.manifest.list.v2+json": true,
}

var (
	// A release tag is a full commit SHA; a fallback tag carries a subject's referrers (GHCR has no referrers API);
	// every other tag is a stray tag. Each pattern matches the whole tag.
	releaseTag  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	fallbackTag = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`)
	digestForm  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// errGone is what removing a version that is no longer there returns.
var errGone = errors.New("already gone")

// version is one entry of GitHub's listing of the package's versions. Name is the manifest digest.
type version struct {
	ID      int64
	Name    string
	Created time.Time
	Tags    []string
}

// packageStore is the package as retention sees it: GitHub's listing of its versions and their deletion, and the
// registry's tag list and manifests.
type packageStore struct {
	listVersions func() ([]version, error)
	listTags     func() ([]string, error)
	read         func(ref string) ([]byte, error)
	remove       func(version) error
}

// retention decides which versions of an image package may go: those no surviving tag reaches, older than cutoff.
// It keeps the newest keep releases and this run's image whatever their rank.
type retention struct {
	this   string
	keep   int
	cutoff time.Time
	delete bool
}

func fallback(digest string) string { return "sha256-" + strings.TrimPrefix(digest, "sha256:") }

func digestFor(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }

func releasing(v version) bool {
	return len(v.Tags) > 0 && !slices.ContainsFunc(v.Tags, func(t string) bool { return !releaseTag.MatchString(t) })
}

func tagsOf(versions []version) map[string]bool {
	tags := map[string]bool{}
	for _, v := range versions {
		for _, t := range v.Tags {
			tags[t] = true
		}
	}
	return tags
}

func newestFirst(a, b version) int {
	return cmp.Or(b.Created.Compare(a.Created), cmp.Compare(b.ID, a.ID))
}

// run prints the plan and, with delete, carries it out. The error is the line that stopped it; deletions before a
// failed one stay done.
func (r retention) run(store packageStore, log func(string)) error {
	listing, err := store.listVersions()
	if err != nil {
		return fmt.Errorf("retention: %w; nothing deleted", err)
	}
	var valid []version
	seen, listed := map[int64]bool{}, map[string]bool{}
	for _, v := range listing {
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		listed[v.Name] = true
		if digestForm.MatchString(v.Name) {
			valid = append(valid, v)
		} else {
			log(fmt.Sprintf("::warning::retention: version %d is named %q, not a digest; kept", v.ID, v.Name))
		}
	}

	releases := slices.DeleteFunc(slices.Clone(valid), func(v version) bool { return !releasing(v) })
	slices.SortStableFunc(releases, newestFirst)
	retiring := slices.DeleteFunc(slices.Clone(releases[min(r.keep, len(releases)):]), func(v version) bool {
		return !v.Created.Before(r.cutoff) || v.Name == r.this
	})
	retiringTags := tagsOf(retiring)
	retiringIDs := map[int64]bool{}
	for _, v := range retiring {
		retiringIDs[v.ID] = true
	}

	firstTags, err := store.listTags()
	if err != nil {
		return fmt.Errorf("retention: %w; nothing deleted", err)
	}
	w := newWalk(firstTags, store, log)
	// A listed tag the tag list lacks: an incomplete tag list would leave what the tag reaches unwanted and deletable.
	// A parallel run that deleted the version looks the same, so both stop; the rerun's listing no longer has it.
	// Every record counts, repeated ones too.
	var absent []string
	for t := range tagsOf(listing) {
		if !w.tags[t] {
			absent = append(absent, t)
		}
	}
	if len(absent) > 0 {
		slices.Sort(absent)
		return fmt.Errorf("retention: the registry's tag list lacks %s, which GitHub lists; nothing deleted (rerun this job)",
			strings.Join(absent, " "))
	}

	// released: a tag that does not protect what it reaches, because its version may go with it.
	released := func(t string) bool { return retiringTags[t] || fallbackTag.MatchString(t) }
	doomed := func(v version) bool {
		return v.Created.Before(r.cutoff) && !w.wanted[v.Name] &&
			!slices.ContainsFunc(v.Tags, func(t string) bool { return !released(t) })
	}
	// A tag survives unless its version is deleted, and a surviving tag must keep what it reaches: repeat until the
	// set of deletions no longer frees a tag that was not walked yet.
	var going []version
	for roots := w.unwalked(released); len(roots) > 0; {
		for _, t := range roots {
			if err := w.visit(t); err != nil {
				return fmt.Errorf("retention: %w; nothing deleted", err)
			}
		}
		going = slices.DeleteFunc(slices.Clone(valid), func(v version) bool { return !doomed(v) })
		goingTags := tagsOf(going)
		roots = w.unwalked(func(t string) bool { return goingTags[t] })
	}
	if !w.wanted[r.this] {
		return fmt.Errorf("retention: no tag reaches this run's image %s; nothing deleted (rerun this job)", r.this)
	}

	kept := w.printKept()
	for _, p := range w.children[r.this] {
		index, ok := w.digestOf[fallback(p.Digest)]
		if !ok {
			continue
		}
		missing := !listed[index]
		for _, s := range w.children[index] {
			missing = missing || !listed[s.Digest]
		}
		if missing {
			log(fmt.Sprintf("::warning::retention: the SBOM of %s is not in GitHub's listing: "+
				"SBOMs of retired releases would never be deleted", p.Digest))
		}
	}
	log(fmt.Sprintf("retention: kept %d releases (-keep %d)", kept, r.keep))

	secondTags, err := store.listTags()
	if err != nil {
		return fmt.Errorf("retention: %w; nothing deleted", err)
	}
	for _, t := range w.skipped {
		if slices.Contains(secondTags, t) {
			return fmt.Errorf("retention: cannot read %s (its read failed, and the last tag list has it); nothing deleted", t)
		}
	}
	if slices.ContainsFunc(secondTags, func(t string) bool { return !w.tags[t] }) {
		log("::warning::retention: a tag appeared during the run (another writer is active); nothing deleted")
		return nil
	}
	// Retiring releases first, so their tags go before what they reach; each group newest first.
	slices.SortStableFunc(going, func(a, b version) int {
		return cmp.Or(compareBool(retiringIDs[b.ID], retiringIDs[a.ID]), newestFirst(a, b))
	})
	for _, v := range going {
		kind := "untagged"
		switch {
		case retiringIDs[v.ID]:
			kind = "release"
		case len(v.Tags) > 0:
			kind = "tagged"
		}
		line := fmt.Sprintf("%d %s %s", v.ID, kind, v.Name)
		if !r.delete {
			log("retention: would delete " + line)
			continue
		}
		switch err := store.remove(v); {
		case errors.Is(err, errGone):
			log("retention: already gone " + line)
		case err != nil:
			return fmt.Errorf("retention: cannot delete %s (%w); stopped, the next run continues", line, err)
		default:
			log("retention: deleted " + line)
		}
	}
	outcome := "deleted"
	if !r.delete {
		outcome = "to delete"
	}
	log(fmt.Sprintf("retention: %d versions %s", len(going), outcome))
	return nil
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

// child is one entry of an index. Platform is nil when the entry has no platform object.
type child struct {
	Digest    string
	MediaType string
	Platform  *struct{ OS, Architecture string }
}

// childrenOf returns an index's entries, recognised by its manifests list (the media type is optional); a manifest
// without one has none. Anything that does not read as such stops retention: what it reaches would be unknown.
func childrenOf(raw []byte) ([]child, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, errors.New("not a JSON object")
	}
	list, ok := doc["manifests"]
	if !ok {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(list, &entries); err != nil || entries == nil {
		return nil, errors.New("its manifests are not a list")
	}
	children := make([]child, 0, len(entries))
	for _, entry := range entries {
		var e struct {
			Digest    string
			MediaType *string
			Platform  json.RawMessage
		}
		if err := json.Unmarshal(entry, &e); err != nil || !digestForm.MatchString(e.Digest) || e.MediaType == nil {
			return nil, errors.New("its manifests are not descriptors with a digest and a media type")
		}
		c := child{Digest: e.Digest, MediaType: *e.MediaType}
		var p struct{ OS, Architecture string }
		if bytes.HasPrefix(e.Platform, []byte("{")) && json.Unmarshal(e.Platform, &p) == nil {
			c.Platform = &p
		}
		children = append(children, c)
	}
	return children, nil
}

// walk collects what tags reach: their manifests, an index's entries at any depth, and each one's fallback index.
type walk struct {
	tags     map[string]bool // the first tag list
	store    packageStore
	log      func(string)
	wanted   map[string]bool
	visited  map[string]bool
	children map[string][]child
	digestOf map[string]string // tag to the digest of what was read under it
	skipped  []string          // tags whose read failed while a tag list no longer had them
}

func newWalk(tags []string, store packageStore, log func(string)) *walk {
	w := &walk{tags: map[string]bool{}, store: store, log: log, wanted: map[string]bool{}, visited: map[string]bool{},
		children: map[string][]child{}, digestOf: map[string]string{}}
	for _, t := range tags {
		w.tags[t] = true
	}
	return w
}

// unwalked returns, sorted, the tags not visited yet that skip does not exclude.
func (w *walk) unwalked(skip func(string) bool) []string {
	var tags []string
	for t := range w.tags {
		if !w.visited[t] && !skip(t) {
			tags = append(tags, t)
		}
	}
	slices.Sort(tags)
	return tags
}

func (w *walk) visit(tag string) error {
	if w.visited[tag] {
		return nil
	}
	w.visited[tag] = true
	raw, err := w.store.read(tag)
	if err != nil {
		tags, listErr := w.store.listTags()
		if listErr != nil {
			return listErr
		}
		if slices.Contains(tags, tag) {
			return fmt.Errorf("cannot read %s (%w)", tag, err)
		}
		w.log(fmt.Sprintf("retention: skipped %s: it is gone (a parallel run removed it)", tag))
		w.skipped = append(w.skipped, tag)
		return nil
	}
	digest := digestFor(raw)
	w.digestOf[tag] = digest
	return w.reach(digest, raw)
}

// want marks an index entry; one declared as an index is read and followed.
func (w *walk) want(c child) error {
	if !indexTypes[c.MediaType] {
		w.wanted[c.Digest] = true
		return w.followFallback(c.Digest)
	}
	if _, read := w.children[c.Digest]; read {
		return nil
	}
	raw, err := w.store.read(c.Digest)
	if err != nil {
		return fmt.Errorf("cannot read %s (%w)", c.Digest, err)
	}
	return w.reach(c.Digest, raw)
}

// reach marks a digest whose content was read, and what its entries reach. Its children are recorded before they are
// followed, so a cycle ends; a digest marked earlier without being read is followed now.
func (w *walk) reach(digest string, raw []byte) error {
	if _, read := w.children[digest]; read {
		return nil
	}
	w.wanted[digest] = true
	children, err := childrenOf(raw)
	if err != nil {
		return fmt.Errorf("cannot read %s (%w)", digest, err)
	}
	w.children[digest] = children
	for _, c := range children {
		if err := w.want(c); err != nil {
			return err
		}
	}
	return w.followFallback(digest)
}

func (w *walk) followFallback(digest string) error {
	if w.tags[fallback(digest)] {
		return w.visit(fallback(digest))
	}
	return nil
}

// printKept prints each release tag read with its platforms' SBOM state, and each stray tag read; it returns the
// number of distinct releases those release tags point at.
func (w *walk) printKept() int {
	kept := map[string]bool{}
	for _, t := range slices.Sorted(maps.Keys(w.digestOf)) {
		if fallbackTag.MatchString(t) {
			continue
		}
		if !releaseTag.MatchString(t) {
			w.log(fmt.Sprintf("retention: kept %s (not a release tag)", t))
			continue
		}
		kept[w.digestOf[t]] = true
		w.log(fmt.Sprintf("retention: kept %s %s", t, w.sbomStates(w.digestOf[t])))
	}
	return len(kept)
}

// sbomStates names each platform of an index with whether its SBOM was reached: linux/amd64:sbom linux/arm64:no-sbom.
func (w *walk) sbomStates(index string) string {
	var states []string
	for _, p := range w.children[index] {
		if p.Platform == nil {
			continue
		}
		state := "no-sbom"
		if _, ok := w.digestOf[fallback(p.Digest)]; ok {
			state = "sbom"
		}
		states = append(states, p.Platform.OS+"/"+p.Platform.Architecture+":"+state)
	}
	return strings.Join(states, " ")
}

// parseListing reads GitHub's listing, one JSON version per line (gh api --jq '.[]'). Every version needs a positive
// id, a name, an RFC 3339 created_at and a metadata.container object with a tag list (empty when untagged): without
// them its identity, age or tags are unknown, so retention may not start.
func parseListing(raw []byte) ([]version, error) {
	var versions []version
	for i, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var v struct {
			ID        int64
			Name      string
			CreatedAt string `json:"created_at"`
			Metadata  *struct{ Container *struct{ Tags *[]string } }
		}
		if err := json.Unmarshal(line, &v); err != nil {
			return nil, fmt.Errorf("GitHub's listing line %d is not a version (%w)", i+1, err)
		}
		if v.ID <= 0 {
			return nil, fmt.Errorf("GitHub's listing has version at line %d without a valid id", i+1)
		}
		if v.Name == "" {
			return nil, fmt.Errorf("GitHub's listing has version %d without a name", v.ID)
		}
		created, err := time.Parse(time.RFC3339, v.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("GitHub's listing has version %d without a valid created_at", v.ID)
		}
		if v.Metadata == nil || v.Metadata.Container == nil {
			return nil, fmt.Errorf("GitHub's listing has version %d without metadata.container", v.ID)
		}
		if v.Metadata.Container.Tags == nil {
			return nil, fmt.Errorf("GitHub's listing has version %d without metadata.container.tags", v.ID)
		}
		versions = append(versions, version{ID: v.ID, Name: v.Name, Created: created, Tags: *v.Metadata.Container.Tags})
	}
	return versions, nil
}
