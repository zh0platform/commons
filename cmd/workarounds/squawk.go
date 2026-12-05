package main

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/zh0platform/commons/internal/format"
)

var (
	sentenceBreak = regexp.MustCompile(`[.!?]\s+`)
	leadingNumber = regexp.MustCompile(`^[0-9]+`)
)

// directive is a squawk ignore: the word squawk-ignore or squawk-ignore-file, then a space or the line's end.
var directive = regexp.MustCompile(`^squawk-ignore(-file)?(\s|$)`)

// squawkMarkers reads a SQL comment block. Each squawk ignore, in line order, owns its reason: the text after a
// second `--` on its line when it holds `; remove when`, or else the nearest sentence holding `; remove when` that no
// earlier ignore claimed above it. The block's unclaimed lines are then read for markers of their own.
func squawkMarkers(block []textLine) ([]marker, []problem) {
	claimed := make([]bool, len(block))
	var markers []marker
	var problems []problem
	previous := 0
	for index, line := range block {
		if !directive.MatchString(line.text) {
			continue
		}
		claimed[index] = true
		candidates := block[previous:index]
		_, reason, own := strings.Cut(line.text, " -- ")
		if own = own && formMiddle.MatchString(reason); own {
			candidates = []textLine{{number: line.number, text: reason}}
		}
		found, wrong, from := squawkReason(candidates, line.number)
		if wrong != nil {
			problems = append(problems, *wrong)
		} else if found != nil {
			markers = append(markers, *found)
		}
		// A reason on the ignore's own line claims no other line; one above claims the lines it uses.
		for claim, candidate := range candidates {
			claimed[previous+claim] = claimed[previous+claim] || !own && from >= 0 && candidate.number >= from
		}
		previous = index + 1
	}
	for start := 0; start < len(block); start++ {
		if claimed[start] {
			continue
		}
		end := start
		for end < len(block) && !claimed[end] {
			end++
		}
		found, wrong := blockMarkers(block[start:end], false)
		markers, problems = append(markers, found...), append(problems, wrong...)
		start = end
	}
	return markers, problems
}

// squawkReason reads an ignore's reason from its candidate lines: the last sentence holding `; remove when`, from a
// `workaround:` word in it if there is one. It returns the marker listed at the ignore's line, or the finding, and
// the number of the first line the reason uses (-1 when none).
func squawkReason(lines []textLine, line int) (*marker, *problem, int) {
	text, starts, numbers := joinLines(lines)
	matches := removeWhen.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return nil, &problem{line, squawkKind, "squawk-ignore gives no reason in the one form <limit>; remove when <exit>; write it on the comment lines beside it, or after a second -- on its line"}, -1
	}
	at, start := matches[len(matches)-1][0], 0
	for _, end := range sentenceBreak.FindAllStringIndex(text[:at], -1) {
		start = end[1]
	}
	if word := markerWord.FindStringIndex(text[start:at]); word != nil {
		start += word[1]
	}
	found, wrong := parseMarker(text[start:], line, squawkKind)
	first, _ := slices.BinarySearch(starts, start+1)
	return found, wrong, numbers[first-1]
}

// squawkDirectives returns a migration's squawk ignores as written, without a reason after a second `--`.
func squawkDirectives(text string) []textLine {
	var directives []textLine
	for _, block := range commentBlocks(format.Lines(text), true) {
		for _, line := range block {
			if directive.MatchString(line.text) {
				directive, _, _ := strings.Cut(line.text, " -- ")
				directives = append(directives, textLine{number: line.number, text: directive})
			}
		}
	}
	return directives
}

// belowFloor returns the migrations the floor freezes: the floor and the .sql files of its folder ordered before it
// by their leading number, then their name. The floor must be a tracked .sql file with a leading number.
func belowFloor(floor string, tracked []string) (map[string]bool, error) {
	if !slices.Contains(tracked, floor) || path.Ext(floor) != ".sql" {
		return nil, fmt.Errorf("-squawk-floor %s is not a tracked .sql file: name the newest frozen migration", quoted(floor))
	}
	if !leadingNumber.MatchString(path.Base(floor)) {
		return nil, fmt.Errorf("-squawk-floor %s has no leading number to order the migrations by", quoted(floor))
	}
	below := map[string]bool{}
	for _, file := range tracked {
		if path.Dir(file) == path.Dir(floor) && path.Ext(file) == ".sql" && leadingNumber.MatchString(path.Base(file)) &&
			compareMigrations(path.Base(file), path.Base(floor)) <= 0 {
			below[file] = true
		}
	}
	return below, nil
}

// compareMigrations orders migration names by their leading number, of any length, then bytewise.
func compareMigrations(a, b string) int {
	numberA := strings.TrimLeft(leadingNumber.FindString(a), "0")
	numberB := strings.TrimLeft(leadingNumber.FindString(b), "0")
	return cmp.Or(cmp.Compare(len(numberA), len(numberB)), strings.Compare(numberA, numberB), strings.Compare(a, b))
}
