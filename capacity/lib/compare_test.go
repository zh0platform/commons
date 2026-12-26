package lib_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// run is one record: when it started, its outcome, the session check's knee and the steady step's CPU per check.
type run struct {
	start   int
	outcome string
	knee    int
	cpu     float64
	p50     float64 // the steady step's; 0.2 when unset
}

func (r run) record(complete bool) string {
	p50 := r.p50
	if p50 == 0 {
		p50 = 0.2
	}
	lines := []string{
		"capacity-record version=2",
		"service name=app role=sut cpuset=3 quota=max memory=268435456",
		fmt.Sprintf("step scenario=steady number=2 kind=held rate=800 seconds=20 p50=%g p99=1 cpu_us.app=%g verdict=pass cause=none saved=no", p50, r.cpu),
		"scenario name=steady outcome=held lower=800 upper=0 served=800 p50=0.2 p95=0.5 p99=1",
		fmt.Sprintf("step scenario=session-check number=5 kind=confirm rate=%d seconds=20 p50=0.3 p99=2 verdict=pass cause=none saved=yes", r.knee),
		fmt.Sprintf("scenario name=session-check outcome=knee lower=%d upper=%d served=%d p50=0.3 p95=1 p99=2", r.knee, r.knee+50, r.knee),
	}
	if complete {
		lines = append(lines, fmt.Sprintf("run start=%d commit=abc dirty=false overrides=none machine=ampere outcome=%s reason=x seconds=700", r.start, r.outcome))
	}
	return strings.Join(lines, "\n") + "\n"
}

// compare writes each record into its own bundle folder and runs compare.sh, the steady scenario as its cost, on
// the given paths; it returns the exit code and standard output.
func compare(t *testing.T, records map[string]string, args ...string) (int, string) {
	t.Helper()
	dir := t.TempDir()
	for path, body := range records {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	command := []string{"compare.sh", "-c", "steady"}
	for _, arg := range args {
		command = append(command, filepath.Join(dir, arg))
	}
	return script(t, "", "sh", command...)
}

func TestCompareJudgesTheFirstThreeUsableRuns(t *testing.T) {
	good := []run{{1, "baseline", 2000, 100, 0}, {2, "baseline", 2050, 104, 0}, {3, "baseline", 1950, 98, 0}}
	records := func(runs ...run) map[string]string {
		m := map[string]string{}
		for _, r := range runs {
			m[fmt.Sprintf("b%d/record.txt", r.start)] = r.record(true)
		}
		return m
	}
	tests := []struct {
		name    string
		records map[string]string
		args    []string
		exit    int
		want    string
	}{
		{"three steady runs", records(good...), []string{"b3", "b1", "b2/record.txt"}, 0,
			"verdict knees=pass cost=pass outcome=baseline"},
		{"knees more than 10 % apart", records(good[0], good[1], run{3, "baseline", 1700, 98, 0}), []string{"b1", "b2", "b3"}, 1,
			"verdict knees=stop cost=pass outcome=stop"},
		{"steady cost 10 % apart", records(good[0], good[1], run{3, "baseline", 1950, 90, 0}), []string{"b1", "b2", "b3"}, 1,
			"verdict knees=pass cost=stop outcome=stop"},
		{"steady p50 10 % apart", records(good[0], good[1], run{3, "baseline", 1950, 98, 0.22}), []string{"b1", "b2", "b3"}, 1,
			"verdict knees=pass cost=stop outcome=stop"},
		{"fewer than three usable", records(good[0], good[1], run{3, "below_start", 1950, 98, 0}), []string{"b1", "b2", "b3"}, 3,
			"other record="},
		{"steps saved by a set-aside are counted", records(good...), []string{"b1", "b2", "b3"}, 0,
			"saved steps=3 scenarios=session-check"},
		{"a run copied, cut short or given twice counts once", func() map[string]string {
			m := records(good...)
			m["copy/b3/record.txt"] = good[2].record(true)
			m["cut/b2/record.txt"] = good[1].record(false)
			m["cut-in-run/b1/record.txt"] = strings.TrimSuffix(good[0].record(true), " seconds=700\n")
			return m
		}(), []string{"copy/b3", "cut/b2", "cut-in-run/b1", "b1", "b3", "b2", "b1"}, 0, "compare commit=abc machine=ampere runs=3 usable=3"},
		{"a renamed copy is the same run", func() map[string]string {
			m := records(good[0], good[1])
			m["renamed copy/record.txt"] = good[1].record(true)
			return m
		}(), []string{"b1", "b2", "renamed copy"}, 3, "reason=duplicate"},
		{"two different records of one run are refused", func() map[string]string {
			m := records(good...)
			m["edited/b3/record.txt"] = run{3, "baseline", 1500, 98, 0}.record(true)
			return m
		}(), []string{"b1", "b2", "b3", "edited/b3"}, 2, ""},
		{"a record without a start is refused", records(run{0, "baseline", 2000, 100, 0}), []string{"b0"}, 2, ""},
		{"an old record is refused", map[string]string{"b1/record.txt": "capacity-record version=1\n"}, []string{"b1"}, 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, out := compare(t, tt.records, tt.args...)
			// An empty want is an empty standard output: refused input prints nothing there.
			if exit != tt.exit || !strings.Contains(out, tt.want) || (tt.want == "" && out != "") {
				t.Errorf("compare(%s) = exit %d, output\n%s\nwant exit %d with %q", tt.name, exit, out, tt.exit, tt.want)
			}
		})
	}
}
