package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/zh0platform/commons/golive"
)

// The bundle as capacity/lib/run.sh writes it, cut to the lines and figures fill reads and those that would mislead a
// wrong reading: a slower warm-up, a failed step at the rate, two passing steps with the highest values apart, of which
// one lost more and the other the larger share, an own bar without values, one below 0, figures on the rounding edge.
const (
	bundleHead = `capacity-record version=2
machine kernel=7.0 cpus=4
bar p99_ms=100 fail_share=0.001 share_percent=80 foreign_cpu_max=0.47 basis=rehearsal:_0.37_plus_0.10
`
	bundleLoad = `step scenario=steady number=1 kind=warmup rate=800 seconds=10 offered=8000 share=0.001 unfinished=0 served=800.0 completed=8000 p50=50 p95=60 p99=70 refused=0 failed=0 verdict=pass cause=none saved=no
step scenario=steady number=2 kind=held rate=800 seconds=20 offered=16000 share=0.001 unfinished=0 served=800.0 completed=16001 p50=0.7864999 p95=2.5585 p99=7.72249999 refused=0 failed=0 verdict=pass cause=none saved=no
scenario name=steady outcome=held lower=800 upper=0 upper_kind=none served=800.0 p50=0.7864999 p95=2.5585 p99=7.72249999 first_fail=none steps=2
step scenario=sign-in number=3 kind=climb rate=400 seconds=100 offered=40000 share=0.001 unfinished=1 served=400 completed=39990 p50=2 p95=30 p99=80 refused=7 failed=2 verdict=pass cause=none saved=no
step scenario=sign-in number=4 kind=climb rate=421 seconds=25 offered=10525 share=0.001 unfinished=0 served=400 completed=10000 p50=9 p95=90 p99=190 refused=525 failed=0 verdict=fail cause=latency saved=no
step scenario=sign-in number=5 kind=confirm rate=400 seconds=25 offered=10000 share=0.001 unfinished=1 served=400 completed=9992 p50=3 p95=20 p99=81.0005 refused=5 failed=2 verdict=pass cause=none saved=no
scenario name=sign-in outcome=knee lower=400 upper=421 upper_kind=fail served=400 p50=3 p95=30 p99=81.0005 first_fail=latency steps=3
step scenario=updates number=6 kind=held rate=500 seconds=70 offered=28500 share=0 unfinished=0 served=407 completed=28500 p50=0.877 p95=2.87 p99=4.743 refused=0 failed=0 bar.added=50 added_p50=-0.02 added_p95=1.5 added_p99=2.7 bar.chunk=12.5 chunk_p50=none chunk_p95=none chunk_p99=none verdict=pass cause=none saved=no
scenario name=updates outcome=held lower=500 upper=0 upper_kind=none served=407 p50=0.877 p95=2.87 p99=4.743 first_fail=none steps=1
`
	bundleCold = `step scenario=first-minute number=7 kind=cold rate=50 seconds=60 offered=3000 share=none unfinished=9 served=49 completed=2950 p50=1.21 p95=180.4 p99=912 refused=41 failed=1 bar.chunk=50 chunk_p50=1 chunk_p95=1 chunk_p99=1 restarted=app,store verdict=pass cause=none saved=no
scenario name=first-minute outcome=cold lower=50 upper=0 upper_kind=none served=49 p50=1.21 p95=180.4 p99=912 first_fail=none steps=1
`
	bundleRun = "run start=1796544182 commit=8c1f0a6d2b9e47305f6a1c3d9e8b7a6f5d4c3b2a dirty=false overrides=none machine=cell-1 outcome=baseline reason=_steady_held seconds=900\n"
)

// The record's parts fill writes from that bundle, worked out by hand from its lines.
const (
	wantLoad = `[{"scenario": "steady", "rate": 800, "offered": 16000, "seconds": 20, "lost": 0, "fail_share_ppm": 1000,
	"bars": [{"name": "request", "limit_us": 100000, "p50_us": 786, "p95_us": 2559, "p99_us": 7722}]},
	{"scenario": "sign-in", "rate": 400, "offered": 10000, "seconds": 25, "lost": 8, "fail_share_ppm": 1000,
	"bars": [{"name": "request", "limit_us": 100000, "p50_us": 3000, "p95_us": 30000, "p99_us": 81001}],
	"breaks": {"rate": 421, "cause": "latency"}},
	{"scenario": "updates", "rate": 500, "offered": 28500, "seconds": 70, "lost": 0, "fail_share_ppm": 0,
	"bars": [{"name": "request", "limit_us": 100000, "p50_us": 877, "p95_us": 2870, "p99_us": 4743},
	{"name": "added", "limit_us": 50000, "p50_us": 0, "p95_us": 1500, "p99_us": 2700}, {"name": "chunk", "limit_us": 12500}]}]`
	wantCold = `[{"scenario": "first-minute", "rate": 50, "restarted": ["app", "store"], "offered": 3000, "completed": 2950,
	"refused": 41, "failed": 1, "unfinished": 9, "bars": [{"name": "request", "p50_us": 1210, "p95_us": 180400, "p99_us": 912000},
	{"name": "chunk", "p50_us": 1000, "p95_us": 1000, "p99_us": 1000}]}]`
)

