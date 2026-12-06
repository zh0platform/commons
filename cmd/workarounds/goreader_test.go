package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestGoLimits(t *testing.T) {
	const head = "package x\n\nimport \"time\"\n\n"
	for _, tc := range []struct {
		name, src string
		markers   []string
		// findings are "line: <part of the message>", lines counted in src after head's four.
		findings []string
	}{
		{"a duration without a note", "const startBound = 8 * time.Minute\n", nil, []string{"5: startBound has no basis"}},
		{"a noted duration", "// startBound: measured 2026-12-06: cold, 3m10s.\nconst startBound = 8 * time.Minute\n", nil, nil},
		{"a marked duration", "// workaround: a; remove when b\nconst x = time.Second\n", []string{"5: a; remove when b"}, nil},
		{"a note on its line", "const a = time.Second // derived: one tick\n", nil, nil},
		{"a group's comment covers no member", "// measured: x\nconst (\n\tminAge = time.Hour\n)\n", nil, []string{"7: minAge has no basis"}},
		{"a repeated member", "const (\n\t// measured: x\n\ta = time.Second\n\tb\n)\n", nil, []string{"8: b has no basis"}},
		{"a repeated member keeps the type", "const (\n\t// measured: x\n\ta time.Duration = 1\n\tb\n)\n", nil, []string{"8: b has no basis"}},
		{"each name of a spec", "const a, b = time.Second, 2 * time.Second\n", nil, []string{"5: a has no basis", "5: b has no basis"}},
		{"one comment for both names", "// measured: x\nconst a, b = time.Second, 2 * time.Second\n", nil, nil},
		{"a variable by its type", "var x time.Duration\n", nil, []string{"5: x has no basis"}},
		{"a sum of constants", "const exported = startBound + removeBound\n", nil, nil},
		{"a blank line detaches the comment", "// measured: x\n\nconst a = time.Second\n", nil, []string{"7: a has no basis"}},
		{"names in exactly the case", "const healthWait = \"240\"\nconst outbound = 3\nconst maxLinkHops = 40\nconst HTTPTimeout = 5\n", nil, []string{"5: healthWait has no basis", "8: HTTPTimeout has no basis"}},
		{"a text that is no number or duration", "type Problem string\n\nconst AdmissionLimit Problem = \"ADMISSION_LIMIT\"\nconst callTimeout = \"30s\"\n", nil, []string{"8: callTimeout has no basis"}},
		{"the note in prose", "// measured 3m on x64\nconst a = time.Second\n", nil, []string{"6: note is"}},
		{"a conversion of a number", "const a = time.Duration(30) * time.Second\nconst b = time.Duration(n)\n", nil, []string{"5: a has no basis"}},
		{"a constant inside a function", "func f() {\n\tconst a = time.Second\n\t_ = a\n}\n", nil, nil},
		{"inline bounds without a note", "import (\n\t\"context\"\n\t\"net/http\"\n)\n\nfunc f(ctx context.Context) {\n" +
			"\tctx, cancel := context.WithTimeout(ctx, 5*time.Second)\n\tdefer cancel()\n\t_ = time.After(time.Minute)\n" +
			"\t_ = time.NewTimer(2 * time.Second)\n\t_, _ = context.WithDeadline(ctx, time.Now().Add(time.Second))\n" +
			"\t_ = &http.Client{Timeout: 30 * time.Second}\n}\n", nil,
			[]string{"11: context.WithTimeout", "13: time.After", "14: time.NewTimer", "15: context.WithDeadline", "16: the Timeout field"}},
		{"inline bounds noted or named", "import \"context\"\n\nfunc f(ctx context.Context, wait time.Duration) {\n" +
			"\t// derived: x\n\tctx, cancel := context.WithTimeout(ctx, 5*time.Second)\n\tdefer cancel()\n\t<-time.After(wait)\n" +
			"\tselect {\n\tcase <-time.After(time.Second): // measured: y\n\t}\n\t_ = time.Now().Add(time.Hour)\n}\n", nil, nil},
		{"a select timeout is a bound", "func f(done chan int) {\n\tselect {\n\tcase <-done:\n\tcase <-time.After(time.Second):\n\t}\n}\n", nil, []string{"8: time.After"}},
		{"a Timeout field however it is set", "func f(c *http.Client) {\n\tc.Timeout = 30 * time.Second\n\t_ = []*http.Client{{Timeout: time.Second}}\n\t_ = net.Dialer{Timeout: time.Second}\n}\n", nil,
			[]string{"6: the Timeout field", "7: the Timeout field", "8: the Timeout field"}},
		{"the comment after the line above is not attached", "func f() {\n\t_ = time.After(time.Second) // derived: x\n\t_ = time.NewTimer(time.Second)\n}\n", nil, []string{"7: time.NewTimer"}},
		{"the cause forms", "import \"context\"\n\nfunc f(ctx context.Context) {\n\t_, _ = context.WithTimeoutCause(ctx, time.Second, nil)\n\t_, _ = context.WithDeadlineCause(ctx, time.Now().Add(time.Second), nil)\n}\n", nil,
			[]string{"8: context.WithTimeoutCause", "9: context.WithDeadlineCause"}},
		{"a pause is no bound", "func f() {\n\t<-time.After(5 * time.Millisecond)\n}\n", nil, nil},
		{"a line directive changes no line read", "//line g.go:1000\nfunc f() {\n\t// note\n\t_ = time.After(time.Second)\n}\n", nil, []string{"8: time.After"}},
		{"a comment after code lends no note", "func f() {\n\t/* a */ g() // derived: x\n\t_ = time.After(time.Second)\n}\n", nil, []string{"7: time.After"}},
		{"an elided map or array literal's keys are no fields", "func f() {\n\tconst Timeout = 0\n\t_ = []map[int]time.Duration{{Timeout: time.Second}}\n\t_ = map[int]map[int]time.Duration{1: {Timeout: time.Second}}\n\t_ = []time.Duration{Timeout: time.Second}\n\t_ = [][]*http.Client{{{Timeout: time.Second}}}\n}\n", nil,
			[]string{"10: the Timeout field"}},
		{"a comment beside code on the line above is not attached", "func f() {\n\t/* derived: x */ g()\n\t_ = time.After(time.Second)\n}\n", nil, []string{"7: time.After"}},
		{"a map key is no field", "func f() {\n\tconst Timeout = \"t\"\n\t_ = map[string]time.Duration{Timeout: time.Second}\n}\n", nil, nil},
		{"a bound inside a pause's argument", "func f() {\n\t<-time.After(d(time.NewTimer(time.Second)))\n}\n", nil, []string{"6: time.NewTimer"}},
		{"an incomplete marker on a limit is the marker's finding only", "// workaround: the runner is slow\nconst runBound = time.Minute\n", nil, []string{"5: workaround has no exit"}},
		{"a cite of the own spec without the owner", "// derived: SPEC \"Deadlines\" sets it\nconst runBound = time.Minute\n", nil, []string{"6: runBound's derived note names"}},
		{"a refused choice on an inline bound", "func f() {\n\t_ = time.After(time.Second) // choice: ops, 1 s\n}\n", nil, []string{"6: the inline bound of time.After's choice note"}},
		{"a pause in parentheses", "func f() {\n\t(<-time.After(5 * time.Millisecond))\n}\n", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := goMarkers(head + tc.src)
			checkListed(t, found.markers, found.problems, tc.markers, tc.findings)
		})
	}
	if found := goMarkers(head + "func f() {\n\t_ = time.After(time.Second) // derived: x\n}\n"); found.limits != 1 {
		t.Errorf("an inline bound counts %d limits, want 1", found.limits)
	}
	for src, want := range map[string]int{
		"type k int\n\nconst (\n\tfirst k = iota\n\tStreamLimit\n\tSearchTimeout\n)\n":     0,
		"const (\n\tA, B = iota, 7\n\tCWait, DWait\n)\n":                                   1,
		"type k int\n\nconst (\n\tXLimit k = iota\n\tYLimit k = 1 << iota\n)\n":            2,
		"const (\n\ta time.Duration = iota\n\tb\n)\n":                                      1,
		"const (\n\ta = 1 << iota\n\tbLimit\n)\n":                                          0,
		"var s struct{ iota [3]byte }\n\nconst (\n\tsize = len(s.iota)\n\tRetryLimit\n)\n": 1,
	} {
		if got := goMarkers(head + src).limits; got != want {
			t.Errorf("goMarkers(%q) counts %d limits, want %d", src, got, want)
		}
	}
	for src, want := range map[string]int{
		"// choice: design, x\nconst a, b = time.Second, 2 * time.Second\n":               2,
		"func f() {\n\t_ = time.After(time.Second) // choice: ops, a poll period\n}\n":    1,
		"// workaround: x; remove when y. choice: ops, a period\nconst a = time.Second\n": 0,
	} {
		if found := goMarkers(head + src); found.choices != want || len(found.problems) != 0 {
			t.Errorf("goMarkers(%q) = %d choices, findings %v; want %d, none", src, found.choices, found.problems, want)
		}
	}
}

