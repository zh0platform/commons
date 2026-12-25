package golive

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxFile   = 1 << 20   // README, rules for every record: at most 1 MiB
	maxNumber = 1<<53 - 1 // the largest whole number every JSON reader holds exactly
)

// number is a whole number as the record writes it: no sign, fraction, exponent or leading zero.
var number = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// Read returns the record in r. The error names every rule it breaks, one line each, or the first fault of a text that
// is not a record at all.
func Read(r io.Reader) (*Record, error) {
	text, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(text) > maxFile {
		return nil, errors.New("the file is above 1 MiB")
	}
	found, err := scan(text)
	if err != nil {
		return nil, err
	}
	record := new(Record)
	if err := json.Unmarshal(text, record, json.RejectUnknownMembers(true)); err != nil {
		if semantic, ok := errors.AsType[*json.SemanticError](err); ok && semantic.JSONPointer != "" {
			return nil, fmt.Errorf("%s: %w", place(semantic.JSONPointer), err)
		}
		return nil, err
	}
	if err := errors.Join(append(unset(reflect.ValueOf(record).Elem(), "", found), record.faults()...)...); err != nil {
		return nil, err
	}
	return record, nil
}

// Write writes the record to w, or nothing when it breaks a rule Read refuses.
func Write(w io.Writer, record *Record) error {
	if err := errors.Join(record.faults()...); err != nil {
		return err
	}
	text, err := json.Marshal(record, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	_, err = w.Write(append(text, '\n'))
	return err
}

// scan finds what decoding would take for a zero: null, and a number not written as README asks. It returns the place
// of every value in text.
func scan(text []byte) (map[string]bool, error) {
	found := map[string]bool{}
	in := jsontext.NewDecoder(bytes.NewReader(text))
	for {
		token, err := in.ReadToken()
		if errors.Is(err, io.EOF) && len(found) > 0 {
			return found, nil
		} else if err != nil {
			return nil, err
		}
		at := place(in.StackPointer())
		found[at] = true
		switch token.Kind() {
		case 'n':
			return nil, fmt.Errorf("%s: null is not a value of the format", at)
		case '0':
			digits := token.String()
			if n, err := strconv.ParseInt(digits, 10, 64); !number.MatchString(digits) || err != nil || n > maxNumber {
				return nil, fmt.Errorf("%s: %s is not a whole number from 0 to %d", at, digits, maxNumber)
			}
		}
	}
}

// place writes a JSON pointer as README and the errors do: /load/0/rate is load[0].rate.
func place(pointer jsontext.Pointer) string {
	var at strings.Builder
	for name := range pointer.Tokens() {
		if number.MatchString(name) {
			at.WriteString("[" + name + "]")
		} else {
			at.WriteString(member("", name, at.Len() == 0))
		}
	}
	return at.String()
}

func member(at, name string, first bool) string {
	if first {
		return at + name
	}
	return at + "." + name
}

// unset names every required member below value that the text does not have, and every optional text it has empty.
func unset(value reflect.Value, at string, found map[string]bool) (faults []error) {
	each(value, at, func(at string, field reflect.Value, optional bool) {
		if !optional && !found[at] {
			faults = append(faults, fmt.Errorf("%s: absent", at))
		} else if optional && found[at] && field.Kind() == reflect.String && field.IsZero() {
			faults = append(faults, fmt.Errorf("%s: empty", at))
		}
	})
	return faults
}

// each calls visit for every struct member below value, by the names of the format; optional ones that are absent have
// their zero value. It does not go into an absent member.
func each(value reflect.Value, at string, visit func(at string, field reflect.Value, optional bool)) {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			each(value.Elem(), at, visit)
		}
	case reflect.Slice:
		for i := range value.Len() {
			each(value.Index(i), fmt.Sprintf("%s[%d]", at, i), visit)
		}
	case reflect.Struct:
		for i := range value.NumField() {
			name, options, _ := strings.Cut(value.Type().Field(i).Tag.Get("json"), ",")
			below := member(at, name, at == "")
			visit(below, value.Field(i), options != "")
			each(value.Field(i), below, visit)
		}
	}
}
