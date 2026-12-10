package withdb

import (
	"fmt"
	"io"
	"path/filepath"
	"regexp"
)

// maxRunName is one DNS label, which a run's name, its network's, stays within (maxProject).
const maxRunName = 63

// runName is the form of a run's name (startStack): a Project, the owner tag, the runner's process ID and 8 base32
// characters.
var runName = regexp.MustCompile(`^[a-z][a-z0-9-]*-([0-9a-f]{8})-[0-9]{1,7}-[a-z2-7]{8}$`)

// checkRun accepts a cleanup stage's inputs only for a run of this machine under an absolute, clean temporary folder.
func checkRun(name, temp string) error {
	found := runName.FindStringSubmatch(name)
	switch {
	case found == nil || len(name) > maxRunName:
		return fmt.Errorf("%q is not a run's name", name)
	case found[1] != ownerTag():
		return fmt.Errorf("%s is not a run of this machine", name)
	case !filepath.IsAbs(temp) || filepath.Clean(temp) != temp:
		return fmt.Errorf("the temporary folder %q is not absolute and clean", temp)
	}
	return nil
}

// armingLine is what a runner writes into the liveness pipe before it starts its cleanup process.
func armingLine(name string) string {
	return "withdb-reap:" + name + "\n"
}

// readArming reads the arming line from the liveness pipe and accepts only this run's: a cleanup process that no
// runner armed for its run never acts.
func readArming(r io.Reader, name string) error {
	want := armingLine(name)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != want {
		return fmt.Errorf("the liveness pipe does not arm %s", name)
	}
	return nil
}
