// Command qa-linux runs the repository's `make qa` in a linux/arm64 container of its Go image on the developer's
// machine, the local Linux run before a push, and writes a run record. Run it from the repository's top folder:
//
//	go run github.com/zh0platform/commons/cmd/qa-linux -image golang:<version>-<os>@sha256:<digest> -records <folder>
//
// The image must be pinned by digest and carry the Go minor version of go.mod's go line. The command adds the Docker
// CLI (Dockerfile) and runs qa with the host's Docker socket, so withdb's and Compose's services start beside the qa
// container, and a repository's own images build through the same socket. A withdb runner in the qa container attaches
// it to its run's network and hands out its services' addresses by name there (withdb.Address). Paths stay the host's: the
// checkout, its Git folder, the workspace file GOWORK names and its modules are mounted where they are on the host, so
// a bind mount in a Compose file names a path the Docker host has. The temporary folder (TMPDIR) is a volume of the
// run, removed after it and mounted at its own path on the Docker host, for the same reason: on a folder Docker Desktop
// shares from macOS, a file opened after another process locked it gets the lock too. The host's Go module and build caches and its user cache folder (XDG_CACHE_HOME,
// otherwise ~/.cache) are mounted the same way; the repository's bin/ is bin/linux-arm64/ inside, so the host's tools
// and the container's never replace each other.
//
// The qa container gets 4 CPUs and 8 GiB of memory; -cpus and -memory-gib set others. The services beside it have the
// limits their Compose files give.
//
// The record, <UTC time>-<short commit>-qa-linux.txt in the records folder with the output beside it as .log, names
// the commit, each dirty path with its content, the command, the limits, its exit status, go test's counts, the
// duration and the image; its result is pass only for exit status 0, no failure counted, at least one package tested and a clean tree
// that stayed as it was until qa ended.
// The command exits with qa's status, 1 when it could not run qa or write the record, 2 for a usage error.
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const platform = "linux/arm64"

var qaCommand = []string{"make", "qa"}

//go:embed Dockerfile
var dockerfile string

func main() {
	image := flag.String("image", "", "the repository's Go image, pinned by digest (name:tag@sha256:...)")
	records := flag.String("records", "", "the repository's ignored folder for run records, relative to its top")
	l := defaults
	flag.IntVar(&l.cpus, "cpus", l.cpus, "the qa container's CPUs")
	flag.IntVar(&l.memoryGiB, "memory-gib", l.memoryGiB, "the qa container's memory in GiB")
	flag.Parse()
	if *image == "" || *records == "" || flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "qa-linux: give both -image (name:tag@sha256:<digest>) and -records, and no other argument")
		flag.Usage()
		os.Exit(2)
	}
	if err := l.check(); err != nil {
		fmt.Fprintln(os.Stderr, "qa-linux:", err)
		os.Exit(2)
	}
	status, err := run(*image, *records, l)
	if err != nil {
		fmt.Fprintln(os.Stderr, "qa-linux:", err)
		os.Exit(1)
	}
	os.Exit(status)
}

// run builds the qa image, snapshots the tree, runs qa and writes the record; it answers qa's exit status.
func run(image, records string, l limits) (int, error) {
	if !strings.Contains(image, "@sha256:") {
		return 0, fmt.Errorf("-image %q is not pinned: give it as name:tag@sha256:<digest>", image)
	}
	root, err := output("git", "rev-parse", "--show-toplevel")
	if err != nil {
		return 0, err
	}
	if here, _ := os.Getwd(); filepath.Clean(here) != root {
		return 0, fmt.Errorf("run it from the repository's top folder, %s", root)
	}
	modGo, err := goLine(filepath.Join(root, "go.mod"))
	if err != nil {
		return 0, err
	}
	build := exec.Command("docker", "build", "--quiet", "--platform", platform, "--build-arg", "GO_IMAGE="+image, "-")
	build.Stdin, build.Stderr = strings.NewReader(dockerfile), os.Stderr
	built, err := build.Output()
	if err != nil {
		return 0, fmt.Errorf("building the qa image on %s: %w", image, err)
	}
	imageID := strings.TrimSpace(string(built))
	imageGo, err := output("docker", "image", "inspect", "--format", `{{range .Config.Env}}{{println .}}{{end}}`, imageID)
	if err != nil {
		return 0, err
	}
	imageGo = envValue(imageGo, "GOLANG_VERSION")
	if minor(imageGo) != minor(modGo) {
		return 0, fmt.Errorf("the image carries Go %q, go.mod's go line names %s: give the image of that Go", imageGo, modGo)
	}
	work := os.Getenv("GOWORK")
	var modules []string
	if work != "" && work != "off" {
		if modules, err = workModules(work); err != nil {
			return 0, err
		}
	}
	var trees []tree
	for _, dir := range append([]string{root}, modules...) {
		if dir == root && len(trees) > 0 {
			continue
		}
		t, err := snapshot(dir)
		if err != nil {
			return 0, err
		}
		trees = append(trees, t)
	}
	folder := filepath.Join(root, records)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return 0, err
	}
	temp, err := createVolume()
	if err != nil {
		return 0, err
	}
	defer temp.remove()
	args, err := dockerRun(root, imageID, work, modules, temp, l)
	if err != nil {
		return 0, err
	}
	started := time.Now().UTC()
	base := filepath.Join(folder, started.Format("20060102T150405Z")+"-"+trees[0].commit[:7]+"-qa-linux")
	logFile, err := os.Create(base + ".log")
	if err != nil {
		return 0, err
	}
	status, err := runForwarding(args, io.MultiWriter(os.Stdout, logFile))
	if closeErr := logFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, err
	}
	changed, err := changedSince(trees)
	if err != nil {
		return 0, err
	}
	r := record{trees: trees, changed: changed, command: strings.Join(qaCommand, " "), image: image, imageID: imageID, goVersion: imageGo, limits: l,
		started: started, duration: time.Since(started).Round(time.Second), status: status, log: logFile.Name()}
	if err := r.write(base + ".txt"); err != nil {
		return 0, err
	}
	fmt.Fprintf(os.Stderr, "qa-linux: %s: %s\n", r.verdict(), base+".txt")
	return status, nil
}

