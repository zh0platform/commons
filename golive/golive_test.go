package golive_test

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zh0platform/commons/golive"
)

// examples are the product's and the server's record in README.md.
func examples(t *testing.T) (product, server string) {
	t.Helper()
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile("(?s)```json\n(.*?)```").FindAllSubmatch(readme, -1)
	if len(found) != 2 {
		t.Fatalf("README.md has %d examples, want 2", len(found))
	}
	return string(found[0][1]), string(found[1][1])
}

// change replaces the one occurrence of from.
func change(t *testing.T, text, from, to string) string {
	t.Helper()
	if n := strings.Count(text, from); n != 1 {
		t.Fatalf("%q occurs %d times in the example, want once", from, n)
	}
	return strings.Replace(text, from, to, 1)
}

// One fault planted in a README example per case, under the number of its row in README.md, "What `check` refuses";
// the error names the member.
func TestReadRefuses(t *testing.T) {
	product, server := examples(t)
	const steady = `"rate": 800, "offered": 16000, "seconds": 20, "lost": 0, "fail_share_ppm": 1000`
	const cold = `"offered": 3000, "completed": 2950, "refused": 41, "failed": 0, "unfinished": 9`
	for _, c := range []struct {
		row            int
		text, from, to string
		want           string
	}{
		{1, "", "", "", "EOF"},
		{1, "\ufeff" + server, "", "", "invalid character"},
		{1, "[]", "", "", "array"},
		{1, server, `"cell-1", "size"`, "\"cell\xff\", \"size\"", "UTF-8"},
		{2, server + "{}", "", "", "after top-level value"},
		{3, product, `"level": {`, `"stage": 1, "level": {`, "stage"},
		{3, product, `"commit"`, `"Commit"`, "Commit"},
		{4, product, `"level": {`, `"version": 1, "level": {`, "version"},
		{5, product, `"version": 1`, `"version": null`, "version"},
		{5, product, `"fail_share_ppm": 0`, `"fail_share_ppm": null`, "load[2].fail_share_ppm"},
		{5, product, `"DatabaseSlow", "fired": true`, `"DatabaseSlow", "fired": null`, "faults[0].slow.fired"},
		{5, product, `{"rate": 421, "cause": "latency"}`, `null`, "load[1].breaks"},
		{5, product, `"days_until_full": 333`, `"days_until_full": null`, "disk.days_until_full"},
		{5, product, `"p50_us": 786`, `"p50_us": null`, "load[0].bars[0].p50_us"},
		{5, server, `"covers"`, `"level": null, "covers"`, "level"},
		{6, product, `"version": 1,`, ``, "version"},
		{6, product, `, "plan": "standard"`, ``, "server.plan"},
		{6, product, `"DatabaseSlow", "fired": true`, `"DatabaseSlow"`, "faults[0].slow.fired"},
		{6, product, `{"alert": "SignInFailing", "fired": true, "none_expected"`, `{"none_expected"`, "faults[1].restart.alert"},
		{6, product, "240000,\n              \"complete\": true", `240000`, "restore.complete"},
		{6, product, steady, strings.Replace(steady, `"lost": 0, `, "", 1), "load[0].lost"},
		{6, product, `, "failed": 0`, ``, "cold[0].failed"},
		{6, server, `, "growth_bytes_per_day": 0`, ``, "disk.growth_bytes_per_day"},
		{7, product, `"tenants": 500`, `"tenants": "500"`, "level.tenants"},
		{7, product, `"tenants": 500`, `"tenants": 500.0`, "level.tenants"},
		{7, product, `"tenants": 500`, `"tenants": 5e2`, "level.tenants"},
		{7, product, `"tenants": 500`, `"tenants": 9007199254740992`, "level.tenants"},
		{7, server, `"growth_bytes_per_day": 0`, `"growth_bytes_per_day": -5`, "disk.growth_bytes_per_day"},
		{7, server, `"growth_bytes_per_day": 0`, `"growth_bytes_per_day": -0`, "disk.growth_bytes_per_day"},
		{8, server + strings.Repeat(" ", 1<<20), "", "", "1 MiB"},
		{9, product, `"version": 1,`, `"version": 2,`, "version"},
		{10, product, `"name": "shop"`, `"name": ""`, "subject.name"},
		{10, product, `["backup dump",`, `[" \t",`, "jobs[0]"},
		{10, product, `"5 s: back within the retry window"`, `""`, "faults[1].restart.none_expected"},
		{10, server, `"covers"`, `"measured": {"load": ""}, "covers"`, "measured.load"},
		{11, product, `"kind": "product"`, `"kind": "service"`, "subject.kind"},
		{12, server, `"kind": "server", "name": "cell-1"`, `"kind": "server", "name": "cell-2"`, "subject.name"},
		{13, product, `"8c1f0a`, `"8C1f0a`, "commit"},
		{13, product, `"8c1f0a`, `"c1f0a`, "commit"},
		{14, product, `"level": {"tenants": 500, "reference": "200 members and 2,000 orders per tenant"},`, ``, "level"},
		{14, server, `"covers"`, `"level": {"tenants": 1, "reference": "x"}, "covers"`, "level"},
		{14, product, `"kind": "product", "name": "shop"`, `"kind": "server", "name": "cell-1"`, "load"},
		{14, server, `"disk"],`, `"disk", "jobs"], "jobs": [],`, "jobs"},
		{15, product, `"tenants": 500`, `"tenants": 0`, "level.tenants"},
		{16, server, `["start", "stop", "disk"]`, `[]`, "covers"},
		{16, server, `"stop", "disk"]`, `"stop", "disk", "memory"]`, "covers"},
		{16, server, `"stop", "disk"]`, `"stop", "disk", "stop"]`, "covers"},
		{17, server, `"stop", "disk"]`, `"stop", "disk", "deploy"]`, "deploy"},
		{18, server, `"stop", "disk"]`, `"disk"]`, "stop"},
		{19, product, `"measured": {"load": "rig", "cold": "rig"},`, ``, "measured"},
		{19, server, `"covers"`, `"measured": {}, "covers"`, "measured"},
		{19, product, `{"load": "rig", "cold": "rig"}`, `{"load": "rig"}`, "measured.cold"},
		{19, product, `{"load": "rig", "cold": "rig"}`, `{"load": "rig", "cold": "lab"}`, "measured.cold"},
		{20, product, `{"load": "rig", "cold": "rig"}`, `{"load": "edge", "cold": "edge"}`, "bundle"},
		{20, server, `"covers"`, `"bundle": {"sha256": "` + strings.Repeat("a", 64) + `", "foreign_cpu_basis": "x"}, "covers"`, "bundle"},
		{21, product, `"4b7e1c`, `"4B7e1c`, "bundle.sha256"},
		{22, product, `"restarted": ["shop"]`, `"restarted": []`, "cold[0].restarted"},
		{22, product, `{"name": "request", "limit_us": 100000, "p50_us": 786`, `{"name": "page", "limit_us": 100000, "p50_us": 786`, "load[0].bars"},
		{22, product, `{"name": "request", "p50_us": 1210`, `{"name": "page", "p50_us": 1210`, "cold[0].bars"},
		{23, product, `"scenario": "updates"`, `"scenario": "steady"`, "load[2].scenario"},
		{23, product, `"name": "chunk"`, `"name": "request"`, "load[2].bars[1].name"},
		{23, product, `"dependency": "data volume"`, `"dependency": "database"`, "faults[2].dependency"},
		{23, product, `"partition maintenance"`, `"backup dump"`, "jobs[1]"},
		{23, product, `"restarted": ["shop"]`, `"restarted": ["shop", "shop"]`, "cold[0].restarted[1]"},
		{24, product, `"rate": 800`, `"rate": 0`, "load[0].rate"},
		{24, product, `"rate": 50, `, `"rate": 0, `, "cold[0].rate"},
		{24, product, `"offered": 16000`, `"offered": 0`, "load[0].offered"},
		{24, product, `"seconds": 20`, `"seconds": 0`, "load[0].seconds"},
		{24, product, `"lost": 3`, `"lost": 10151`, "load[1].lost"},
		{24, product, cold, `"offered": 3000, "completed": 1, "refused": 3000, "failed": 0, "unfinished": 1`, "cold[0].offered"},
		{24, product, cold, `"offered": 3000, "completed": 2949, "refused": 41, "failed": 0, "unfinished": 9`, "cold[0].offered"},
		{25, product, `"fail_share_ppm": 0`, `"fail_share_ppm": 1000001`, "load[2].fail_share_ppm"},
		{26, product, `"limit_us": 50000`, `"limit_us": 0`, "load[2].bars[1].limit_us"},
		{26, product, `"limit_us": 50000, `, ``, "load[2].bars[1].limit_us"},
		{26, product, `"p50_us": 1210`, `"limit_us": 0, "p50_us": 1210`, "limit_us"},
		{27, product, `"p50_us": 786`, `"p50_us": 2560`, "load[0].bars[0]"},
		{27, product, `"p99_us": 912000`, `"p99_us": 180399`, "cold[0].bars[0]"},
		{27, product, `"p50_us": 786, `, ``, "load[0].bars[0]"},
		{28, product, `{"rate": 421,`, `{"rate": 406,`, "load[1].breaks.rate"},
		{29, product, cold, `"offered": 3000, "completed": 0, "refused": 3000, "failed": 0, "unfinished": 0`, "cold[0].completed"},
		{30, product, `[4210, 4388, 4102, 4675, 4290]`, `[4210, 4388, 4675, 4290]`, "start.runs_ms"},
		{30, product, `[182400, 176950, 190300, 185120, 179800]`, `[190300]`, "restore.runs_ms"},
		{31, product, `[4210,`, `[0,`, "start.runs_ms[0]"},
		{31, product, `"unit_ms": 60000`, `"unit_ms": 0`, "restore.unit_ms"},
		{32, product, `"bound_ms": 6000`, `"bound_ms": 5000`, "start.bound_ms"},
		{32, product, `"bound_ms": 6000`, `"bound_ms": 7000`, "start.bound_ms"},
		{32, product, `[4210, 4388, 4102, 4675, 4290], "unit_ms": 1000, "bound_ms": 6000`, `[5000, 1, 1, 1, 1], "unit_ms": 1000, "bound_ms": 7000`, "start.bound_ms"},
		{33, server, `"growth_bytes_per_day": 0`, `"growth_bytes_per_day": 0, "days_until_full": 0`, "disk.days_until_full"},
		{34, product, `"days_until_full": 333,`, ``, "disk.days_until_full"},
		{34, product, `"days_until_full": 333`, `"days_until_full": 334`, "disk.days_until_full"},
		{35, product, `"DiskFreeLow", "free_bytes": 8000000000`, `"DiskFreeLow", "free_bytes": 0`, "disk.alert.free_bytes"},
		{36, product, `"slow": {"alert": "DatabaseSlow", "fired": true},`, ``, "faults[0]"},
		{36, product, `"dependency": "data volume",`, `"dependency": "data volume", "down": {"alert": "x", "fired": true},`, "faults[2]"},
	} {
		t.Run(fmt.Sprintf("row %d %s", c.row, c.want), func(t *testing.T) {
			text := c.text
			if c.from != "" {
				text = change(t, text, c.from, c.to)
			}
			if _, err := golive.Read(strings.NewReader(text)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want one naming %s", err, c.want)
			}
		})
	}
}

