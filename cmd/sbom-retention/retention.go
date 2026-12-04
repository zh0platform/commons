package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// version is one entry of GitHub's listing of the package's versions. Name is the manifest digest, or "" when the
// listing gave none.
type version struct {
	ID      int64
	Name    string
	Created time.Time
	Tags    []string
}

// packageStore is the package as retention sees it: the registry's tag list and manifests, and GitHub's deletion of
// a version.
type packageStore struct {
	listTags func() ([]string, error)
	read     func(ref string) ([]byte, error)
	remove   func(version) error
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

func releasing(v version) bool {
	return len(v.Tags) > 0 && !slices.ContainsFunc(v.Tags, func(t string) bool { return !releaseTag.MatchString(t) })
}

// run prints the plan and, with delete, carries it out. The error is the line that stopped it; deletions before a
// failed one stay done.
func (r retention) run(listing []version, store packageStore, log func(string)) error {
	var versions []version
	seen := map[int64]bool{}
	for _, v := range listing {
		if !seen[v.ID] {
			seen[v.ID] = true
			versions = append(versions, v)
		}
	}
	var valid []version
	for _, v := range versions {
		if digestForm.MatchString(v.Name) {
			valid = append(valid, v)
		} else {
			log(fmt.Sprintf("::warning::retention: version %d is named %q, not a digest; kept", v.ID, v.Name))
		}
	}

	releases := slices.DeleteFunc(slices.Clone(valid), func(v version) bool { return !releasing(v) })
	slices.SortStableFunc(releases, newestFirst)
	retiringIDs, retiringTags := map[int64]bool{}, map[string]bool{}
	for _, v := range releases[min(r.keep, len(releases)):] {
		if v.Created.Before(r.cutoff) && v.Name != r.this {
			retiringIDs[v.ID] = true
			for _, t := range v.Tags {
				retiringTags[t] = true
			}
		}
	}

	firstTags, err := store.listTags()
	if err != nil {
		return fmt.Errorf("retention: %w; nothing deleted", err)
	}
	// A listed tag the tag list lacks: an incomplete tag list would leave what the tag reaches unwanted and deletable.
	// A parallel run that deleted the version looks the same, so both stop; the rerun's listing no longer has it.
	// Every record counts, repeated ones too.
	var absent []string
	for _, v := range listing {
		for _, t := range v.Tags {
			if !slices.Contains(firstTags, t) && !slices.Contains(absent, t) {
				absent = append(absent, t)
			}
		}
	}
	if len(absent) > 0 {
		slices.Sort(absent)
		return fmt.Errorf("retention: the registry's tag list lacks %s, which GitHub lists; nothing deleted (rerun this job)",
			strings.Join(absent, " "))
	}

	w := newWalk(firstTags, store, log)
	doomed := func(v version) bool {
		return v.Created.Before(r.cutoff) && !w.wanted[v.Name] &&
			!slices.ContainsFunc(v.Tags, func(t string) bool { return !retiringTags[t] && !fallbackTag.MatchString(t) })
	}
	// A tag survives unless its version is deleted, and a surviving tag must keep what it reaches: repeat until the
	// set of deletions no longer frees a tag that was not walked yet.
	var roots []string
	for t := range w.tags {
		if !retiringTags[t] && !fallbackTag.MatchString(t) {
			roots = append(roots, t)
		}
	}
	var going []version
	for len(roots) > 0 {
		slices.Sort(roots)
		for _, t := range roots {
			if err := w.visit(t); err != nil {
				return fmt.Errorf("retention: %w; nothing deleted", err)
			}
		}
		going = slices.DeleteFunc(slices.Clone(valid), func(v version) bool { return !doomed(v) })
		goingTags := map[string]bool{}
		for _, v := range going {
			for _, t := range v.Tags {
				goingTags[t] = true
			}
		}
		roots = roots[:0]
		for t := range w.tags {
			if !goingTags[t] && !w.visited[t] {
				roots = append(roots, t)
			}
		}
	}
	if !w.wanted[r.this] {
		return fmt.Errorf("retention: no tag reaches this run's image %s; nothing deleted (rerun this job)", r.this)
	}

	w.printKept(log)
	listed := map[string]bool{}
	for _, v := range versions {
		listed[v.Name] = true
	}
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
	kept := map[string]bool{}
	for t, d := range w.digestOf {
		if releaseTag.MatchString(t) {
			kept[d] = true
		}
	}
	log(fmt.Sprintf("retention: kept %d releases (-keep %d)", len(kept), r.keep))

	secondTags, err := store.listTags()
	if err != nil {
		return fmt.Errorf("retention: %w; nothing deleted", err)
	}
	if slices.ContainsFunc(secondTags, func(t string) bool { return !w.tags[t] }) {
		log("::warning::retention: a tag appeared during the run (another writer is active); nothing deleted")
		return nil
	}
	slices.SortStableFunc(going, func(a, b version) int {
		if retiringIDs[a.ID] != retiringIDs[b.ID] {
			if retiringIDs[a.ID] {
				return -1
			}
			return 1
		}
		return newestFirst(a, b)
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
			log(fmt.Sprintf("retention: would delete %s", line))
			continue
		}
		switch err := store.remove(v); {
		case errors.Is(err, errGone):
			log(fmt.Sprintf("retention: already gone %s", line))
		case err != nil:
			return fmt.Errorf("retention: cannot delete %s (%w); stopped, the next run continues", line, err)
		default:
			log(fmt.Sprintf("retention: deleted %s", line))
		}
	}
	if r.delete {
		log(fmt.Sprintf("retention: %d versions deleted", len(going)))
	} else {
		log(fmt.Sprintf("retention: %d versions to delete", len(going)))
	}
	return nil
}

func newestFirst(a, b version) int {
	if c := b.Created.Compare(a.Created); c != 0 {
		return c
	}
	return cmp.Compare(b.ID, a.ID)
}

// child is one entry of an index. Platform is nil when the entry has no platform object.
type child struct {
	Digest    string
	MediaType string
	Platform  *struct{ OS, Architecture string }
}

// childrenOf returns an index's entries, recognised by its manifests list (the media type is optional); a manifest
// without one has none. Anything that does not read as such stops retention: what it reaches would be unknown.
func childrenOf(ref string, raw []byte) ([]child, error) {
	malformed := func(what string) error { return fmt.Errorf("cannot read %s (%s)", ref, what) }
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, malformed("not a JSON object")
	}
	list, ok := doc["manifests"]
	if !ok {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(list, &entries); err != nil || entries == nil {
		return nil, malformed("its manifests are not a list")
	}
	children := make([]child, 0, len(entries))
	for _, entry := range entries {
		var e struct {
			Digest    *string
			MediaType *string
			Platform  json.RawMessage
		}
		if err := json.Unmarshal(entry, &e); err != nil || e.Digest == nil || !digestForm.MatchString(*e.Digest) || e.MediaType == nil {
			return nil, malformed("its manifests are not descriptors with a digest and a media type")
		}
		c := child{Digest: *e.Digest, MediaType: *e.MediaType}
		var p struct{ OS, Architecture string }
		if json.Unmarshal(e.Platform, &p) == nil && strings.HasPrefix(string(e.Platform), "{") {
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
}

func newWalk(tags []string, store packageStore, log func(string)) *walk {
	w := &walk{tags: map[string]bool{}, store: store, log: log, wanted: map[string]bool{}, visited: map[string]bool{},
		children: map[string][]child{}, digestOf: map[string]string{}}
	for _, t := range tags {
		w.tags[t] = true
	}
	return w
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
		return nil
	}
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	w.digestOf[tag] = digest
	return w.reach(digest, raw)
}

// want marks an index entry; one declared as an index is read and followed.
func (w *walk) want(c child) error {
	if w.wanted[c.Digest] {
		return nil
	}
	if !indexTypes[c.MediaType] {
		w.wanted[c.Digest] = true
		return w.followFallback(c.Digest)
	}
	raw, err := w.store.read(c.Digest)
	if err != nil {
		return fmt.Errorf("cannot read %s (%w)", c.Digest, err)
	}
	return w.reach(c.Digest, raw)
}

// reach marks a digest whose content was read, and what its entries reach.
func (w *walk) reach(digest string, raw []byte) error {
	if w.wanted[digest] {
		return nil
	}
	w.wanted[digest] = true
	children, err := childrenOf(digest, raw)
	if err != nil {
		return err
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

// printKept prints each release tag read with its platforms' SBOM state, and each stray tag read.
func (w *walk) printKept(log func(string)) {
	tags := make([]string, 0, len(w.digestOf))
	for t := range w.digestOf {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	for _, t := range tags {
		switch {
		case releaseTag.MatchString(t):
			var platforms []string
			for _, p := range w.children[w.digestOf[t]] {
				if p.Platform == nil {
					continue
				}
				state := "no-sbom"
				if _, ok := w.digestOf[fallback(p.Digest)]; ok {
					state = "sbom"
				}
				platforms = append(platforms, p.Platform.OS+"/"+p.Platform.Architecture+":"+state)
			}
			log(fmt.Sprintf("retention: kept %s %s", t, strings.Join(platforms, " ")))
		case !fallbackTag.MatchString(t):
			log(fmt.Sprintf("retention: kept %s (not a release tag)", t))
		}
	}
}

// parseListing reads GitHub's listing, one JSON version per line (gh api --jq '.[]'). Every version needs a positive
// id and an RFC 3339 created_at: without them its age and identity are unknown, so retention may not start. A missing
// or null name or tag list reads as no name or no tags.
func parseListing(raw []byte) ([]version, error) {
	var versions []version
	for i, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var v struct {
			ID        int64
			Name      *string
			CreatedAt string `json:"created_at"`
			Metadata  struct{ Container struct{ Tags []string } }
		}
		if err := json.Unmarshal(line, &v); err != nil {
			return nil, fmt.Errorf("GitHub's listing line %d is not a JSON object", i+1)
		}
		if v.ID <= 0 {
			return nil, fmt.Errorf("GitHub's listing has version at line %d without a valid id", i+1)
		}
		created, err := time.Parse(time.RFC3339, v.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("GitHub's listing has version %d without a valid created_at", v.ID)
		}
		name := ""
		if v.Name != nil {
			name = *v.Name
		}
		versions = append(versions, version{ID: v.ID, Name: name, Created: created, Tags: v.Metadata.Container.Tags})
	}
	return versions, nil
}
