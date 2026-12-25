package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zh0platform/commons/golive"
)

// fill finishes the operator's record with the parts the rig measured, from the bundle in folder.
func fill(operator []byte, folder string) (*golive.Record, error) {
	var members map[string]jsontext.Value
	if err := json.Unmarshal(operator, &members); err != nil {
		return nil, fmt.Errorf("the operator's file: %w", err)
	}
	var known struct {
		Commit   string          `json:"commit"`
		Server   golive.Server   `json:"server"`
		Measured golive.Measured `json:"measured"`
	}
	if err := json.Unmarshal(operator, &known); err != nil {
		return nil, fmt.Errorf("the operator's file: %w", err)
	}
	rig := map[string]bool{"load": known.Measured.Load == "rig", "cold": known.Measured.Cold == "rig"}
	if !rig["load"] && !rig["cold"] {
		return nil, errors.New("measured: the operator's file has no part measured rig, so nothing to fill")
	}
	for _, name := range []string{"load", "cold", "bundle"} {
		if _, there := members[name]; there && (rig[name] || name == "bundle") {
			return nil, fmt.Errorf("%s: comes from the bundle, not from the operator's file", name)
		}
	}
	lines, sums, err := openBundle(folder)
	if err != nil {
		return nil, err
	}
	run, err := only(lines, "run")
	if err != nil {
		return nil, err
	}
	for _, want := range []struct{ field, value, at string }{
		{"outcome", "baseline", "run outcome"}, {"dirty", "false", "run dirty"}, {"overrides", "none", "run overrides"},
		{"commit", known.Commit, "commit"}, {"machine", known.Server.Name, "server.name"},
	} {
		if got := run.value[want.field]; got != want.value {
			return nil, fmt.Errorf("%s: the bundle has %s=%s, want %q", want.at, want.field, got, want.value)
		}
	}
	bar, err := only(lines, "bar")
	if err != nil {
		return nil, err
	}
	load, cold, err := entries(lines, bar)
	if err != nil {
		return nil, err
	}
	for name, there := range map[string]bool{"load": len(load) > 0, "cold": len(cold) > 0} {
		if there != rig[name] {
			return nil, fmt.Errorf("%s: measured rig is %t in the operator's file, and in the bundle %t", name, rig[name], there)
		}
	}
	add := map[string]any{"bundle": golive.Bundle{SHA256: sums, ForeignCPUBasis: bar.value["basis"]}}
	if rig["load"] {
		add["load"] = load
	}
	if rig["cold"] {
		add["cold"] = cold
	}
	for name, value := range add {
		if members[name], err = json.Marshal(value); err != nil {
			return nil, err
		}
	}
	text, err := json.Marshal(members)
	if err != nil {
		return nil, err
	}
	return golive.Read(bytes.NewReader(text))
}

// line is one line of record.txt: a kind and its name=value pairs, in order.
type line struct {
	kind  string
	names []string
	value map[string]string
}

var listed = regexp.MustCompile(`^([0-9a-f]{64})  \./([^/]+)$`)

// openBundle checks every file SHA256SUMS lists and returns record.txt's lines and SHA256SUMS' own hash.
func openBundle(folder string) (lines []line, sums string, err error) {
	list, err := os.ReadFile(filepath.Join(folder, "SHA256SUMS"))
	if err != nil {
		return nil, "", err
	}
	var record []byte
	for entry := range strings.Lines(string(list)) {
		entry = strings.TrimSuffix(entry, "\n")
		found := listed.FindStringSubmatch(entry)
		if found == nil {
			return nil, "", fmt.Errorf("SHA256SUMS: %q is not a hash and a file of the bundle's folder", entry)
		}
		path := filepath.Join(folder, found[2])
		if info, err := os.Lstat(path); err != nil {
			return nil, "", err
		} else if !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("SHA256SUMS: %s is not a regular file", found[2])
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		if fmt.Sprintf("%x", sha256.Sum256(text)) != found[1] {
			return nil, "", fmt.Errorf("SHA256SUMS: %s has another hash", found[2])
		}
		if found[2] == "record.txt" {
			record = text
		}
	}
	if record == nil {
		return nil, "", errors.New("SHA256SUMS: record.txt is not listed")
	}
	first, rest, _ := strings.Cut(string(record), "\n")
	if first != "capacity-record version=2" {
		return nil, "", fmt.Errorf("record.txt: the first line is %q, want capacity-record version=2", first)
	}
	for text := range strings.Lines(rest) {
		fields := strings.Fields(text)
		if len(fields) == 0 {
			continue
		}
		l := line{kind: fields[0], value: map[string]string{}}
		for _, field := range fields[1:] {
			name, value, _ := strings.Cut(field, "=")
			l.names = append(l.names, name)
			l.value[name] = value
		}
		lines = append(lines, l)
	}
	return lines, fmt.Sprintf("%x", sha256.Sum256(list)), nil
}

