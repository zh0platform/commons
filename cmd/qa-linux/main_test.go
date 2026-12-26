package main

import (
	"slices"
	"strings"
	"testing"
)

// The qa container never runs without its limits, and its temporary folder is the run's volume at the volume's own
// path on the Docker host, never a folder shared from the host.
func TestTheContainerHasItsLimitsAndItsVolume(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	temp := volume{name: "qa-linux-x", path: "/var/lib/docker/volumes/qa-linux-x/_data"}
	args, err := dockerRun(t.TempDir(), "sha256:image", "", nil, temp, limits{cpus: 3, memoryGiB: 5})
	if err != nil {
		t.Fatal(err)
	}
	options, command, found := strings.Cut(strings.Join(args, "\n"), "\nsha256:image\n")
	if !found || command != "make\nqa" {
		t.Fatalf("the image, then make qa, end the command line: %q", args)
	}
	for option, want := range map[string]string{
		"--cpus": "3", "--memory": "5g", "--volume": temp.name + ":" + temp.path, "--env": "TMPDIR=" + temp.path,
	} {
		if !strings.Contains(options, "\n"+option+"\n"+want+"\n") {
			t.Errorf("docker run lacks %s %s: %q", option, want, args)
		}
	}
	if n := strings.Count(options, "TMPDIR="); n != 1 {
		t.Errorf("TMPDIR is set %d times, want once", n)
	}
}

// Docker reads 0 as no limit, so 0 is refused like a negative value.
func TestLimitsRefuseWhatWouldNotLimit(t *testing.T) {
	refused := []limits{{0, 8}, {-1, 8}, {4, 0}, {4, -1}}
	for _, l := range append(slices.Clone(refused), limits{1, 1}, defaults) {
		if err := l.check(); (err != nil) != slices.Contains(refused, l) {
			t.Errorf("%+v: %v", l, err)
		}
	}
}