// operator is what a run's operator writes beside the bundle: %s are covers, measured and further members.
const operator = `{"version": 1, "subject": {"kind": "product", "name": "shop"}, "commit": "8c1f0a6d2b9e47305f6a1c3d9e8b7a6f5d4c3b2a",
	"server": {"name": "cell-1", "size": "4 cores", "type": "arm64 VM", "plan": "standard"},
	"level": {"tenants": 500, "reference": "200 members"}, "covers": [%s, "stop"], "measured": {%s}, %s
	"stop": {"runs_ms": [1820, 1795, 2140, 1903, 1850], "unit_ms": 1000, "bound_ms": 3000}}`

func operatorFile(covers, measured, more string) string {
	return fmt.Sprintf(operator, covers, measured, more)
}

var both = operatorFile(`"load", "cold"`, `"load": "rig", "cold": "rig"`, "")

// bundle writes a bundle folder with record as its record.txt and returns it with the hash of its SHA256SUMS.
func bundle(t *testing.T, record string) (folder, hash string) {
	t.Helper()
	folder = t.TempDir()
	sums := ""
	for _, file := range []struct{ name, text string }{{"record.txt", record}, {"step-1.json", "{}\n"}} {
		write(t, filepath.Join(folder, file.name), file.text)
		sums += fmt.Sprintf("%x  ./%s\n", sha256.Sum256([]byte(file.text)), file.name)
	}
	write(t, filepath.Join(folder, "SHA256SUMS"), sums)
	return folder, fmt.Sprintf("%x", sha256.Sum256([]byte(sums)))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func command(t *testing.T, args ...string) (exit int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	exit = run(args, &out, &errs)
	return exit, out.String(), errs.String()
}

func fillFrom(t *testing.T, operatorText, folder string) (int, string, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "operator.json")
	write(t, file, operatorText)
	return command(t, "fill", file, folder)
}

// same compares two records as their writer prints them.
func same(t *testing.T, got, want string) {
	t.Helper()
	record, err := golive.Read(strings.NewReader(want))
	if err != nil {
		t.Fatalf("the wanted record: %v", err)
	}
	var text bytes.Buffer
	if err := golive.Write(&text, record); err != nil {
		t.Fatal(err)
	}
	if got != text.String() {
		t.Errorf("record:\n%s\nwant:\n%s", got, &text)
	}
}

func TestFillCopiesTheBundlesFigures(t *testing.T) {
	const edge = `"load": [{"scenario": "through-the-edge", "rate": 9, "offered": 90, "seconds": 10, "lost": 1, "fail_share_ppm": 5, "bars": [{"name": "request", "limit_us": 7}]}],`
	cited := func(hash string) string {
		return `"bundle": {"sha256": "` + hash + `", "foreign_cpu_basis": "rehearsal:_0.37_plus_0.10"},`
	}
	t.Run("load and cold", func(t *testing.T) {
		folder, hash := bundle(t, bundleHead+bundleLoad+bundleCold+bundleRun)
		write(t, filepath.Join(folder, "notes.txt"), "not listed, so not looked at")
		exit, out, errs := fillFrom(t, both, folder)
		if exit != 0 || errs != "" {
			t.Fatalf("exit %d: %s", exit, errs)
		}
		same(t, out, operatorFile(`"load", "cold"`, `"load": "rig", "cold": "rig"`, cited(hash)+`"load": `+wantLoad+`, "cold": `+wantCold+`,`))
	})
	t.Run("load alone", func(t *testing.T) {
		folder, hash := bundle(t, bundleHead+bundleLoad+bundleRun)
		exit, out, errs := fillFrom(t, operatorFile(`"load"`, `"load": "rig"`, ""), folder)
		if exit != 0 || errs != "" {
			t.Fatalf("exit %d: %s", exit, errs)
		}
		same(t, out, operatorFile(`"load"`, `"load": "rig"`, cited(hash)+`"load": `+wantLoad+`,`))
	})
	t.Run("a load through the edge beside a cold minute on the rig", func(t *testing.T) {
		folder, hash := bundle(t, bundleHead+bundleCold+bundleRun)
		exit, out, errs := fillFrom(t, operatorFile(`"load", "cold"`, `"load": "edge", "cold": "rig"`, edge), folder)
		if exit != 0 || errs != "" {
			t.Fatalf("exit %d: %s", exit, errs)
		}
		same(t, out, operatorFile(`"load", "cold"`, `"load": "edge", "cold": "rig"`, cited(hash)+edge+`"cold": `+wantCold+`,`))
	})
}

