// Package lib_test checks the capacity judge (judge.awk) on step lines built here, without a stack: the set-aside of
// one generator pause, the p99 bars and the fail share.
package lib_test

import (
	"cmp"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// step is one step's summary: per half-second bin its refusals, late refusals, largest lateness, and request values
// and those above the bar. Unset lists are zeros.
type step struct {
	secs, rate                 int
	kind                       string
	refused, refusedLate, late map[int]int
	slow                       map[int]int // request answers above the bar per bin
	failed, dropped, completed int
	runShare                   string // the run's share, "" for 0.001
	share                      string // the script's own share, "" for none
	answersOff                 int    // answers k6 counted beyond the bins' total
	shortOver                  bool   // the request bar's over list one bin short
	uncounted                  bool   // a bar of the script's own with its over list but no count list
	more                       string // further summary pairs; one given again wins
	oom                        int    // OOM kills of the app during the step
	foreignCores               int    // CPU used outside the run
}

func list(n int, at map[int]int) string {
	values := make([]string, n)
	for i := range values {
		values[i] = fmt.Sprint(at[i])
	}
	return strings.Join(values, ",")
}

// script runs a command of this folder in the C locale (awk prints decimal points whatever the machine's) with
// stdin, and returns its exit code and standard output.
func script(t *testing.T, stdin string, name string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), string(out)
	} else if err != nil {
		t.Fatal(err)
	}
	return 0, string(out)
}

// fill is from..to, inclusive, each at v.
func fill(from, to, v int) map[int]int {
	m := map[int]int{}
	for i := from; i <= to; i++ {
		m[i] = v
	}
	return m
}

// judge runs judge.awk on s and returns the step line's fields.
func judge(t *testing.T, s step) map[string]string {
	t.Helper()
	bins := 2 * s.secs
	perBin := s.rate / 2
	n := map[int]int{}
	refusals := 0
	for i := range bins {
		n[i] = perBin
		refusals += s.refused[i]
	}
	answers := bins * perBin
	overBins := bins
	if s.shortOver {
		overBins--
	}
	completed := s.completed
	if completed == 0 {
		completed = s.rate*s.secs - refusals - s.failed - s.dropped
	}
	summary := fmt.Sprintf("bin_ms=500 late_ms=10 completed=%d dropped=%d requests=%d refused=%d failed=%d bin.refused=%s bin.refused_late=%s "+
		"bin.late=%s bin.request.n=%s bin.request.over=%s", completed, s.dropped, answers+s.answersOff, refusals, s.failed,
		list(bins, s.refused), list(bins, s.refusedLate), list(bins, s.late), list(bins, n), list(overBins, s.slow))
	if s.share != "" {
		summary += " share=" + s.share
	}
	if s.uncounted {
		summary += " bar.added=50 bin.added.over=" + list(bins, nil)
	}
	if s.more != "" {
		summary += " " + s.more
	}
	input := strings.Join([]string{
		"uptime=100 busy=1000 cpu.app=0 oom.app=0 cpu.k6=0 oom.k6=0",
		fmt.Sprintf("uptime=%d busy=%d cpu.app=2000000 oom.app=%d cpu.k6=2000000 oom.k6=0", 100+s.secs+2, 1000+(4+100*s.foreignCores)*(s.secs+2), s.oom),
		summary,
	}, "\n") + "\n"
	kind := s.kind
	if kind == "" {
		kind = "climb"
	}
	exit, out := script(t, input, "awk", "-v", fmt.Sprintf("rate=%d", s.rate), "-v", fmt.Sprintf("secs=%d", s.secs),
		"-v", "share="+cmp.Or(s.runShare, "0.001"), "-v", "limit=80", "-v", "foreign=12", "-v", "roles=app=sut:1 k6=generator:4", "-v", "kind="+kind,
		"-f", "judge.awk")
	if exit != 0 {
		t.Fatalf("awk -f judge.awk: exit %d", exit)
	}
	fields := map[string]string{}
	for pair := range strings.FieldsSeq(out) {
		name, value, _ := strings.Cut(pair, "=")
		fields[name] = value
	}
	return fields
}

