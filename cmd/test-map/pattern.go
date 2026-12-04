package main

import (
	"errors"
	"fmt"
	"strings"
)

// maxExpansions bounds what brace groups may multiply to, so a typed run of groups cannot grow into millions of
// patterns. derived: the largest pattern in the maps this format was drawn from expands to two; 64 leaves room for
// three groups of four.
const maxExpansions = 64

// pattern is one `files` line's pattern: its brace alternatives expanded, each split into path segments.
type pattern [][]string

// compilePattern reads a pattern of the test map's declaration block. `*` and `?` stay inside one path segment;
// `**` is a whole segment and stands for zero or more folders before further segments, or for everything below
// (at least one segment) as the last one; `{a,b}` offers alternatives; every other character is literal.
func compilePattern(text string) (pattern, error) {
	if text == "" {
		return nil, errors.New("the pattern is empty")
	}
	expanded, err := expandBraces(text)
	if err != nil {
		return nil, err
	}
	compiled := make(pattern, 0, len(expanded))
	for _, alternative := range expanded {
		segments, err := splitSegments(alternative)
		if err != nil {
			return nil, err
		}
		compiled = append(compiled, segments)
	}
	return compiled, nil
}

// expandBraces turns `a{b,c}d` into `abd` and `acd`, group by group, from left to right.
func expandBraces(text string) ([]string, error) {
	open := strings.IndexByte(text, '{')
	shut := strings.IndexByte(text, '}')
	if open < 0 && shut < 0 {
		return []string{text}, nil
	}
	if open < 0 || shut < open {
		return nil, errors.New("a brace is without its partner: write {a,b}")
	}
	group := text[open+1 : shut]
	if strings.IndexByte(group, '{') >= 0 {
		return nil, errors.New("brace groups cannot be nested: write each combination as its own group")
	}
	alternatives := strings.Split(group, ",")
	if len(alternatives) < 2 {
		return nil, errors.New("a brace group needs at least two alternatives, {a,b}; write a single one without braces")
	}
	rests, err := expandBraces(text[shut+1:])
	if err != nil {
		return nil, err
	}
	var expanded []string
	for _, alternative := range alternatives {
		if alternative == "" {
			return nil, errors.New("a brace group has an empty alternative")
		}
		for _, rest := range rests {
			expanded = append(expanded, text[:open]+alternative+rest)
		}
	}
	if len(expanded) > maxExpansions {
		return nil, fmt.Errorf("the brace groups multiply to more than %d patterns: split the line", maxExpansions)
	}
	return expanded, nil
}

func splitSegments(path string) ([]string, error) {
	if strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return nil, fmt.Errorf("%q has a leading or trailing /: patterns start at the repository's top", path)
	}
	segments := strings.Split(path, "/")
	for _, segment := range segments {
		switch {
		case segment == "":
			return nil, fmt.Errorf("%q has an empty folder (//)", path)
		case segment == "." || segment == "..":
			return nil, fmt.Errorf("%q names `.` or `..`: write the path from the repository's top", path)
		case segment != "**" && strings.Contains(segment, "**"):
			return nil, fmt.Errorf("%q: `**` stands alone between slashes; use * inside a name", path)
		}
	}
	return segments, nil
}

// matches reports whether a tracked path, as Git lists it, matches any alternative of the pattern.
func (p pattern) matches(path string) bool {
	parts := strings.Split(path, "/")
	for _, segments := range p {
		if matchSegments(segments, parts) {
			return true
		}
	}
	return false
}

func matchSegments(segments, parts []string) bool {
	if len(segments) == 0 {
		return len(parts) == 0
	}
	if segments[0] == "**" {
		if len(segments) == 1 {
			return len(parts) > 0
		}
		for skip := 0; skip <= len(parts); skip++ {
			if matchSegments(segments[1:], parts[skip:]) {
				return true
			}
		}
		return false
	}
	return len(parts) > 0 && matchName(segments[0], parts[0]) && matchSegments(segments[1:], parts[1:])
}

// matchName matches one path segment: `*` is any run of characters, `?` exactly one, everything else itself.
func matchName(glob, name string) bool {
	g, n := []rune(glob), []rune(name)
	gi, ni := 0, 0
	starAt, resumeAt := -1, 0
	for ni < len(n) {
		switch {
		case gi < len(g) && g[gi] == '*':
			starAt, resumeAt = gi, ni
			gi++
		case gi < len(g) && (g[gi] == '?' || g[gi] == n[ni]):
			gi++
			ni++
		case starAt >= 0:
			resumeAt++
			gi, ni = starAt+1, resumeAt
		default:
			return false
		}
	}
	for gi < len(g) && g[gi] == '*' {
		gi++
	}
	return gi == len(g)
}
