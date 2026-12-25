//go:build stack

package capacity_test

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A cold entry runs one unjudged minute right after the product's command restarted a system under test, names which
// one, and refuses to call a minute cold when none was restarted in place. The stack is testdata/compose.yaml.
func TestRunMeasuresTheFirstMinuteAfterARestart(t *testing.T) {
	t.Setenv("COMPOSE_PROJECT_NAME", "commons-cold-"+strings.ToLower(rand.Text()))
	t.Setenv("COMPOSE_FILE", filepath.Join("testdata", "compose.yaml"))
	t.Cleanup(func() {
		if out, err := docker(context.WithoutCancel(t.Context()), 2*time.Minute, "compose", "down", "-v", "--rmi", "local"); err != nil {
			t.Errorf("docker compose down: %v\n%s", err, out)
		}
	})
	if out, err := docker(t.Context(), 15*time.Minute, "compose", "up", "--build", "--wait"); err != nil {
		t.Fatalf("docker compose up: %v\n%s", err, out)
	}

	for name, prepare := range map[string]string{
		"nothing restarted": "true",
		"recreated":         "sh -c 'docker compose up --detach --no-deps --force-recreate two'",
	} {
		t.Run(name, func(t *testing.T) {
			exit, record, output := measure(t, prepare)
			if exit != 2 || !strings.Contains(output, "capacity: first-minute: no service was restarted in place") {
				t.Errorf("exit %d, want 2 and the reason:\n%s", exit, output)
			}
			if regexp.MustCompile(`(?m)^(step|run) `).MatchString(record) {
				t.Errorf("a step or a run line in the record:\n%s", record)
			}
		})
	}

	exit, record, output := measure(t, "sh -c 'docker compose restart two'")
	if exit != 0 {
		t.Fatalf("exit %d, want 0:\n%s\n%s", exit, output, record)
	}
	steps := regexp.MustCompile(`(?m)^step .*$`).FindAllString(record, -1)
	if len(steps) != 1 {
		t.Fatalf("%d steps, want only the cold one:\n%s", len(steps), record)
	}
	for _, want := range []string{"kind=cold rate=50 seconds=60 restarted=two offered=3000 share=none", " warm_ms=0 ", " warm.started=0 ", " cpu_us.one=", " cpu_us.two=", " verdict=pass cause=none "} {
		if !strings.Contains(steps[0], want) {
			t.Errorf("no %q in the step:\n%s", want, steps[0])
		}
	}
	if strings.Contains(steps[0], "probe.") {
		t.Errorf("the step's probe ran:\n%s", steps[0])
	}
	if !strings.Contains(record, "\nscenario name=first-minute outcome=cold lower=50 upper=0 ") || !strings.Contains(record, " outcome=baseline ") {
		t.Errorf("no cold scenario in a baseline:\n%s", record)
	}
}

// measure runs run.sh with one cold entry and the product's prepare command. A step check that cannot run and a step
// probe are set: a cold step uses neither. The CPU bound is wide: the wiring is tested, not a quiet machine.
func measure(t *testing.T, prepare string) (exit int, record, output string) {
	t.Helper()
	out := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "lib/run.sh")
	cmd.Env = append(os.Environ(), "CAPACITY_OUT="+out, "CAPACITY_PREPARE="+prepare,
		"CAPACITY_SCENARIOS=/capacity/scenarios/first-minute.js:50:50:cold", "CAPACITY_SERVICES=one:sut two:sut generator:generator helper:helper",
		"CAPACITY_MACHINE=test", "CAPACITY_TARGET=none", "CAPACITY_P99_MS=100", "CAPACITY_FAIL_SHARE=0.001", "CAPACITY_CODES=none",
		"CAPACITY_SETTINGS=PATH", "CAPACITY_FOREIGN_CPU_MAX=1000", "CAPACITY_FOREIGN_CPU_BASIS=wide",
		"CAPACITY_STEP_CHECK=exit 1", "CAPACITY_STEP_PROBE=echo ran=1")
	text, err := cmd.CombinedOutput()
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		exit = failed.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	records, err := filepath.Glob(filepath.Join(out, "*", "record.txt"))
	if err != nil || len(records) != 1 {
		t.Fatalf("records %q, %v, want one; exit %d:\n%s", records, err, exit, text)
	}
	content, err := os.ReadFile(records[0])
	if err != nil {
		t.Fatal(err)
	}
	return exit, string(content), string(text)
}