func TestJudgeSetsAsideOnlyOneGeneratorPause(t *testing.T) {
	burst := map[int]int{14: 150, 15: 50} // 200 refusals at 7 s: over the 40 the step allows at 2,000/s
	pause := map[int]int{14: 120, 15: 30}
	tests := []struct {
		name                  string
		step                  step
		verdict, cause, aside string
		why, saved            string
	}{
		{"no refusal", step{secs: 20, rate: 2000}, "pass", "none", "none", "", "no"},
		{"one pause, its refusals late", step{secs: 20, rate: 2000, refused: burst, refusedLate: burst, late: pause},
			"pass", "none", "7", "", "yes"},
		{"a stall: refusals of on-time arrivals", step{secs: 20, rate: 2000, refused: burst},
			"fail", "refused-or-failed", "none", "on-time", "no"},
		{"a pause with a stall in the same second", step{secs: 20, rate: 2000, refused: burst,
			refusedLate: map[int]int{14: 100}, late: pause}, "fail", "refused-or-failed", "none", "on-time", "no"},
		{"a drop makes lateness unreliable", step{secs: 20, rate: 2000, refused: burst, refusedLate: burst, late: pause, dropped: 1},
			"fail", "refused-or-failed", "none", "dropped", "no"},
		{"lateness that persists is a clock step", step{secs: 20, rate: 2000, refused: burst, refusedLate: burst,
			late: fill(14, 39, 120)}, "fail", "refused-or-failed", "none", "clock", "no"},
		{"a generator lagging before the span", step{secs: 20, rate: 2000, refused: burst, refusedLate: burst,
			late: fill(0, 13, 30)},

			"fail", "refused-or-failed", "none", "clock", "no"},
		{"a pause in the last second shows no decay", step{secs: 20, rate: 2000, refused: map[int]int{38: 150, 39: 50},
			refusedLate: map[int]int{38: 150, 39: 50}, late: map[int]int{38: 120}}, "fail", "refused-or-failed", "none", "clock", "no"},
		{"three in four late is not enough", step{secs: 20, rate: 2000, refused: map[int]int{14: 100, 15: 100},
			refusedLate: map[int]int{14: 100, 15: 50}, late: pause}, "fail", "refused-or-failed", "none", "on-time", "no"},
		{"a pause the step can carry is not set aside", step{secs: 20, rate: 2000, refused: map[int]int{14: 30},
			refusedLate: map[int]int{14: 30}, late: pause}, "pass", "none", "none", "within-share", "no"},
		{"a step within its share is never excused its slow answers", step{secs: 20, rate: 2000, refused: map[int]int{14: 1},
			refusedLate: map[int]int{14: 1}, late: map[int]int{14: 12}, slow: map[int]int{14: 500, 15: 500}},
			"fail", "latency", "none", "within-share", "no"},
		{"a pause that tips the step over its share is set aside", step{secs: 20, rate: 2000, refused: map[int]int{4: 15, 14: 30},
			refusedLate: map[int]int{14: 30}, late: pause}, "pass", "none", "6.5", "", "yes"},
		{"two bursts: the second counts", step{secs: 20, rate: 2000, refused: map[int]int{4: 100, 14: 150, 15: 50},
			refusedLate: map[int]int{4: 100, 14: 150, 15: 50}, late: map[int]int{4: 90, 14: 120}},
			"fail", "refused-or-failed", "7", "", "no"},
		{"a warm-up never sets aside", step{secs: 10, rate: 2000, kind: "warmup", refused: burst, refusedLate: burst, late: pause},
			"fail", "refused-or-failed", "none", "warmup", "no"},
		{"zero share: refusals only inside the span", step{secs: 20, rate: 300, share: "0", refused: map[int]int{8: 3, 9: 1},
			refusedLate: map[int]int{8: 3, 9: 1}, late: map[int]int{8: 220}}, "pass", "none", "4", "", "yes"},
		{"zero share: one refusal outside the span", step{secs: 20, rate: 300, share: "0", refused: map[int]int{8: 3, 9: 1, 30: 1},
			refusedLate: map[int]int{8: 3, 9: 1}, late: map[int]int{8: 220}}, "fail", "refused-or-failed", "4", "", "no"},
		{"a failure inside the span is never set aside", step{secs: 20, rate: 300, share: "0", refused: map[int]int{8: 3, 9: 1},
			refusedLate: map[int]int{8: 3, 9: 1}, late: map[int]int{8: 220}, failed: 1}, "fail", "refused-or-failed", "4", "", "no"},
		{"slow answers of the pause leave the bar with it", step{secs: 20, rate: 2000, refused: burst, refusedLate: burst,
			late: pause, slow: map[int]int{15: 500}}, "pass", "none", "7", "", "yes"},
		{"slow answers outside the span fail the bar", step{secs: 20, rate: 2000, slow: map[int]int{3: 401}},
			"fail", "latency", "none", "", "no"},
		{"at most 1 % above the bar passes", step{secs: 20, rate: 2000, slow: map[int]int{3: 400}},
			"pass", "none", "none", "", "no"},
		{"an answer the bins missed", step{secs: 20, rate: 2000, answersOff: 1}, "invalid", "answers", "none", "", "no"},
		{"a bar's list one bin short", step{secs: 20, rate: 2000, shortOver: true}, "invalid", "no-summary", "none", "", "no"},
		{"a bar of the script's own without its counts", step{secs: 20, rate: 2000, uncounted: true}, "invalid", "no-summary", "none", "", "no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judge(t, tt.step)
			if got["verdict"] != tt.verdict || got["cause"] != tt.cause || got["aside"] != tt.aside ||
				got["aside.why"] != tt.why || got["saved"] != tt.saved {
				t.Errorf("judge(%s) = verdict=%s cause=%s aside=%s aside.why=%s saved=%s, want %s %s %s %s %s", tt.name,
					got["verdict"], got["cause"], got["aside"], got["aside.why"], got["saved"],
					tt.verdict, tt.cause, tt.aside, tt.why, tt.saved)
			}
		})
	}
}