// of is the lines of a kind.
func of(lines []line, kind string) []line {
	return slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.kind != kind })
}

// only is the one line of a kind.
func only(lines []line, kind string) (line, error) {
	found := of(lines, kind)
	if len(found) != 1 {
		return line{}, fmt.Errorf("record.txt: %d %s lines, want one", len(found), kind)
	}
	return found[0], nil
}

// entries turns each scenario line, with its steps, into an entry of load or cold.
func entries(lines []line, bar line) (load []golive.Load, cold []golive.Cold, err error) {
	for _, scenario := range of(lines, "scenario") {
		name := scenario.value["name"]
		steps := slices.DeleteFunc(of(lines, "step"), func(step line) bool {
			return step.value["scenario"] != name || step.value["kind"] == "warmup"
		})
		all := len(steps)
		steps = slices.DeleteFunc(steps, func(step line) bool {
			return step.value["verdict"] != "pass" || step.value["rate"] != scenario.value["lower"]
		})
		switch outcome := scenario.value["outcome"]; {
		case outcome == "held" || outcome == "knee":
			var entry golive.Load
			entry, err = loadEntry(scenario, steps, bar)
			load = append(load, entry)
		case outcome != "cold":
			err = fmt.Errorf("outcome %s in a baseline", outcome)
		case all != 1 || len(steps) != 1 || steps[0].value["kind"] != "cold" || steps[0].value["seconds"] != "60":
			err = fmt.Errorf("not one passing cold step of 60 s at rate %s", scenario.value["lower"])
		default:
			var entry golive.Cold
			entry, err = coldEntry(name, steps[0])
			cold = append(cold, entry)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("scenario %s: %w", name, err)
		}
	}
	return load, cold, nil
}

func loadEntry(scenario line, steps []line, bar line) (golive.Load, error) {
	entry := golive.Load{Scenario: scenario.value["name"]}
	if len(steps) == 0 {
		return entry, errors.New("no passing step at its rate")
	}
	share, there := steps[0].value["share"]
	if !there {
		return entry, errors.New("its steps name no share: the bundle is older than the record")
	}
	var bad errs
	var worst *big.Rat
	for _, step := range steps {
		if step.value["share"] != share {
			return entry, fmt.Errorf("its steps were judged by the shares %s and %s", share, step.value["share"])
		}
		offered, lost := bad.count(step, "offered"), bad.count(step, "refused")+bad.count(step, "failed")+bad.count(step, "unfinished")
		if offered == 0 {
			return entry, errors.New("a step without offered arrivals")
		}
		// The step with the largest share lost; on a tie the one with more offered, then the later one.
		if part := big.NewRat(lost, offered); worst == nil || cmp.Or(part.Cmp(worst), cmp.Compare(offered, entry.Offered)) >= 0 {
			worst, entry.Offered, entry.Lost, entry.Seconds = part, offered, lost, bad.count(step, "seconds")
		}
	}
	entry.Rate = bad.count(scenario, "lower")
	entry.FailSharePPM = bad.exact(steps[0], "share", 1_000_000)
	if scenario.value["outcome"] == "knee" {
		entry.Breaks = &golive.Breaks{Rate: bad.count(scenario, "upper"), Cause: scenario.value["first_fail"]}
	}
	for _, b := range bad.bars(steps) {
		limit := bad.exact(bar, "p99_ms", 1000)
		if b.Name != "request" {
			limit = bad.exact(steps[0], "bar."+b.Name, 1000)
		}
		entry.Bars = append(entry.Bars, golive.Bar{Name: b.Name, LimitUS: limit, Figures: b.Figures})
	}
	return entry, errors.Join(bad...)
}

