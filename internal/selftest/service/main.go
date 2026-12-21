// Command service checks withdb.Service from inside a run: `service <service> <port> <want>` exits 0 when it answers want
// and a TCP connection to that opens.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/zh0platform/commons/withdb"
)

func main() {
	if err := check(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: service <service> <port> <want>")
	}
	got, err := withdb.Service(context.Background(), args[0], args[1])
	if err != nil {
		return err
	}
	if got != args[2] {
		return fmt.Errorf("service %s %s: %s, want %s", args[0], args[1], got, args[2])
	}
	conn, err := net.DialTimeout("tcp", got, 10*time.Second) //nolint:gosec // the address the test states
	if err != nil {
		return err
	}
	return conn.Close()
}
