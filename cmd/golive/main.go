// Command golive checks a go-live record, or finishes one from a capacity bundle (golive/README.md):
//
//	golive check <record>
//	golive fill <operator's file> <bundle folder>
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/zh0platform/commons/golive"
)

// The exits of golive/README.md, "The command".
const (
	done      = 0
	refused   = 1
	unusable  = 2
	notPassed = 3
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fail := func(exit int, err error) int {
		for line := range strings.Lines(err.Error()) {
			_, _ = fmt.Fprintln(stderr, "golive: "+strings.TrimSuffix(line, "\n"))
		}
		return exit
	}
	check := len(args) == 2 && args[0] == "check"
	if !check && (len(args) != 3 || args[0] != "fill") {
		return fail(unusable, fmt.Errorf("usage: golive check <record> | golive fill <operator's file> <bundle folder>"))
	}
	text, err := os.ReadFile(args[1])
	if err != nil {
		return fail(unusable, err)
	}
	if !check {
		record, err := fill(text, args[2])
		if err != nil {
			return fail(refused, err)
		}
		if err := golive.Write(stdout, record); err != nil {
			return fail(refused, err)
		}
		return done
	}
	record, err := golive.Read(bytes.NewReader(text))
	if err != nil {
		return fail(refused, err)
	}
	_, _ = fmt.Fprintf(stdout, "%s %q on %q: %s\n", record.Subject.Kind, record.Subject.Name, record.Server.Name, strings.Join(record.Covers, ", "))
	missed := record.NotPassed()
	for _, member := range missed {
		_, _ = fmt.Fprintln(stdout, "not passed: "+member)
	}
	if len(missed) > 0 {
		return notPassed
	}
	return done
}