// Every rule a record breaks is reported, one line each.
func TestReadReportsEveryBrokenRule(t *testing.T) {
	product, _ := examples(t)
	text := change(t, product, `"tenants": 500`, `"tenants": 0`)
	text = change(t, text, `"bound_ms": 6000`, `"bound_ms": 5000`)
	text = change(t, text, `"rate": 800`, `"rate": 0`)
	_, err := golive.Read(strings.NewReader(text))
	if err == nil {
		t.Fatal("no error")
	}
	lines := strings.Split(err.Error(), "\n")
	for _, member := range []string{"level.tenants", "start.bound_ms", "load[0].rate"} {
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, member+": ") }) {
			t.Errorf("no line for %s in:\n%v", member, err)
		}
	}
	if len(lines) != 3 {
		t.Errorf("%d lines, want 3:\n%v", len(lines), err)
	}
}

// What is well-formed is a record however bad the result, and Write returns it as it was read: the README's own text,
// its members in the README's order.
func TestReadAcceptsAndWriteReturnsIt(t *testing.T) {
	product, server := examples(t)
	for _, c := range []struct {
		name, text, from, to string
		notPassed            []string
	}{
		{"the product", product, "", "", []string{"faults[1].slow.fired"}},
		{"the server", server, "", "", nil},
		{"a restore not complete", product, `"complete": true`, `"complete": false`, []string{"restore.complete", "faults[1].slow.fired"}},
		{"a p99 above its limit", product, `"p99_us": 7722`, `"p99_us": 7722000`, []string{"faults[1].slow.fired"}},
		{"no scheduled job", product, `["backup dump", "partition maintenance"]`, `[]`, []string{"faults[1].slow.fired"}},
		{"one name in load and cold", product, `"scenario": "first-minute"`, `"scenario": "steady"`, []string{"faults[1].slow.fired"}},
		{"a bar nothing reached", product, `, "p50_us": 1204, "p95_us": 6310, "p99_us": 11870`, ``, []string{"faults[1].slow.fired"}},
		{"a bound on an exact unit", server, `[61200, 58900, 64750, 60300, 59800], "unit_ms": 1000, "bound_ms": 78000`, `[5000, 1, 1, 1, 1], "unit_ms": 1000, "bound_ms": 6000`, nil},
		{"full within the day", server, `"free_bytes": 150000000000, "growth_bytes_per_day": 0`, `"free_bytes": 1, "growth_bytes_per_day": 2, "days_until_full": 0`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := c.text
			if c.from != "" {
				text = change(t, text, c.from, c.to)
			}
			record, err := golive.Read(strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			if got := record.NotPassed(); !slices.Equal(got, c.notPassed) {
				t.Errorf("not passed %q, want %q", got, c.notPassed)
			}
			var written bytes.Buffer
			if err := golive.Write(&written, record); err != nil {
				t.Fatal(err)
			}
			if squeeze(written.String()) != squeeze(text) {
				t.Errorf("written:\n%s\nread:\n%s", &written, text)
			}
			if !strings.HasPrefix(written.String(), "{\n  \"version\": 1,\n") || !strings.HasSuffix(written.String(), "\n}\n") {
				t.Errorf("not indented by two spaces and ended by a line break:\n%s", &written)
			}
		})
	}
}

