package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestIDFields(t *testing.T) {
	cases := []struct {
		field string
		want  []string
	}{
		{"FR-009B", []string{"FR-009B"}},
		{"H-03", []string{"H-03"}},
		{"G-9–G-14", []string{"G-9", "G-10", "G-11", "G-12", "G-13", "G-14"}},
		{"NFR-010–NFR-012", []string{"NFR-010", "NFR-011", "NFR-012"}},
		{"NFR-098–NFR-101", []string{"NFR-098", "NFR-099", "NFR-100", "NFR-101"}},
		{"R-9–R-10", []string{"R-9", "R-10"}},
		{"R-9 – R-10", []string{"R-9", "R-10"}},
		{"G-9-G-14", []string{"G-9-G-14"}},
	}
	for _, tc := range cases {
		got, err := idsOfField(tc.field)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("idsOfField(%q) = %v, %v, want %v", tc.field, got, err, tc.want)
		}
	}
}

func TestIDFieldsRejected(t *testing.T) {
	cases := []struct{ field, want string }{
		{"G-9—G-14", "not an id"},
		{"G-1 G-2", "not an id"},
		{"FR", "not an id"},
		{"-FR1", "not an id"},
		{"NFR-9–NFR-010", "width"},
		{"NFR-009–NFR-10", "width"},
		{"FR-009A–FR-009C", "<prefix>-<digits>"},
		{"G-3–G-3", "larger"},
		{"G-1–H-3", "same prefix"},
		{"G-1–G-1001", "1000"},
	}
	for _, tc := range cases {
		_, err := idsOfField(tc.field)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("idsOfField(%q) = %v, want an error naming %q", tc.field, err, tc.want)
		}
	}
}

func TestIDRangeBound(t *testing.T) {
	got, err := idsOfField("G-1–G-1000")
	if err != nil || len(got) != 1000 || got[999] != "G-1000" {
		t.Errorf("idsOfField(G-1–G-1000) = %d ids, %v, want 1000 ending at G-1000", len(got), err)
	}
	if _, err := idsOfField(fmt.Sprintf("G-0001–G-%04d", 1001)); err == nil {
		t.Errorf("idsOfField(a range of 1001) succeeded, want an error")
	}
	if _, err := idsOfField("G-0–G-9223372036854775807"); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("idsOfField(G-0 to the largest int) = %v, want the bound's error", err)
	}
	last := []string{"G-9223372036854775806", "G-9223372036854775807"}
	if got, err := idsOfField(last[0] + "–" + last[1]); err != nil || !slices.Equal(got, last) {
		t.Errorf("idsOfField(the two largest) = %v, %v, want %v", got, err, last)
	}
}