// One fault per case, under its row in golive/README.md, "What `fill` refuses": exit 1, the reason, nothing written.
func TestFillRefuses(t *testing.T) {
	record := bundleHead + bundleLoad + bundleCold + bundleRun
	swap := func(from, to string) func(t *testing.T) string {
		return func(t *testing.T) string {
			if !strings.Contains(record, from) {
				t.Fatalf("no %q in the bundle", from)
			}
			folder, _ := bundle(t, strings.Replace(record, from, to, 1))
			return folder
		}
	}
	spoil := func(do func(t *testing.T, folder string)) func(t *testing.T) string {
		return func(t *testing.T) string {
			folder, _ := bundle(t, record)
			do(t, folder)
			return folder
		}
	}
	sums := func(from, to string) func(t *testing.T) string {
		return spoil(func(t *testing.T, folder string) {
			text, err := os.ReadFile(filepath.Join(folder, "SHA256SUMS"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(folder, "SHA256SUMS"), regexp.MustCompile(from).ReplaceAllString(string(text), to))
		})
	}
	remove := func(name string) func(t *testing.T) string {
		return spoil(func(t *testing.T, folder string) {
			if err := os.Remove(filepath.Join(folder, name)); err != nil {
				t.Fatal(err)
			}
		})
	}
	good := spoil(func(*testing.T, string) {})
	for _, c := range []struct {
		row, name string
		operator  string
		folder    func(t *testing.T) string
		want      string
	}{
		{"F1", "no SHA256SUMS", both, remove("SHA256SUMS"), "SHA256SUMS"},
		{"F1", "no record.txt", both, remove("record.txt"), "record.txt"},
		{"F1", "record.txt not listed", both, sums(`(?m)^.*record\.txt\n`, ""), "record.txt"},
		{"F2", "a name in another folder", both, sums(`\./step-1`, "../step-1"), "../step-1.json"},
		{"F2", "a link", both, spoil(func(t *testing.T, folder string) {
			step := filepath.Join(folder, "step-1.json")
			if err := os.Rename(step, step+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("step-1.json.real", step); err != nil {
				t.Fatal(err)
			}
		}), "step-1.json"},
		{"F3", "a listed file missing", both, remove("step-1.json"), "step-1.json"},
		{"F3", "a listed file changed that fill does not read", both, spoil(func(t *testing.T, folder string) {
			write(t, filepath.Join(folder, "step-1.json"), "{ }\n")
		}), "step-1.json"},
		{"F4", "another version", both, swap("version=2", "version=3"), "capacity-record"},
		{"F5", "no run line", both, swap(bundleRun, ""), "run"},
		{"F5", "two run lines", both, swap(bundleRun, bundleRun+bundleRun), "run"},
		{"F5", "an incomplete run line", both, swap(" outcome=baseline reason=_steady_held seconds=900\n", ""), "outcome"},
		{"F5", "uncommitted changes", both, swap("dirty=false", "dirty=true"), "dirty"},
		{"F5", "overrides", both, swap("overrides=none", "overrides=CAPACITY_SCENARIOS"), "overrides"},
		{"F5", "not a baseline", both, swap("outcome=baseline", "outcome=rig_bound"), "outcome"},
		{"F6", "another commit", both, swap("commit=8c1f", "commit=9c1f"), "commit"},
		{"F6", "another machine", both, swap("machine=cell-1", "machine=cell-2"), "server.name"},
		{"F7", "no share", both, swap("offered=16000 share=0.001", "offered=16000"), "steady"},
		{"F7", "two shares in one scenario", both, swap("offered=10000 share=0.001", "offered=10000 share=0.002"), "sign-in"},
		{"F7", "a cold step at another rate", both, swap("kind=cold rate=50", "kind=cold rate=25"), "first-minute"},
		{"F7", "a cold step of another length", both, swap("kind=cold rate=50 seconds=60", "kind=cold rate=50 seconds=20"), "first-minute"},
		{"F7", "two cold steps", both, swap(bundleCold, strings.SplitAfter(bundleCold, "\n")[0]+bundleCold), "first-minute"},
		{"F8", "a share finer than 1 ppm", both, swap("offered=16000 share=0.001", "offered=16000 share=0.0000015"), "share"},
		{"F8", "a limit finer than 1 us", both, swap("bar.added=50", "bar.added=50.0005"), "bar.added"},
		{"F8", "a figure that is not a number", both, swap("added_p95=1.5", "added_p95=NaN"), "added_p95"},
		{"F8", "a figure beyond every record", both, swap("added_p95=1.5", "added_p95=18446744073709560"), "added_p95"},
		{"F8", "a cold figure that is not a number", both, swap("chunk_p50=1 ", "chunk_p50=NaN "), "chunk_p50"},
		{"F8", "a count that is not a number", both, swap("share=0.001 unfinished=1", "share=0.001 unfinished=none"), "unfinished"},
		{"F8", "two figures of three none", both, swap("added_p50=-0.02 added_p95=1.5 added_p99=2.7", "added_p50=none added_p95=1.5 added_p99=none"), "added_p50"},
		{"F9", "a cold part the bundle does not have", both, swap(bundleCold, ""), "cold"},
		{"F9", "a load part the bundle does not have", both, swap(bundleLoad, ""), "load"},
		{"F9", "a load the operator measured through the edge", operatorFile(`"load", "cold"`, `"load": "edge", "cold": "rig"`, `"load": `+wantLoad+`,`), good, "load"},
		{"F9", "a cold minute the record does not cover", operatorFile(`"load"`, `"load": "rig"`, ""), good, "cold"},
		{"F10", "a rig part written by hand", operatorFile(`"load", "cold"`, `"load": "rig", "cold": "rig"`, `"load": `+wantLoad+`,`), good, "load"},
		{"F10", "a bundle written by hand", operatorFile(`"load", "cold"`, `"load": "rig", "cold": "rig"`, `"bundle": {},`), good, "bundle"},
		{"F10", "nothing measured on the rig", operatorFile(`"load"`, `"load": "edge"`, `"load": `+wantLoad+`,`), good, "rig"},
		{"", "a rule of check broken", strings.Replace(both, `"tenants": 500`, `"tenants": 0`, 1), good, "level.tenants"},
		{"", "a member of the operator's twice", strings.Replace(both, `"version": 1,`, `"version": 1, "version": 1,`, 1), good, "version"},
	} {
		t.Run(strings.TrimSpace(c.row+" "+c.name), func(t *testing.T) {
			exit, out, errs := fillFrom(t, c.operator, c.folder(t))
			if exit != 1 || out != "" || !strings.Contains(errs, c.want) {
				t.Errorf("exit %d, output %q, error %q; want exit 1, no output and an error naming %s", exit, out, errs, c.want)
			}
		})
	}
}

func TestCheckExits(t *testing.T) {
	folder, _ := bundle(t, bundleHead+bundleLoad+bundleCold+bundleRun)
	_, passed, _ := fillFrom(t, both, folder)
	_, failed, _ := fillFrom(t, operatorFile(`"load", "cold", "restore", "faults"`, `"load": "rig", "cold": "rig"`,
		`"restore": {"runs_ms": [1, 1, 1, 1, 5], "unit_ms": 6, "bound_ms": 6, "complete": false},
		"faults": [{"dependency": "disk", "full": {"alert": "DiskFull", "fired": true}, "read-only": {"alert": "WriteErrors", "fired": false}}],`), folder)
	for _, c := range []struct {
		name, text     string
		exit           int
		stdout, stderr string
	}{
		{"passed", passed, 0, `product "shop" on "cell-1": load, cold, stop` + "\n", ""},
		{"not passed", failed, 3, `product "shop" on "cell-1": load, cold, restore, faults, stop` + "\nnot passed: restore.complete\nnot passed: faults[0].read-only.fired\n", ""},
		{"not a record", strings.Replace(passed, `"version": 1`, `"version": 2`, 1), 1, "", "golive: version: 2 is not a version this reader knows (1)\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "record.json")
			write(t, file, c.text)
			exit, out, errs := command(t, "check", file)
			if exit != c.exit || out != c.stdout || errs != c.stderr {
				t.Errorf("exit %d, output %q, errors %q; want %d, %q, %q", exit, out, errs, c.exit, c.stdout, c.stderr)
			}
		})
	}
	for _, args := range [][]string{{}, {"check"}, {"check", "a", "b"}, {"fill", "a"}, {"compare", "a"}, {"check", filepath.Join(t.TempDir(), "none")}, {"fill", filepath.Join(t.TempDir(), "none"), folder}} {
		if exit, out, errs := command(t, args...); exit != 2 || out != "" || errs == "" {
			t.Errorf("golive %q: exit %d, output %q, error %q; want exit 2 and only an error", args, exit, out, errs)
		}
	}
}
