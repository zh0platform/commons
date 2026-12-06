package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// listed gives markers and findings as the tests compare them: "line: limit; remove when exit" and "line: message".
func listed(markers []marker, findings []problem) ([]string, []string) {
	var gotMarkers, gotFindings []string
	for _, m := range markers {
		gotMarkers = append(gotMarkers, fmt.Sprintf("%d: %s; remove when %s", m.line, m.limit, m.exit))
	}
	for _, f := range findings {
		gotFindings = append(gotFindings, fmt.Sprintf("%d: %s", f.line, f.message))
	}
	return gotMarkers, gotFindings
}

// checkListed compares what a reader found with the wanted markers, exactly, and findings, each "line: <part of the
// message>".
func checkListed(t *testing.T, markers []marker, problems []problem, wantMarkers, wantFindings []string) {
	t.Helper()
	gotMarkers, gotFindings := listed(markers, problems)
	if !slices.Equal(gotMarkers, wantMarkers) {
		t.Errorf("markers = %q, want %q", gotMarkers, wantMarkers)
	}
	if !matchFindings(gotFindings, wantFindings) {
		t.Errorf("findings = %q, want %q", gotFindings, wantFindings)
	}
}

func TestMarkersInComments(t *testing.T) {
	for _, tc := range []struct {
		name, file, text string
		markers          []string
		// findings are "line: <part of the message>".
		findings []string
	}{
		{"a marker over two lines after a sentence", "a.ts", "// Exit statuses. workaround: `go run` reports 2 as 1, so a caller\n// sees only 0 or non-zero; remove when a consumer builds the binary instead.\n",
			[]string{"1: `go run` reports 2 as 1, so a caller sees only 0 or non-zero; remove when a consumer builds the binary instead"}, nil},
		{"a word that only starts with when", "a.sh", "# workaround: x; remove whenever ready\n", nil, []string{"1: workaround has no exit"}},
		{"a word that only ends with remove", "a.sh", "# workaround: x; theremove when ready\n", nil, []string{"1: workaround has no exit"}},
		{"a heading's mark inside an HTML comment", "a.md", "<!--\nworkaround: x; remove when the\n#42 fix ships\n-->\n", []string{"2: x; remove when the #42 fix ships"}, nil},
		{"the exit ends at its sentence", "a.sh", "# workaround: x; remove when y ships. Then more text.\n", []string{"1: x; remove when y ships"}, nil},
		{"the exit ends at a note", "a.sh", "# workaround: x; remove when y ships. choice: ops, a period\n# workaround: a; remove when b measured 2026-01-02: 3 s\n", []string{"1: x; remove when y ships", "2: a; remove when b"}, nil},
		{"a first marker does not borrow the second's exit", "a.sh", "# workaround: a.\n# Workaround: b; remove when c.\n", []string{"2: b; remove when c"}, []string{"1: no exit"}},
		{"remove when inside the limit", "a.sh", "# workaround: we cannot remove when busy; remove when x ships\n", []string{"1: we cannot remove when busy; remove when x ships"}, nil},
		{"remove when without its semicolon", "a.sh", "# workaround: a, remove when b\n", nil, []string{"1: one form"}},
		{"an empty limit", "a.sh", "# workaround: ; remove when b\n", nil, []string{"1: names no limit or no exit"}},
		{"an empty exit", "a.sh", "# workaround: a; remove when.\n", nil, []string{"1: names no limit or no exit"}},
		{"a line that explains the format", "a.sh", "# Write workaround: <limit>; remove when <exit>.\n", nil, nil},
		{"prose naming a workaround", "a.sh", "# a known workaround: restart it\n", nil, nil},
		{"no comment without the leader's space", "a.sh", "--flag workaround: a; remove when b\n://x workaround: a; remove when b\n", nil, nil},
		{"a comment after code", "a.ts", "const a = 1 // workaround: a; remove when b\n", nil, nil},
		{"a block comment", "a.dart", "/* first\n * workaround: a; remove when\n * b ships */\nconst x = 1;\n", []string{"2: a; remove when b ships"}, nil},
		{"an HTML comment", "a.html", "<!-- workaround: a; remove when b -->\n", []string{"1: a; remove when b"}, nil},
		{"links and versions hold no sentence end", "a.sh", "# workaround: a; remove when https://x.io/v1.2 is fixed in v1.2.3. Next\n", []string{"1: a; remove when https://x.io/v1.2 is fixed in v1.2.3"}, nil},
		{"repeated leaders, CRLF and a byte-order mark", "a.ts", "\ufeff/// workaround: a; remove when b\r\n", []string{"1: a; remove when b"}, nil},
		{"a code line ends the block", "a.sh", "# workaround: a\necho\n# remove when b\n", nil, []string{"1: no exit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers, problems := fileMarkers(tc.file, tc.text)
			checkListed(t, markers, problems, tc.markers, tc.findings)
		})
	}
}

