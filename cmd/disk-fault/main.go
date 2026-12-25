// Command disk-fault gives a product's test a disk that can be full or read-only: `disk-fault create <path> <MiB>`
// makes a small volume at an empty folder, `fill`, `read-only`, `restore` and `remove <path>` act on it, and on nothing
// it did not make. It runs as root on Linux. Exit 0: done, one line on standard output; 1: refused or failed, one line
// on standard error; 2: the command line is wrong.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const usage = "usage: disk-fault create <absolute path> <MiB, 64 to 16384> | disk-fault fill|read-only|restore|remove <absolute path>"

func main() {
	call, path, mib, err := parse(os.Args[1:])
	if err != nil {
		say(err)
		os.Exit(2)
	}
	done, err := run(call, path, mib)
	if err != nil {
		say(fmt.Errorf("%s %s: %w", call, path, err))
		os.Exit(1)
	}
	_, _ = fmt.Fprintf(os.Stdout, "disk-fault: %s: %s\n", path, done)
}

func parse(args []string) (call, path string, mib int64, err error) {
	want := 2
	if len(args) > 0 && args[0] == "create" {
		want = 3
	}
	if len(args) != want || !filepath.IsAbs(args[1]) {
		return "", "", 0, errors.New(usage)
	}
	switch args[0] {
	case "create":
		if mib, err = strconv.ParseInt(args[2], 10, 64); err != nil || mib < 64 || mib > 16384 {
			return "", "", 0, errors.New(usage)
		}
	case "fill", "read-only", "restore", "remove":
	default:
		return "", "", 0, errors.New(usage)
	}
	return args[0], args[1], mib, nil
}

// say writes the error as one line: a tool's output in it may have several.
func say(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "disk-fault:", strings.Join(strings.Fields(err.Error()), " "))
}
