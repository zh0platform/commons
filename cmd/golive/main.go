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
		for line := range strings.SplitSeq(err.Error(), "\n") {
			_, _ = fmt.Fprintln(stderr, "golive: "+line)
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
	var record *golive.Record
	if check {
		record, err = golive.Read(bytes.NewReader(text))
	} else if record, err = fill(text, args[2]); err == nil {
		err = golive.Write(stdout, record)
	}
	if err != nil {
		return fail(refused, err)
	} else if !check {
		return done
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