func TestJudgeNamesAP99OverFewValues(t *testing.T) {
	tests := []struct {
		name             string
		step             step
		verdict, samples string
	}{
		{"10,000 values or more", step{secs: 20, rate: 2000}, "pass", "enough"},
		{"under 10,000: count and tail named", step{secs: 20, rate: 300}, "pass", "request:6000:60"},
		{"under 1,000: reported, not judged", step{secs: 2, rate: 400, slow: map[int]int{1: 100}}, "pass", "request:800:8"},
		{"1,000 or more: judged", step{secs: 3, rate: 400, slow: map[int]int{1: 100}}, "fail", "request:1200:12"},
		{"a set-aside second leaves the count", step{secs: 20, rate: 520, refused: map[int]int{14: 15, 15: 5},
			refusedLate: map[int]int{14: 15, 15: 5}, late: map[int]int{14: 120}}, "pass", "request:9880:98"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := judge(t, tt.step); got["verdict"] != tt.verdict || got["samples"] != tt.samples {
				t.Errorf("judge(%s) = verdict=%s samples=%s, want %s %s", tt.name, got["verdict"], got["samples"], tt.verdict, tt.samples)
			}
		})
	}
}

// The step line names the fail share the step was judged by, as the text it was given: a record states it.
func TestJudgePrintsTheShareItJudgedBy(t *testing.T) {
	for _, c := range []struct{ name, run, script, want string }{
		{"the run's", "0.001", "", "0.001"},
		{"a script's lower one", "0.001", "0", "0"},
		{"never a script's higher one", "0.001", "0.01", "0.001"},
		{"the run's small one as text", "0.00001", "", "0.00001"},
		{"a script's small one as text", "0.001", "0.00001", "0.00001"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := judge(t, step{secs: 20, rate: 2000, runShare: c.run, share: c.script}); got["share"] != c.want || got["verdict"] != "pass" {
				t.Errorf("share=%s verdict=%s, want share=%s verdict=pass", got["share"], got["verdict"], c.want)
			}
		})
	}
}

// The first minute after a restart is measured, not judged: only what spoils the measurement, a generator at its limit
// or a system that completed nothing keeps it from passing.
func TestJudgeMeasuresAColdStep(t *testing.T) {
	burst := map[int]int{14: 150, 15: 50}
	for _, c := range []struct {
		name           string
		step           step
		verdict, cause string
	}{
		{"slower than its bar", step{slow: map[int]int{3: 401}}, "pass", "none"},
		{"more lost than the share", step{refused: burst, failed: 100}, "pass", "none"},
		{"a pause a judged step would set aside", step{refused: burst, refusedLate: burst, late: map[int]int{14: 120}}, "pass", "none"},
		{"a bar the script names as missed", step{more: "over=chunk"}, "pass", "none"},
		{"nothing completed", step{more: "completed=0"}, "fail", "nothing-completed"},
		{"a dropped arrival", step{dropped: 1}, "rig-bound", "generator"},
		{"an OOM kill", step{oom: 1}, "invalid", "oom:app"},
		{"CPU outside the run", step{foreignCores: 13}, "invalid", "foreign-cpu"},
		{"a ramp of the script's own", step{more: "warm.started=1"}, "invalid", "warm-up"},
		{"a ramp whose arrivals were all dropped", step{more: "warm.dropped=1"}, "invalid", "warm-up"},
		{"a warm-up without arrivals", step{more: "warm_ms=2000"}, "invalid", "warm-up"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.step.secs, c.step.rate, c.step.kind, c.step.share = 60, 2000, "cold", "0"
			got := judge(t, c.step)
			if got["verdict"] != c.verdict || got["cause"] != c.cause || got["share"] != "none" || got["aside"] != "none" || got["saved"] != "no" {
				t.Errorf("verdict=%s cause=%s share=%s aside=%s saved=%s, want %s %s none none no",
					got["verdict"], got["cause"], got["share"], got["aside"], got["saved"], c.verdict, c.cause)
			}
		})
	}
}