// changedSince tells whether any tree's commit or dirty paths differ now from its snapshot before qa: qa then tested
// a mix of both, which no record may call a pass.
func changedSince(before []tree) (bool, error) {
	for _, t := range before {
		now, err := snapshot(t.dir)
		if err != nil {
			return false, err
		}
		if now.commit != t.commit || !slices.Equal(now.dirty, t.dirty) {
			return true, nil
		}
	}
	return false, nil
}

// limits are what the qa container may use of the machine.
type limits struct{ cpus, memoryGiB int }

var defaults = limits{cpus: 4, memoryGiB: 8}

// check refuses what would not limit: Docker reads 0 as no limit.
func (l limits) check() error {
	if l.cpus < 1 || l.memoryGiB < 1 {
		return fmt.Errorf("-cpus %d and -memory-gib %d: give each as 1 or more", l.cpus, l.memoryGiB)
	}
	return nil
}

func (l limits) String() string { return fmt.Sprintf("%d CPUs, %d GiB memory", l.cpus, l.memoryGiB) }

// volume is a Docker volume and its path on the Docker host.
type volume struct{ name, path string }

func createVolume() (volume, error) {
	name := "qa-linux-" + strings.ToLower(rand.Text())
	if _, err := output("docker", "volume", "create", name); err != nil {
		return volume{}, err
	}
	v := volume{name: name}
	var err error
	if v.path, err = output("docker", "volume", "inspect", "--format", "{{.Mountpoint}}", name); err != nil {
		v.remove()
		return volume{}, err
	}
	return v, nil
}

// remove says so when the volume stays, as it does while a container that qa left behind holds it.
func (v volume) remove() {
	if _, err := output("docker", "volume", "rm", v.name); err != nil {
		fmt.Fprintln(os.Stderr, "qa-linux: a volume stays behind:", err)
	}
}

// dockerRun is the docker run command line of the qa container: its limits, the socket, the host paths it needs and the
// run's volume at their own paths, the environment that points Go, Git and withdb at them, and qa.
func dockerRun(root, imageID, work string, modules []string, temp volume, l limits) ([]string, error) {
	caches, err := output("go", "env", "GOMODCACHE", "GOCACHE")
	if err != nil {
		return nil, err
	}
	modCache, buildCache, _ := strings.Cut(caches, "\n")
	userCache := os.Getenv("XDG_CACHE_HOME")
	if userCache == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		userCache = filepath.Join(home, ".cache")
	}
	tools := filepath.Join(root, "bin", "linux-arm64")
	for _, folder := range []string{userCache, tools} {
		if err := os.MkdirAll(folder, 0o750); err != nil {
			return nil, err
		}
	}
	gitDir, err := output("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	same := []string{root, gitDir, modCache, buildCache, userCache}
	env := []string{"TMPDIR=" + temp.path, "GOMODCACHE=" + modCache, "GOCACHE=" + buildCache, "XDG_CACHE_HOME=" + userCache,
		"TINI_KILL_PROCESS_GROUP=1",
		// The checkout belongs to the host's user, the container runs as root: Git would refuse it as dubious.
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*"}
	if len(modules) > 0 {
		same = append(append(same, filepath.Dir(work)), modules...)
		env = append(env, "GOWORK="+work)
	}
	args := []string{"run", "--rm", "--init", "--platform", platform, "--workdir", root,
		"--cpus", strconv.Itoa(l.cpus), "--memory", strconv.Itoa(l.memoryGiB) + "g", "--volume", temp.name + ":" + temp.path,
		"--volume", "/var/run/docker.sock:/var/run/docker.sock", "--volume", tools + ":" + filepath.Join(root, "bin")}
	for _, path := range same {
		args = append(args, "--volume", path+":"+path)
	}
	for _, entry := range env {
		args = append(args, "--env", entry)
	}
	return append(append(args, imageID), qaCommand...), nil
}

// workModules are the absolute folders of the modules a Go workspace file uses.
func workModules(work string) ([]string, error) {
	answer, err := output("go", "work", "edit", "-json", work)
	if err != nil {
		return nil, err
	}
	var file struct{ Use []struct{ DiskPath string } }
	if err := json.Unmarshal([]byte(answer), &file); err != nil {
		return nil, fmt.Errorf("reading %s: %w", work, err)
	}
	var modules []string
	for _, use := range file.Use {
		path := use.DiskPath
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(work), path)
		}
		modules = append(modules, filepath.Clean(path))
	}
	return modules, nil
}

// runForwarding runs docker in a process group of its own, so the terminal's INT reaches it once, through this
// process, which forwards INT and TERM and waits for qa's end to write the record. It answers docker's exit status.
func runForwarding(args []string, out io.Writer) (int, error) {
	cmd := exec.Command("docker", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting docker: %w", err)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-signals:
				_ = cmd.Process.Signal(sig) // docker may have ended already; its status is what counts.
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return max(exit.ExitCode(), 1), nil // -1: ended by a signal
	}
	return 0, err
}

// output is a command's standard output without its final newline; its standard error goes to ours.
func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}