func coldEntry(name string, step line) (golive.Cold, error) {
	var bad errs
	entry := golive.Cold{
		Scenario: name, Rate: bad.count(step, "rate"), Restarted: strings.Split(step.value["restarted"], ","),
		Offered: bad.count(step, "offered"), Completed: bad.count(step, "completed"), Refused: bad.count(step, "refused"),
		Failed: bad.count(step, "failed"), Unfinished: bad.count(step, "unfinished"), Bars: bad.bars([]line{step}),
	}
	return entry, errors.Join(bad...)
}

// errs collects the figures that cannot be copied.
type errs []error

// bars is the request bar and the script's own ones, each with its highest figures over the steps.
func (e *errs) bars(steps []line) []golive.ColdBar {
	bars := []golive.ColdBar{{Name: "request", Figures: e.highest(steps, "")}}
	for _, name := range steps[0].names {
		if own, ok := strings.CutPrefix(name, "bar."); ok {
			bars = append(bars, golive.ColdBar{Name: own, Figures: e.highest(steps, own+"_")})
		}
	}
	return bars
}

// highest is nil when no step has a value.
func (e *errs) highest(steps []line, prefix string) (high *golive.Figures) {
	p50, p95, p99 := prefix+"p50", prefix+"p95", prefix+"p99"
	for _, step := range steps {
		if step.value[p50] == "none" && step.value[p95] == "none" && step.value[p99] == "none" {
			continue
		}
		high = cmp.Or(high, new(golive.Figures)) // no figure is below 0
		high.P50US = max(high.P50US, e.micros(step, p50))
		high.P95US = max(high.P95US, e.micros(step, p95))
		high.P99US = max(high.P99US, e.micros(step, p99))
	}
	return high
}

var decimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?(e-?[0-9]+)?$`) // as judge.awk reads a number

// parse is a figure as the exact number its text says.
func (e *errs) parse(l line, name string) *big.Rat {
	text := l.value[name]
	if n, ok := new(big.Rat).SetString(text); ok && decimal.MatchString(text) {
		return n
	}
	*e = append(*e, fmt.Errorf("%s=%s is not a number", name, text))
	return new(big.Rat)
}

// micros is a latency in milliseconds as whole microseconds, the half rounded up. Below 0 is 0: the difference of two
// requests, smaller than what was measurable.
func (e *errs) micros(l line, name string) int64 {
	n := e.parse(l, name)
	if n.Sign() < 0 {
		return 0
	}
	us, err := strconv.ParseInt(n.Mul(n, big.NewRat(1000, 1)).FloatString(0), 10, 64)
	if err != nil {
		*e = append(*e, fmt.Errorf("%s=%s: %w", name, l.value[name], err))
	}
	return us
}

// exact is a figure times unit, which must be a whole number.
func (e *errs) exact(l line, name string, unit int64) int64 {
	n := e.parse(l, name)
	if n.Mul(n, big.NewRat(unit, 1)); !n.IsInt() || !n.Num().IsInt64() {
		*e = append(*e, fmt.Errorf("%s=%s times %d is not a whole number", name, l.value[name], unit))
		return 0
	}
	return n.Num().Int64()
}

func (e *errs) count(l line, name string) int64 {
	n, err := strconv.ParseInt(l.value[name], 10, 64)
	if err != nil || n < 0 {
		*e = append(*e, fmt.Errorf("%s=%s is not a count", name, l.value[name]))
		return 0
	}
	return n
}
