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

	"github.com/zh0platform/commons/golive"
)

// A cold entry runs one unjudged minute right after the product's command restarted a system under test, names which
// one, and refuses to call a minute cold when none was restarted in place. `golive fill` reads the bundle: the names the
// harness prints are the names it looks for. The stack is testdata/compose.yaml.
func TestRunMeasuresTheFirstMinuteAfterARestart(t *testing.T) {
	t.Setenv("COMPOSE_PROJECT_NAME", "commons-cold-"+strings.ToLower(rand.Text()))
	stack, err := filepath.Abs(filepath.Join("testdata", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_FILE", stack)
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
			exit, bundle, output := measure(t, prepare)
			record := read(t, bundle)
			if exit != 2 || !strings.Contains(output, "capacity: first-minute: no service was restarted in place") {
				t.Errorf("exit %d, want 2 and the reason:\n%s", exit, output)
			}
			if regexp.MustCompile(`(?m)^(step|run) `).MatchString(record) {
				t.Errorf("a step or a run line in the record:\n%s", record)
			}
		})
	}

	exit, bundle, output := measure(t, "sh -c 'docker compose restart two'")
	record := read(t, bundle)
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
	filled, err := golive.Read(strings.NewReader(fill(t, bundle, regexp.MustCompile(` commit=(\w+) `).FindStringSubmatch(record)[1])))
	if err != nil {
		t.Fatal(err)
	}
	if cold := filled.Cold[0]; cold.Scenario != "first-minute" || cold.Rate != 50 || cold.Offered != 3000 || cold.Bars[0].Figures == nil {
		t.Errorf("golive fill made %+v of the bundle:\n%s", cold, record)
	}
}

// fill finishes an operator's record from the bundle with the command itself.
func fill(t *testing.T, bundle, commit string) string {
	t.Helper()
	operator := filepath.Join(t.TempDir(), "operator.json")
	text := `{"version": 1, "subject": {"kind": "product", "name": "test"}, "commit": "` + commit + `",
		"server": {"name": "test", "size": "x", "type": "x", "plan": "x"}, "level": {"tenants": 1, "reference": "x"},
		"covers": ["cold"], "measured": {"cold": "rig"}}`
	if err := os.WriteFile(operator, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "run", "../cmd/golive", "fill", operator, bundle)
	var errs strings.Builder
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("golive fill: %v\n%s", err, &errs)
	}
	return string(out)
}

func read(t *testing.T, bundle string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(bundle, "record.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// measure runs run.sh with one cold entry and the product's prepare command. A step check that cannot run and a step
// probe are set: a cold step uses neither. The CPU bound is wide: the wiring is tested, not a quiet machine. The run's
// project is an empty repository, whose commit is clean whatever this one's state.
func measure(t *testing.T, prepare string) (exit int, bundle, output string) {
	t.Helper()
	runner, err := filepath.Abs("lib/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	project, out := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "--message", "test"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = project, append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
		if text, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, text)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", runner)
	cmd.Dir = project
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
	bundles, err := filepath.Glob(filepath.Join(out, "*"))
	if err != nil || len(bundles) != 1 {
		t.Fatalf("bundles %q, %v, want one; exit %d:\n%s", bundles, err, exit, text)
	}
	return exit, bundles[0], string(text)
}
