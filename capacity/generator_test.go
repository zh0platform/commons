//go:build stack

// Package capacity_test checks the generator image a product builds from this folder.
package capacity_test

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// scenario holds one stream with streams.js and prints what it got.
const scenario = `import { hold } from '/capacity/lib/streams.js';
export const options = { vus: 1, iterations: 1 };
export default function () {
  const latencies = [];
  const got = hold('http://127.0.0.1:8080/', {}, (ms) => latencies.push(ms));
  console.log('status=' + got.status + ' events=' + got.events + ' timed=' + latencies.every((ms) => ms >= 0 && ms < 60000));
}
`

// serve answers one request on port 8080 with one event, its data the send time, then runs k6 once the port listens.
const serve = `now=$(date +%s)000
printf 'HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nConnection: close\r\n\r\ndata: %s\n\n' "$now" | nc -l -p 8080 > /dev/null &
until grep -q ':1F90 .* 0A ' /proc/net/tcp /proc/net/tcp6; do :; done
exec k6 run --quiet --no-color /test/scenario.js`

// The image built from this folder reads a stream through its own streams.js; the stock k6 it starts from, given the
// same modules, cannot. Neither has a network: nothing is fetched while it runs.
func TestGeneratorReadsAStream(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "scenario.js"), []byte(scenario), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := k6(t, build(t), folder); err != nil || !strings.Contains(out, "status=200 events=1 timed=true") {
		t.Errorf("the generator: %v\n%s\nwant one event read with status 200", err, out)
	}
	lib, err := filepath.Abs("lib")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := k6(t, stock(t), folder, "--volume", lib+":/capacity/lib:ro"); err == nil || !strings.Contains(out, "unknown modules") {
		t.Errorf("the stock k6: %v\n%s\nwant it to fail for the missing k6/x/sse", err, out)
	}
}

// build builds the image under a name of this run's own and removes that name after the test.
func build(t *testing.T) string {
	t.Helper()
	name := "commons-generator-test:" + strings.ToLower(rand.Text())
	t.Cleanup(func() { _, _ = docker(context.WithoutCancel(t.Context()), time.Minute, "image", "rm", name) })
	if out, err := docker(t.Context(), 15*time.Minute, "build", "--tag", name, "."); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	return name
}

// stock is the k6 image the Dockerfile's last stage starts from.
func stock(t *testing.T) string {
	t.Helper()
	file, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	from := regexp.MustCompile(`(?m)^FROM (grafana/k6:\S+)$`).FindSubmatch(file)
	if from == nil {
		t.Fatal("the Dockerfile has no stage from grafana/k6")
	}
	return string(from[1])
}

// k6 runs the scenario beside its server in a container of the image, without a network and as root, the owner of the
// scenario's folder.
func k6(t *testing.T, image, folder string, options ...string) (string, error) {
	t.Helper()
	args := append([]string{"run", "--rm", "--network", "none", "--memory", "512m", "--cpus", "1", "--user", "0",
		"--env", "K6_AUTO_EXTENSION_RESOLUTION=false", "--volume", folder + ":/test:ro", "--entrypoint", "sh"}, options...)
	return docker(t.Context(), 2*time.Minute, append(args, image, "-c", serve)...)
}

func docker(ctx context.Context, bound time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	return string(out), err
}
