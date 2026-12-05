// Command sbom-retention runs the publish step of a private image: it attaches a CycloneDX SBOM to each platform
// manifest of the index a run pushed, then deletes the package's versions that no surviving tag reaches, keeping the
// newest -keep releases. Run it from the project's top folder, where bin/oras and bin/trivy are; gh comes from PATH:
//
//	go run github.com/zh0platform/commons/cmd/sbom-retention -image ghcr.io/OWNER/NAME \
//	    -package orgs/OWNER/packages/container/NAME -digest sha256:<index digest> [-keep 15] [-delete]
//
// Without -delete it only prints the plan. Exit statuses, lines and preconditions: docs/ci.md, "Publishing: SBOM and
// retention".
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	cycloneDXType = "application/vnd.cyclonedx+json"
	// minKeep: whatever -keep says, the newest three releases stay (the newest, the one before it as the usual
	// rollback target, and one more): a minimum history, not a lookup of what is deployed.
	minKeep = 3
	// minAge: nothing younger is deleted, so a parallel run's push survives until its tags have landed. derived: a
	// push can be untagged for as long as its publish job runs, and docs/ci.md's consumer precondition lets that job
	// run anywhere well under an hour; a shorter value needs a tighter precondition first. Measured beside it, not
	// its basis: first push to final tag at most 26.7 s, the job at most 211 s (one product, n=36, 2026-12-05).
	minAge = time.Hour
	// githubHost: GHCR's packages live on github.com, whatever host gh would pick from GH_HOST, so the versions listed
	// and deleted are those of the package the -image check names.
	githubHost = "github.com"
	// callBound: a gh, oras or trivy call without an answer within it fails. derived: the slowest calls measured in a
	// product's runs (n=11, 2026-12-05) are the listing with its registry reads, 29.7 s together, and one platform's
	// SBOM with its push, 6.3 s; four times the slowest is a hang guard, not a promise to end before the CI job's limit.
	callBound = 2 * time.Minute
	// waitDelay: after a call's deadline kills the tool, how long its pipes may stay open before they are closed.
	// measured 2026-12-05: a killed stand-in released its pipes within 2 ms of the deadline in 50 runs; 5 s leaves a
	// slow host ample room and still ends a call whose child keeps the pipes open.
	waitDelay = 5 * time.Second
)

