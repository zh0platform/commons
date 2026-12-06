package testdb

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zh0platform/commons/nettest"
)

// fatal stands in for a test the helper fails: it stops the helper with the failure's message, which failureOf
// returns.
type fatal struct{ testing.TB }

type failure string

// ended stands in for a test whose own context has ended.
type ended struct {
	testing.TB
	ctx context.Context
}

func (e ended) Context() context.Context { return e.ctx }

func (fatal) Helper() {}

func (fatal) Fatalf(format string, args ...any) { panic(failure(fmt.Sprintf(format, args...))) }

func (fatal) Fatal(args ...any) { panic(failure(fmt.Sprint(args...))) }

// failureOf runs a helper and returns the message it failed the test with, or "" when it returned.
func failureOf(t testing.TB, helper func(testing.TB)) (message string) {
	defer func() {
		switch stopped := recover().(type) {
		case nil:
		case failure:
			message = string(stopped)
		default:
			panic(stopped)
		}
	}()
	helper(fatal{t})
	return ""
}

// A server that stops answering, during the handshake or after it, ends the lock wait at its own deadline with its
// message. Without that deadline the helper waits until go test's timeout kills the run. A server that refuses the
// connection, or a test whose own context ended, is reported as that failure, not as a wait that ran out.
func TestWaitForLockWaitEndsAtItsDeadlineOnAServerThatStopsAnswering(t *testing.T) {
	authority, err := nettest.NewAuthority()
	if err != nil {
		t.Fatal(err)
	}
	certificate, key, err := authority.ServerCertificate()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(certificate), []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	queried := make(chan struct{})
	for _, tc := range []struct {
		name  string
		serve func(net.Conn)
	}{
		{"no handshake answer", func(net.Conn) {}},
		{"no query answer", func(conn net.Conn) {
			startSession(conn, &tls.Config{Certificates: []tls.Certificate{pair}}, queried)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port := stalledServer(t, tc.serve)
			database := &Database{Name: "x", server: Server{Host: "127.0.0.1", Port: port, CA: authority.PEM()}}
			got := failureOf(t, func(t testing.TB) { database.WaitForLockWait(t, "waiter", 1, 200*time.Millisecond) })
			if want := "fewer than 1 waiter connections waited on a lock within 200ms"; got != want {
				t.Errorf("WaitForLockWait(stalled server) failed with %q, want %q", got, want)
			}
		})
	}
	refused := &Database{Name: "x", server: Server{Host: "127.0.0.1", Port: strconv.Itoa(nettest.ClosedPort(t)), CA: authority.PEM()}}
	if got := failureOf(t, func(t testing.TB) { refused.WaitForLockWait(t, "waiter", 1, time.Minute) }); got == "" || strings.HasPrefix(got, "fewer than") {
		t.Errorf("WaitForLockWait(refused connection) failed with %q, want the connection's error", got)
	}
	over, stop := context.WithTimeout(t.Context(), 0)
	stop()
	stalled := &Database{Name: "x", server: Server{Host: "127.0.0.1", Port: stalledServer(t, func(net.Conn) {}), CA: authority.PEM()}}
	if got := failureOf(ended{t, over}, func(t testing.TB) { stalled.WaitForLockWait(t, "waiter", 1, time.Minute) }); got == "" || strings.HasPrefix(got, "fewer than") {
		t.Errorf("WaitForLockWait(test context ended) failed with %q, want the context's error", got)
	}
	select {
	case <-queried:
	default:
		t.Error("WaitForLockWait(server that stops after the handshake) sent no query, want the deadline reached in a query")
	}
}

// stalledServer accepts connections on a loopback port, lets serve answer what it will, then holds each connection
// open without answering until the test ends.
func stalledServer(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	ended := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		_ = listener.Close()
		<-ended
	})
	go func() {
		defer close(ended)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serve(conn)
			<-done
			_ = conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	return port
}

// startSession answers a client's TLS request and startup as a PostgreSQL server that trusts it, up to ready for
// query, then closes queried when the first query arrives and answers nothing.
func startSession(conn net.Conn, config *tls.Config, queried chan<- struct{}) {
	if _, err := io.ReadFull(conn, make([]byte, 8)); err != nil { // the TLS request
		return
	}
	if _, err := conn.Write([]byte("S")); err != nil {
		return
	}
	secure := tls.Server(conn, config)
	if _, err := readMessage(secure, false); err != nil { // the startup message
		return
	}
	authenticated := []byte{'R', 0, 0, 0, 8, 0, 0, 0, 0}
	ready := []byte{'Z', 0, 0, 0, 5, 'I'}
	if _, err := secure.Write(append(authenticated, ready...)); err != nil {
		return
	}
	if _, err := readMessage(secure, true); err == nil {
		close(queried)
	}
}
