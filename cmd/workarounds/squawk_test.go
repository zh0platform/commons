package main

import (
	"maps"
	"slices"
	"testing"
)

func TestSquawkIgnores(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		markers    []string
		findings   []string
	}{
		{"a reason after a second dash pair", "-- squawk-ignore ban-drop-column -- column gone; remove when v2 ships\nALTER TABLE a DROP COLUMN b;\n",
			[]string{"1: column gone; remove when v2 ships"}, nil},
		{"the sentence above the ignore", "-- The column is unused. Dropping is safe; remove when the backfill ends.\n-- squawk-ignore ban-drop-column\n",
			[]string{"2: Dropping is safe; remove when the backfill ends"}, nil},
		{"a word that only starts with the directive", "-- squawk-ignored in CI because x\n", nil, nil},
		{"a note after the second dash pair that is no reason", "-- Safe; remove when v2.\n-- squawk-ignore r -- see notes\n", []string{"2: Safe; remove when v2"}, nil},
		{"a note after the second dash pair not in the one form", "-- Safe; remove when v2.\n-- squawk-ignore r -- never remove when busy\n", []string{"2: Safe; remove when v2"}, nil},
		{"a bare comment line above the reason", "--\n-- workaround: w; remove when z.\n-- Reason a; remove when b.\n-- squawk-ignore r\n",
			[]string{"4: Reason a; remove when b", "2: w; remove when z"}, nil},
		{"no reason", "-- the reason is elsewhere\n-- squawk-ignore-file\n", nil, []string{"2: second --"}},
		{"two directives, one reason each", "-- a1; remove when e1.\n-- squawk-ignore r1\n-- a2; remove when e2.\n-- squawk-ignore r2\n",
			[]string{"2: a1; remove when e1", "4: a2; remove when e2"}, nil},
		{"a marker of its own below an ignore", "-- squawk-ignore r -- x; remove when y\n-- workaround: c; remove when d\n",
			[]string{"1: x; remove when y", "2: c; remove when d"}, nil},
		{"a bare dash pair does not split the block", "-- a; remove when\n--\n-- e ships.\n-- squawk-ignore r\n", []string{"4: a; remove when e ships"}, nil},
		{"a block comment ignore", "-- Locks briefly; remove when the table is split.\n/* squawk-ignore require-concurrent-index-creation */\n",
			[]string{"2: Locks briefly; remove when the table is split"}, nil},
		{"the marker word starts the limit", "-- Background. workaround: x; remove when y.\n-- squawk-ignore r\n", []string{"2: x; remove when y"}, nil},
		{"markers without an ignore", "-- workaround: a; remove when b\nSELECT 1;\n", []string{"1: a; remove when b"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers, problems := fileMarkers("db/001_a.sql", tc.text)
			checkListed(t, markers, problems, tc.markers, tc.findings)
		})
	}
}

func TestSquawkFloor(t *testing.T) {
	tracked := []string{"db/008_a.sql", "db/009_b.sql", "db/010_c.sql", "db/9_z.sql", "db/schema.sql", "other/001_x.sql", "db/notes.md"}
	below, err := belowFloor("db/009_b.sql", tracked)
	if want := []string{"db/008_a.sql", "db/009_b.sql"}; err != nil || !slices.Equal(slices.Sorted(maps.Keys(below)), want) {
		t.Errorf("belowFloor = %v, %v, want %q", below, err, want)
	}
	for _, floor := range []string{"db/011_untracked.sql", "db/notes.md", "db/schema.sql"} {
		if _, err := belowFloor(floor, tracked); err == nil {
			t.Errorf("belowFloor(%s) = nil, want a refusal", floor)
		}
	}
}
