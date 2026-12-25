package golive

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

const maxNumber = 1<<53 - 1 // the largest whole number every JSON reader holds exactly

// The names the format allows (README.md).
var parts = []string{"load", "cold", "start", "stop", "restore", "deploy", "rollback", "disk", "jobs", "faults"}

var (
	commit = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256 = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// rules collects the broken ones.
type rules []error

// must adds a fault at a member unless ok.
func (r *rules) must(ok bool, at, format string, args ...any) {
	if !ok {
		*r = append(*r, fmt.Errorf(at+": "+format, args...))
	}
}

// once wants every name in a list a single time; at says where the i-th one is.
func (r *rules) once(names []string, at func(i int) string) {
	for i, name := range names {
		r.must(slices.Index(names, name) == i, at(i), "%q is there twice", name)
	}
}

// NotPassed names each member that says the run did not pass: a restore not complete, an alert that did not fire.
func (r *Record) NotPassed() []string {
	var names []string
	each(reflect.ValueOf(r).Elem(), "", func(at string, field reflect.Value, _ bool) {
		if field.Kind() == reflect.Bool && !field.Bool() {
			names = append(names, at)
		}
	})
	return names
}

// faults is every rule of README.md, "What `check` refuses", that the record breaks, from row 9 on.
func (r *Record) faults() []error {
	var bad rules
	there := r.values(&bad)
	bad.must(r.Version == 1, "version", "%d is not a version this reader knows (1)", r.Version)
	bad.must(commit.MatchString(r.Commit), "commit", "not 40 lowercase hex digits")
	bad.must(len(r.Covers) > 0, "covers", "empty")
	bad.once(r.Covers, func(int) string { return "covers" })
	for _, name := range r.Covers {
		bad.must(slices.Contains(parts, name), "covers", "%q is not a part of the format", name)
	}
	for _, part := range parts {
		covered := slices.Contains(r.Covers, part)
		bad.must(!covered || there[part], part, "covered, but absent")
		bad.must(covered || !there[part], part, "present, but not in covers")
	}
	r.head(&bad, there)
	r.measured(&bad, there)
	for i := range r.Load {
		r.Load[i].check(&bad, fmt.Sprintf("load[%d]", i))
	}
	for i := range r.Cold {
		r.Cold[i].check(&bad, fmt.Sprintf("cold[%d]", i))
	}
	bad.once(names(r.Load, func(l Load) string { return l.Scenario }), func(i int) string { return fmt.Sprintf("load[%d].scenario", i) })
	bad.once(names(r.Cold, func(c Cold) string { return c.Scenario }), func(i int) string { return fmt.Sprintf("cold[%d].scenario", i) })
	bad.once(r.Jobs, func(i int) string { return fmt.Sprintf("jobs[%d]", i) })
	bad.once(names(r.Faults, func(f FaultSet) string { return f.Dependency }), func(i int) string { return fmt.Sprintf("faults[%d].dependency", i) })
	r.timings(&bad)
	if r.Disk != nil {
		r.Disk.check(&bad)
	}
	for i, f := range r.Faults {
		network := f.Down != nil && f.Slow != nil && f.Restart != nil && f.Full == nil && f.ReadOnly == nil
		disk := f.Down == nil && f.Slow == nil && f.Restart == nil && f.Full != nil && f.ReadOnly != nil
		bad.must(network || disk, fmt.Sprintf("faults[%d]", i), "its tests are neither down, slow and restart nor full and read-only")
	}
	return bad
}

func names[T any](list []T, name func(T) string) []string {
	all := make([]string, len(list))
	for i := range list {
		all[i] = name(list[i])
	}
	return all
}

// values checks what holds for every string and number, and returns the top-level members that are there.
func (r *Record) values(bad *rules) map[string]bool {
	there := map[string]bool{}
	text := func(at, value string) { bad.must(strings.TrimSpace(value) != "", at, "empty") }
	number := func(at string, value int64) {
		bad.must(value >= 0 && value <= maxNumber, at, "%d is not a whole number from 0 to %d", value, maxNumber)
	}
	each(reflect.ValueOf(r).Elem(), "", func(at string, field reflect.Value, optional bool) {
		there[at] = !field.IsZero()
		if field.Kind() == reflect.Pointer && field.Type().Elem().Kind() == reflect.Int64 && !field.IsNil() {
			field = field.Elem()
		}
		switch value := field.Interface().(type) {
		case string:
			if !optional || value != "" {
				text(at, value)
			}
		case int64:
			number(at, value)
		case []string:
			for i := range value {
				text(fmt.Sprintf("%s[%d]", at, i), value[i])
			}
		case []int64:
			for i := range value {
				number(fmt.Sprintf("%s[%d]", at, i), value[i])
			}
		}
	})
	return there
}

func (r *Record) head(bad *rules, there map[string]bool) {
	switch r.Subject.Kind {
	case "product":
		bad.must(r.Level != nil, "level", "absent in a product's record")
	case "server":
		bad.must(r.Subject.Name == r.Server.Name, "subject.name", "%q is not the server's name %q", r.Subject.Name, r.Server.Name)
		for _, name := range []string{"level", "load", "cold"} {
			bad.must(!there[name], name, "present in a server's record")
		}
	default:
		bad.must(false, "subject.kind", "%q is neither product nor server", r.Subject.Kind)
	}
	if r.Level != nil {
		bad.must(r.Level.Tenants > 0, "level.tenants", "0")
	}
	bad.must(!there["jobs"] || there["load"], "jobs", "present without load")
	bad.must(r.Load == nil || len(r.Load) > 0, "load", "empty")
	bad.must(r.Cold == nil || len(r.Cold) > 0, "cold", "empty")
	bad.must(r.Faults == nil || len(r.Faults) > 0, "faults", "empty")
}

// measured checks how load and cold were measured, and the bundle behind a rig's figures.
func (r *Record) measured(bad *rules, there map[string]bool) {
	how := Measured{}
	if r.Measured != nil {
		how = *r.Measured
		bad.must(there["load"] || there["cold"], "measured", "present without load and cold")
	}
	for _, part := range []struct{ name, how string }{{"load", how.Load}, {"cold", how.Cold}} {
		at := "measured." + part.name
		if !there[part.name] {
			bad.must(part.how == "", at, "present without %s", part.name)
			continue
		}
		bad.must(part.how == "rig" || part.how == "edge", at, "%q is neither rig nor edge", part.how)
	}
	rig := how.Load == "rig" || how.Cold == "rig"
	bad.must(!rig || r.Bundle != nil, "bundle", "absent although a part is measured rig")
	bad.must(rig || r.Bundle == nil, "bundle", "present although no part is measured rig")
	if r.Bundle != nil {
		bad.must(sha256.MatchString(r.Bundle.SHA256), "bundle.sha256", "not 64 lowercase hex digits")
	}
}

func (l Load) check(bad *rules, at string) {
	bad.must(l.Rate > 0, at+".rate", "0")
	bad.must(l.Offered > 0, at+".offered", "0")
	bad.must(l.Seconds > 0, at+".seconds", "0")
	bad.must(l.Lost <= l.Offered, at+".lost", "%d, above the %d offered", l.Lost, l.Offered)
	bad.must(l.FailSharePPM <= 1_000_000, at+".fail_share_ppm", "%d, above 1000000", l.FailSharePPM)
	if l.Breaks != nil {
		bad.must(l.Breaks.Rate > l.Rate, at+".breaks.rate", "%d, not above the rate that passed, %d", l.Breaks.Rate, l.Rate)
	}
	bars := make([]ColdBar, len(l.Bars))
	for i, bar := range l.Bars {
		bad.must(bar.LimitUS > 0, fmt.Sprintf("%s.bars[%d].limit_us", at, i), "0")
		bars[i] = ColdBar{Name: bar.Name, P50US: bar.P50US, P95US: bar.P95US, P99US: bar.P99US}
	}
	checkBars(bad, at, bars)
}

func (c Cold) check(bad *rules, at string) {
	bad.must(c.Rate > 0, at+".rate", "0")
	bad.must(len(c.Restarted) > 0, at+".restarted", "empty")
	bad.once(c.Restarted, func(i int) string { return fmt.Sprintf("%s.restarted[%d]", at, i) })
	bad.must(c.Completed > 0, at+".completed", "0: a failed run, not a record")
	lost := c.Refused + c.Failed + c.Unfinished
	bad.must(c.Offered > 0, at+".offered", "0")
	bad.must(lost <= c.Offered, at+".offered", "%d, below the %d lost", c.Offered, lost)
	bad.must(c.Completed+lost >= c.Offered, at+".offered", "%d, above the %d with an outcome", c.Offered, c.Completed+lost)
	checkBars(bad, at, c.Bars)
}

// checkBars checks the names and the figures; a limit is the load entry's own.
func checkBars(bad *rules, at string, bars []ColdBar) {
	all := names(bars, func(b ColdBar) string { return b.Name })
	bad.must(slices.Contains(all, "request"), at+".bars", "none is named request")
	bad.once(all, func(i int) string { return fmt.Sprintf("%s.bars[%d].name", at, i) })
	for i, b := range bars {
		none := b.P50US == nil && b.P95US == nil && b.P99US == nil
		every := b.P50US != nil && b.P95US != nil && b.P99US != nil
		bad.must(none || every && *b.P50US <= *b.P95US && *b.P95US <= *b.P99US, fmt.Sprintf("%s.bars[%d]", at, i),
			"p50, p95 and p99 are not in rising order, or only some are there")
	}
}

func (r *Record) timings(bad *rules) {
	all := []struct {
		at     string
		timing *Timing
	}{{"start", r.Start}, {"stop", r.Stop}, {"restore", nil}, {"deploy", r.Deploy}, {"rollback", r.Rollback}}
	if r.Restore != nil {
		all[2].timing = &Timing{RunsMS: r.Restore.RunsMS, UnitMS: r.Restore.UnitMS, BoundMS: r.Restore.BoundMS}
	}
	for _, t := range all {
		if t.timing != nil {
			t.timing.check(bad, t.at)
		}
	}
}

func (t Timing) check(bad *rules, at string) {
	bad.must(len(t.RunsMS) >= 5, at+".runs_ms", "%d runs, fewer than five", len(t.RunsMS))
	for i, run := range t.RunsMS {
		bad.must(run > 0, fmt.Sprintf("%s.runs_ms[%d]", at, i), "0")
	}
	bad.must(t.UnitMS > 0, at+".unit_ms", "0")
	if len(t.RunsMS) > 0 && t.UnitMS > 0 {
		want := bound(slices.Max(t.RunsMS), t.UnitMS)
		bad.must(t.BoundMS == want, at+".bound_ms", "%d, want %d: the slowest run x 1.2, rounded up to the unit", t.BoundMS, want)
	}
}

// bound is the slowest run times 1.2, rounded up to the unit of the setting that uses it.
func bound(slowestMS, unitMS int64) int64 {
	return (6*slowestMS + 5*unitMS - 1) / (5 * unitMS) * unitMS
}

func (d Disk) check(bad *rules) {
	const at = "disk.days_until_full"
	switch {
	case d.GrowthBytesPerDay <= 0:
		bad.must(d.DaysUntilFull == nil, at, "present without growth")
	case d.DaysUntilFull == nil:
		bad.must(false, at, "absent although the disk grows")
	default:
		want := d.FreeBytes / d.GrowthBytesPerDay
		bad.must(*d.DaysUntilFull == want, at, "%d, want %d: the free space over the growth", *d.DaysUntilFull, want)
	}
	bad.must(d.Alert.FreeBytes > 0, "disk.alert.free_bytes", "0")
}
