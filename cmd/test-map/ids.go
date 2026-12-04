package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// maxRangeMembers bounds one range, so a typed G-1–G-100000 does not expand. derived: the largest range in the maps
// this format was drawn from has nine members.
const maxRangeMembers = 1000

// rangeDash is the en dash that joins the two ends of a range in a table cell.
const rangeDash = "–"

var (
	// idForm: letters, digits and hyphens, with a hyphen inside (FR-009B, H-03, G-12).
	idForm = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)+$`)
	// rangeEndForm: an end that can bound a range, <prefix>-<digits>.
	rangeEndForm = regexp.MustCompile(`^([A-Za-z0-9]+(?:-[A-Za-z0-9]+)*)-([0-9]+)$`)
)

// idsOfField reads one comma-separated field of an id cell: an id, or a range of two ids joined by an en dash.
func idsOfField(field string) ([]string, error) {
	start, end, isRange := strings.Cut(field, rangeDash)
	if !isRange {
		if !idForm.MatchString(field) {
			return nil, fmt.Errorf("%q is not an id (letters, digits and hyphens) nor a range joined by an en dash (–)", field)
		}
		return []string{field}, nil
	}
	return expandRange(strings.TrimSpace(start), strings.TrimSpace(end))
}

// expandRange counts from start to end by number. A start written with a leading zero keeps its width for every
// member, and the end must be written in that width.
func expandRange(start, end string) ([]string, error) {
	startParts := rangeEndForm.FindStringSubmatch(start)
	endParts := rangeEndForm.FindStringSubmatch(end)
	if startParts == nil || endParts == nil {
		return nil, fmt.Errorf("%s%s%s: both ends of a range must be <prefix>-<digits>", start, rangeDash, end)
	}
	prefix, startDigits, endDigits := startParts[1], startParts[2], endParts[2]
	if endParts[1] != prefix {
		return nil, fmt.Errorf("%s%s%s: both ends of a range need the same prefix", start, rangeDash, end)
	}
	first, err := strconv.Atoi(startDigits)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", start, err)
	}
	last, err := strconv.Atoi(endDigits)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", end, err)
	}
	if last <= first {
		return nil, fmt.Errorf("%s%s%s: the second end must be larger than the first", start, rangeDash, end)
	}
	if last-first >= maxRangeMembers {
		return nil, fmt.Errorf("%s%s%s: a range holds at most %d ids", start, rangeDash, end, maxRangeMembers)
	}
	width := 0
	if len(startDigits) > 1 && startDigits[0] == '0' {
		width = len(startDigits)
	}
	if fmt.Sprintf("%0*d", width, last) != endDigits {
		return nil, fmt.Errorf("%s%s%s: the end must be written in the start's width (%s-%0*d)", start, rangeDash, end, prefix, width, last)
	}
	// Counted up from first, so a range ending at the largest int ends instead of wrapping around.
	ids := make([]string, 0, last-first+1)
	for offset := range last - first + 1 {
		ids = append(ids, fmt.Sprintf("%s-%0*d", prefix, width, first+offset))
	}
	return ids, nil
}