// squeeze removes the white space outside strings.
func squeeze(text string) string {
	return regexp.MustCompile(`("[^"]*")|\s+`).ReplaceAllString(text, "$1")
}

// Write applies Read's rules to a record made in code and writes nothing when one is broken.
func TestWriteRefuses(t *testing.T) {
	product, _ := examples(t)
	for member, spoil := range map[string]func(*golive.Record){
		"version":                   func(r *golive.Record) { r.Version = 0 },
		"subject.name":              func(r *golive.Record) { r.Subject.Name = "" },
		"commit":                    func(r *golive.Record) { r.Commit = "main" },
		"covers":                    func(r *golive.Record) { r.Covers = nil },
		"cold":                      func(r *golive.Record) { r.Cold = nil },
		"load":                      func(r *golive.Record) { r.Load = []golive.Load{} },
		"measured.load":             func(r *golive.Record) { r.Measured.Load = "" },
		"load[0].lost":              func(r *golive.Record) { r.Load[0].Lost = -1 },
		"load[0].bars[0].limit_us":  func(r *golive.Record) { r.Load[0].Bars[0].LimitUS = 1 << 53 },
		"start.bound_ms":            func(r *golive.Record) { r.Start.BoundMS++ },
		"disk.growth_bytes_per_day": func(r *golive.Record) { r.Disk.GrowthBytesPerDay = -5 },
		"faults[1].slow.alert":      func(r *golive.Record) { r.Faults[1].Slow.Alert = "" },
	} {
		t.Run(member, func(t *testing.T) {
			record, err := golive.Read(strings.NewReader(product))
			if err != nil {
				t.Fatal(err)
			}
			spoil(record)
			var written bytes.Buffer
			if err := golive.Write(&written, record); err == nil || !strings.Contains(err.Error(), member+": ") || written.Len() != 0 {
				t.Errorf("error %v and %d bytes written, want one naming %s and none", err, written.Len(), member)
			}
		})
	}
}
