package golive

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

const maxFile = 1 << 20 // README, rules for every record: at most 1 MiB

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
	if err := errors.Join(record.faults(found)...); err != nil {
		return nil, err
	}
	return record, nil
}

// Write writes the record to w, or nothing when it breaks a rule Read refuses.
func Write(w io.Writer, record *Record) error {
	if err := errors.Join(record.faults(nil)...); err != nil {
		return err
	}
	text, err := json.Marshal(record, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	_, err = w.Write(append(text, '\n'))
	return err
}

// scan finds what decoding would take for a zero, null and -0, and returns the place of every value in text.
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
			if token.String() == "-0" {
				return nil, fmt.Errorf("%s: -0 is not a whole number from 0", at)
			}
		}
	}
}

// place writes a JSON pointer as README and the errors do: /load/0/rate is load[0].rate.
func place(pointer jsontext.Pointer) string {
	var at strings.Builder
	for name := range pointer.Tokens() {
		if name != "" && name[0] <= '9' { // no member's name starts with a digit
			at.WriteString("[" + name + "]")
		} else {
			at.WriteString("." + name)
		}
	}
	return strings.TrimPrefix(at.String(), ".")
}

// each calls visit for value and every value below it, by the names of the format; an embedded struct has the place of
// the one around it. A nil pointer is not visited, another absent optional member with its zero value.
func each(value reflect.Value, at string, optional bool, visit func(at string, value reflect.Value, optional bool)) {
	if value.Kind() == reflect.Pointer {
		if !value.IsNil() {
			each(value.Elem(), at, optional, visit)
		}
		return
	}
	visit(at, value, optional)
	switch value.Kind() {
	case reflect.Slice:
		for i := range value.Len() {
			each(value.Index(i), fmt.Sprintf("%s[%d]", at, i), false, visit)
		}
	case reflect.Struct:
		for i := range value.NumField() {
			below := at
			name, options, _ := strings.Cut(value.Type().Field(i).Tag.Get("json"), ",")
			if name != "" {
				below = strings.TrimPrefix(at+"."+name, ".")
			}
			each(value.Field(i), below, options != "", visit)
		}
	}
}