var (
	// imageForm is a repository without tag or digest: a registry host, then lowercase path segments.
	imageForm    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(:[0-9]+)?(/[a-z0-9._-]+)+$`)
	packageForm  = regexp.MustCompile(`^(orgs|users)/([^/\s]+)/packages/container/([^/\s]+)$`)
	platformName = regexp.MustCompile(`^[a-z0-9]+$`)
)

type options struct {
	image, pkg, digest string
	keep               int
	delete             bool
}

func parseArgs(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("sbom-retention", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.image, "image", "", "")
	flags.StringVar(&o.pkg, "package", "", "")
	flags.StringVar(&o.digest, "digest", "", "")
	flags.IntVar(&o.keep, "keep", 15, "")
	flags.BoolVar(&o.delete, "delete", false, "")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	switch {
	case o.keep < minKeep:
		return o, fmt.Errorf("-keep %d is below the floor of %d releases", o.keep, minKeep)
	case flags.NArg() > 0:
		return o, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case !imageForm.MatchString(o.image):
		return o, fmt.Errorf("-image %q is not a lowercase repository without tag or digest, such as ghcr.io/owner/name", o.image)
	case !packageForm.MatchString(o.pkg):
		return o, fmt.Errorf("-package %q is not orgs/<owner>/packages/container/<name> or users/<owner>/packages/container/<name>", o.pkg)
	case !digestForm.MatchString(o.digest):
		return o, fmt.Errorf("-digest %q is not sha256: and 64 lowercase hex digits", o.digest)
	case o.delete && !samePackage(o.image, o.pkg):
		return o, fmt.Errorf("-image %s and -package %s do not agree: with -delete, retention would walk one package's "+
			"tags and delete in the other; give ghcr.io/<owner>/<name> and its own package", o.image, o.pkg)
	}
	return o, nil
}

// samePackage tells whether the package path names the GHCR repository; GitHub writes a / inside a name as %2F.
func samePackage(image, pkg string) bool {
	m := packageForm.FindStringSubmatch(pkg)
	name := strings.ReplaceAll(strings.ToLower(m[3]), "%2f", "/")
	return image == "ghcr.io/"+strings.ToLower(m[2])+"/"+name
}

// platformsOf applies the platform-list rule to the document -digest names: an index of platform manifests, each with
// a digest and an os and architecture of lowercase letters and digits, no architecture twice.
func platformsOf(ref string, raw []byte) ([]child, error) {
	refuse := func(what string) error {
		return fmt.Errorf("%s is not one multi-platform index (%s): push one index per run, built with --provenance=false",
			ref, what)
	}
	children, err := childrenOf(raw)
	if err != nil {
		return nil, refuse(err.Error())
	}
	if len(children) == 0 {
		return nil, refuse("it lists no manifests")
	}
	seen := map[string]bool{}
	for _, c := range children {
		p := c.Platform
		if p == nil || !platformName.MatchString(p.OS) || !platformName.MatchString(p.Architecture) ||
			p.OS == "unknown" || p.Architecture == "unknown" {
			return nil, refuse("entry " + c.Digest + " has no plain os and architecture")
		}
		if seen[p.Architecture] {
			return nil, refuse("architecture " + p.Architecture + " appears twice")
		}
		seen[p.Architecture] = true
	}
	return children, nil
}

// describes is the SBOM content check: a CycloneDX document of the platform manifest that lists its Go modules and
// Debian packages, so an SBOM of the wrong image or of the base image alone is never attached.
func describes(raw []byte, platform string) bool {
	var bom struct {
		BOMFormat string `json:"bomFormat"`
		Metadata  struct {
			Component struct {
				BOMRef string `json:"bom-ref"`
			}
		}
		Components []struct{ Purl string }
	}
	if json.Unmarshal(raw, &bom) != nil || bom.BOMFormat != "CycloneDX" || !strings.Contains(bom.Metadata.Component.BOMRef, platform) {
		return false
	}
	var golang, deb bool
	for _, c := range bom.Components {
		golang = golang || strings.HasPrefix(c.Purl, "pkg:golang/")
		deb = deb || strings.HasPrefix(c.Purl, "pkg:deb/")
	}
	return golang && deb
}

// finish prints retention's stop line and, last, the platforms without an SBOM; it returns the exit status.
func finish(failed []string, retentionErr error, log func(string)) int {
	status := 0
	if retentionErr != nil {
		log(retentionErr.Error())
		status = 1
	}
	if len(failed) > 0 {
		log(fmt.Sprintf("sbom: no SBOM attached for %s (rerun this job)", strings.Join(failed, " ")))
		status = 1
	}
	return status
}

// tools are the paths of ORAS, Trivy and gh, and the folder for the SBOM files.
type tools struct {
	oras, trivy, gh, temp string
	bound                 time.Duration // each call's deadline: callBound
}

// run runs a tool in dir and returns its standard output. A failure is "<command> failed (<detail>)", wrapping the detail:
// "no answer within <bound>" when the deadline fired, whatever the tool printed before, else the tool's standard
// error, or how it ended. The error text appears only in the line that reports it.
func (t tools) run(dir, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), t.bound)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.WaitDelay = dir, waitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		detail := errors.New(cmp.Or(strings.TrimSpace(stderr.String()), err.Error()))
		if ctx.Err() != nil {
			detail = fmt.Errorf("no answer within %v", t.bound)
		}
		return nil, fmt.Errorf("%s %s failed (%w)", filepath.Base(name), strings.Join(args, " "), detail)
	}
	return out, nil
}

// attachSBOM gives the platform manifest p of image an SBOM unless it has one. A failed lookup counts as a failure, not
// as no SBOM: an unconfirmed absence would attach a second one.
func (t tools) attachSBOM(image string, p child, log func(string)) error {
	subject := image + "@" + p.Digest
	out, err := t.run("", t.oras, "discover", "--distribution-spec", "v1.1-referrers-tag", "--artifact-type", cycloneDXType,
		"--format", "json", subject)
	if err != nil {
		return err
	}
	found, err := referrersOf(out)
	if err != nil {
		return fmt.Errorf("oras discover %s printed no referrers list (%w)", subject, err)
	}
	if len(found) > 0 {
		log(fmt.Sprintf("sbom: %s already has %s", p.Digest, strings.Join(found, " ")))
		return nil
	}
	file := "sbom-" + p.Platform.Architecture + ".cdx.json"
	path := filepath.Join(t.temp, file)
	if _, err := t.run("", t.trivy, "image", "--image-src", "remote", "--format", "cyclonedx", "--config", "",
		"--disable-telemetry", "--skip-version-check", "--quiet", "--output", path, subject); err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !describes(raw, p.Digest) {
		return fmt.Errorf("%s does not describe %s with its Go modules and Debian packages", path, p.Digest)
	}
	// From inside the folder with the bare name, so the layer's title is the file name and not a path.
	out, err = t.run(t.temp, t.oras, "attach", "--distribution-spec", "v1.1-referrers-tag", "--artifact-type",
		cycloneDXType, "--format", "go-template", "--template", "{{.digest}}", subject, file+":"+cycloneDXType)
	if err != nil {
		return err
	}
	log(fmt.Sprintf("sbom: attached %s to %s (%s/%s)", strings.TrimSpace(string(out)), p.Digest, p.Platform.OS,
		p.Platform.Architecture))
	return nil
}

// referrersOf reads the digests oras discover --format json lists; a null list is none. Any other shape is an error, so
// an SBOM that may exist is never taken as absent.
func referrersOf(out []byte) ([]string, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	list, ok := doc["referrers"]
	if !ok {
		return nil, errors.New("no referrers key")
	}
	var referrers []struct{ Digest string }
	if err := json.Unmarshal(list, &referrers); err != nil {
		return nil, err
	}
	var digests []string
	for _, r := range referrers {
		if !digestForm.MatchString(r.Digest) {
			return nil, errors.New("a referrer without a digest")
		}
		digests = append(digests, r.Digest)
	}
	return digests, nil
}

// store is the package as retention reads and changes it, through ORAS and gh.
func (t tools) store(image, pkg string) packageStore {
	return packageStore{
		listVersions: func() ([]version, error) {
			out, err := t.run("", t.gh, "api", "--hostname", githubHost, "--paginate", pkg+"/versions?per_page=100", "--jq", ".[]")
			if err != nil {
				return nil, err
			}
			return parseListing(out)
		},
		listTags: func() ([]string, error) {
			out, err := t.run("", t.oras, "repo", "tags", image)
			return strings.Fields(string(out)), err
		},
		// Retention quotes a failed read or delete as the tool's own error text.
		read: func(ref string) ([]byte, error) {
			target := image + ":" + ref
			if digestForm.MatchString(ref) {
				target = image + "@" + ref
			}
			out, err := t.run("", t.oras, "manifest", "fetch", target)
			return out, errors.Unwrap(err)
		},
		remove: func(v version) error {
			_, err := t.run("", t.gh, "api", "--hostname", githubHost, "-X", "DELETE", pkg+"/versions/"+strconv.FormatInt(v.ID, 10), "--silent")
			if err = errors.Unwrap(err); err != nil && strings.Contains(err.Error(), "(HTTP 404)") {
				return errGone
			}
			return err
		},
	}
}

// findTools resolves bin/oras and bin/trivy in the working directory, gh on PATH, and RUNNER_TEMP.
func findTools() (tools, error) {
	t := tools{bound: callBound}
	for _, tool := range []struct {
		path *string
		name string
	}{{&t.oras, "bin/oras"}, {&t.trivy, "bin/trivy"}} {
		abs, err := filepath.Abs(tool.name)
		if err != nil {
			return t, err
		}
		if _, err := exec.LookPath(abs); err != nil {
			return t, fmt.Errorf("%s is not an executable file: run this from the project's top folder after installing it", tool.name)
		}
		*tool.path = abs
	}
	var err error
	if t.gh, err = exec.LookPath("gh"); err != nil {
		return t, errors.New("gh is not on PATH")
	}
	t.temp = os.Getenv("RUNNER_TEMP")
	if info, err := os.Stat(t.temp); t.temp == "" || err != nil || !info.IsDir() {
		return t, fmt.Errorf("RUNNER_TEMP %q is not an existing folder for the SBOM files", t.temp)
	}
	return t, nil
}

const usage = "usage: sbom-retention -image <repository> -package <API path> -digest sha256:<hex> [-keep N, 3 or more] [-delete]"

// start does everything before the first change: the flags, the tools, and the index with the platform-list rule.
// Its error means status 2.
func start(args []string) (options, tools, packageStore, []child, error) {
	o, err := parseArgs(args)
	if err != nil {
		return o, tools{}, packageStore{}, nil, fmt.Errorf("%w\n%s", err, usage)
	}
	t, err := findTools()
	if err != nil {
		return o, t, packageStore{}, nil, err
	}
	store := t.store(o.image, o.pkg)
	raw, err := store.read(o.digest)
	if err != nil {
		return o, t, store, nil, fmt.Errorf("cannot read %s@%s (%w)", o.image, o.digest, err)
	}
	platforms, err := platformsOf(o.image+"@"+o.digest, raw)
	return o, t, store, platforms, err
}

func main() {
	o, t, store, platforms, err := start(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sbom-retention:", err)
		os.Exit(2)
	}
	log := func(line string) { _, _ = fmt.Fprintln(os.Stdout, line) } // nowhere left to report a lost line
	var failed []string
	for _, p := range platforms {
		if err := t.attachSBOM(o.image, p, log); err != nil {
			log("sbom: " + err.Error())
			failed = append(failed, p.Platform.OS+"/"+p.Platform.Architecture)
		}
	}
	plan := retention{this: o.digest, keep: o.keep, cutoff: time.Now().Add(-minAge).Truncate(time.Second), delete: o.delete}
	os.Exit(finish(failed, plan.run(store, log), log))
}