// marginsOf reads Go files as the command does and returns the margin findings as "path:line: text".
func marginsOf(files map[string]string) []string {
	found := newReport()
	for name, src := range files {
		found.add(name, goMarkers(src))
	}
	found.resolveMargins()
	found.sort()
	var margins []string
	for _, e := range only(found.problems, func(e entry) bool { return e.kind == marginKind }) {
		margins = append(margins, fmt.Sprintf("%s:%d: %s", e.path, e.line, e.text))
	}
	return margins
}

func TestGoMargins(t *testing.T) {
	const head = "package x\n\nimport \"time\"\n\nconst base = time.Second // derived: x\n\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		// want holds "path:line: <part of the text>" for each margin.
		want []string
	}{
		{"a name plus a literal", map[string]string{"x/a.go": head + "const runBound = base + time.Second // derived: x\n"}, []string{"x/a.go:7: runBound is base"}},
		{"a literal minus a name and a chain", map[string]string{"x/a.go": head + "const (\n\taWait = 2*time.Second - base\n\tbWait = time.Second - base - 2\n)\n"}, []string{"x/a.go:8: aWait is base", "x/a.go:9: bWait is base"}},
		{"parentheses around the sum and the name", map[string]string{"x/a.go": head + "const (\n\taWait = (base + time.Second)\n\tbWait = (base) + 2\n\tcWait = time.Second + (base)\n)\n"}, []string{"x/a.go:8: aWait", "x/a.go:9: bWait", "x/a.go:10: cWait"}},
		{"in another file of the package", map[string]string{"x/a.go": head, "x/b.go": "package x\n\nimport \"time\"\n\nvar runBound time.Duration = base - 1\n"}, []string{"x/b.go:5: runBound is base"}},
		{"what passes", map[string]string{"x/a.go": head + "var n = 3\n\nconst (\n\taWait = 1 - (base + 2)\n\tbWait = base * 2\n\tcWait = base\n\tdWait = time.Duration(base) + time.Second\n\teWait = -base + time.Second\n\tfWait = base + cWait + 1\n\tgWait = n + time.Second\n\thWait = base + n\n)\n"}, nil},
		{"a marked margin", map[string]string{"x/a.go": head + "// workaround: x; remove when y\nconst runBound = base + time.Second\n"}, nil},
		{"another package of the folder", map[string]string{"x/a.go": head, "x/a_test.go": "package x_test\n\nimport \"time\"\n\nconst runBound = base + time.Second // derived: x\n"}, nil},
		{"another folder", map[string]string{"x/a.go": head, "y/a.go": "package x\n\nimport \"time\"\n\nconst runBound = base + time.Second // derived: x\n"}, nil},
		{"an enumeration's member", map[string]string{"x/a.go": "package x\n\nconst (\n\tfirst = iota\n\tSecondLimit\n)\n\nconst ThirdLimit = SecondLimit + 1 // derived: x\n"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := marginsOf(tc.files)
			if !matchFindings(got, tc.want) {
				t.Errorf("margins = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGoFileThatIsSkippedOrBroken(t *testing.T) {
	if found := goMarkers("// Code generated by x. DO NOT EDIT.\n\npackage x\n\nimport \"time\"\n\nconst a = time.Second\n"); found.markers != nil || found.problems != nil {
		t.Errorf("generated file = %v, want nothing read", found)
	}
	if found := goMarkers("package x\n\nimport t \"time\"\n\nconst a = t.Second\n"); len(found.problems) != 1 {
		t.Errorf("renamed import = %v, want one finding", found.problems)
	}
	findings := goMarkers("package x\n\nvar token = \"secret\" \"x\"\n").problems
	if gotMarkers, gotFindings := listed(nil, findings); gotMarkers != nil || !matchFindings(gotFindings, []string{"3: does not parse"}) || strings.Contains(gotFindings[0], `"x"`) {
		t.Errorf("broken file = %q, want one finding at its first error, without the file's text", gotFindings)
	}
}