func TestMarkersInMarkdown(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		markers    []string
		findings   []string
	}{
		{"a list item", "- workaround: a; remove when b\n", []string{"1: a; remove when b"}, nil},
		{"a quoted task item", "> - [ ] workaround: a; remove when b\n", []string{"1: a; remove when b"}, nil},
		{"an ordered item", "1) workaround: a; remove when b\n", []string{"1: a; remove when b"}, nil},
		{"a paragraph over two lines", "Known gap.\nWorkaround: a; remove when\nb ships.\n", []string{"2: a; remove when b ships"}, nil},
		{"a code span keeps a marker from starting", "See `x. Workaround: a; remove when b` here.\n", nil, nil},
		{"a code span inside a marker stays", "workaround: a `x` b; remove when c\n", []string{"1: a `x` b; remove when c"}, nil},
		{"an HTML comment", "<!-- workaround: a; remove when b -->\n<!--\nworkaround: c; remove when d\n-->\n", []string{"1: a; remove when b", "3: c; remove when d"}, nil},
		{"an HTML comment ends the paragraph above", "workaround: a\n<!-- ; remove when b -->\nworkaround: c; remove when d\n<!-- note: remove after v2 -->\n", []string{"3: c; remove when d"}, []string{"1: no exit"}},
		{"an HTML comment above its paragraph", "<!-- workaround: e; remove when f -->\nThe install step uses v1.\n", []string{"1: e; remove when f"}, nil},
		{"a comment's opening line is comment text", "<!-- #42 is open. Workaround: a; remove when b -->\n", []string{"1: a; remove when b"}, nil},
		{"a comment ends where its line holds the end", "<!-- workaround: a; remove when b --> see below\nThe next paragraph.\n", []string{"1: a; remove when b"}, nil},
		{"a fence is not read", "```\nworkaround: a; remove when b\n```\n", nil, nil},
		{"a comment opener in a fence opens nothing", "```\n<!--\n```\nworkaround: a\n# remove when b\n", nil, []string{"4: no exit"}},
		{"a list marker starts a new block", "- workaround: a\n- remove when b\n", nil, []string{"1: no exit"}},
		{"a heading ends a block", "workaround: a\n## remove when b\n", nil, []string{"1: no exit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers, problems := fileMarkers("docs/a.md", tc.text)
			checkListed(t, markers, problems, tc.markers, tc.findings)
		})
	}
}

// matchFindings reports whether each finding starts with the wanted line and holds the wanted words, one for one.
func matchFindings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index, w := range want {
		line, words, _ := strings.Cut(w, ": ")
		if !strings.HasPrefix(got[index], line+": ") || !strings.Contains(got[index], words) {
			return false
		}
	}
	return true
}

func TestNoteForm(t *testing.T) {
	for _, tc := range []struct {
		text string
		// finding holds words of the one basis finding, "" for none.
		finding string
		choice  bool
	}{
		{"measured: two stacks, 3m10s", "", false},
		{"startBound: Measured 2026-11-23: cold up", "", false},
		{"(derived: 2x the slowest)", "", false},
		{"Measured 2026-11-24, cold: 3m", "note is", false},
		{"derived from the docs", "note is", false},
		{"unmeasured: nothing", "has no basis", false},
		{"Derived 2026-1-2: x", "note is", false},
		{"a sensible choice for now", "note is", false},
		{"choice: design, a poll needs a period", "", true},
		{"choice: #42, #2", "", true},
		{"Choice 2026-12-06: Elephants (PLATFORM, 2026-11-22), a poll needs a period", "", true},
		{"derived: twice the slowest run. choice: design, SPEC \"Deadlines\" asks for an end", "", true},
		{"derived: SPEC \"ID token\" sets 30 s. choice: design, the checks need a tolerance", "derived note names", true},
		{"measured 2026-11-22: 0.47 s a batch (SPEC \"Capacity\")", "measured note names", false},
		{"derived: owner 2026-12-01, half of the standard's limit (SPEC \"Sessions\")", "", false},
		{"derived: OWNER 2026-12-01; Requirements FR-6", "", false},
		{"derived: owner, 2026-12-01 (FR-6), ... (SPEC \"Sessions\")", "derived note names", false},
		{"derived: owner 2026-12-011 per SPEC", "derived note names", false},
		{"measured: SPEC sizes it. derived: owner 2026-12-01, the same", "measured note names", false},
		{"derived: SPEC sets it. measured: REQUIREMENTS say so", "derived note names", false},
		{"Measured 2026-11-23: cold, 3 m. Derived 2026-12-05: doubled (requirements)", "derived note names", false},
		{"SPEC \"Deadlines\" names it. derived: twice the slowest run", "", false},
		{"derived: the provider's specs", "", false},
		{"derived: PLATFORM, \"Timeouts\"", "", false},
		{"derived: see PLATFORM.md, \"Timeouts\"", "derived note names", false},
		{"choice: 30 s", "choice", false},
		{"choice: , a poll needs a period", "choice", false},
		{"choice: operator, 200", "choice", false},
		{"choice: operator, 30 s.", "choice", false},
		{"choice: operator, 1e999", "choice", false},
		{"choice: operator, 30 s..", "choice", false},
		{"choice: operator, .", "choice", false},
		{"choice: operator, 30 s. measured: 2 s", "choice", false},
		{"measured: 2 s at most. choice: 30 s", "choice", false},
		{"choice: ops, 30 s. workaround: <limit>; remove when <exit>", "choice", false},
		{"choice: ops, a poll needs a period. workaround: <limit>; remove when <exit>", "", true},
	} {
		wrong, choice := judge(goKind, "x", 1, []textLine{{number: 1, text: tc.text}})
		got := ""
		if wrong != nil {
			got = wrong.message
		}
		if (tc.finding == "") != (wrong == nil) || !strings.Contains(got, tc.finding) || choice != tc.choice {
			t.Errorf("judge(%q) = %q, choice %v; want a finding with %q, choice %v", tc.text, got, choice, tc.finding, tc.choice)
		}
	}
}
