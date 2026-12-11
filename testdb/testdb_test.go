package testdb

import (
	"crypto/tls"
	"fmt"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zh0platform/commons/nettest"
)

// A server that stops answering, during the handshake or after it, makes the lock wait fail the test at its deadline
// with its own message instead of hanging until go test's timeout kills the run. No fake clock: synctest cannot hold
// real loopback sockets, whose waits are not durably blocking.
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
	const within = time.Second
	for _, tc := range []struct {
		name    string
		session bool // the server answers up to ready for query, then nothing
	}{
		{"no handshake answer", false},
		{"no query answer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			queried := make(chan struct{})
			port := stalledServer(t, func(conn net.Conn) {
				if tc.session {
					startSession(conn, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}, queried)
				}
			})
			database := &Database{Name: "x", server: Server{Host: "127.0.0.1", Port: port, CA: authority.PEM()}}
			failed := make(chan string, 1)
			go func() {
				test := &fatal{TB: t}
				defer func() { failed <- test.message }()
				database.WaitForLockWait(test, "waiter", 1, within)
			}()
			select {
			case got := <-failed:
				if !strings.HasPrefix(got, "fewer than 1 waiter connections waited on a lock within") {
					t.Errorf("WaitForLockWait(stalled server) failed with %q, want its deadline's message", got)
				}
			case <-time.After(within + 10*time.Second):
				t.Fatalf("WaitForLockWait(stalled server) has not returned %v after its deadline", 10*time.Second)
			}
			if tc.session {
				select {
				case <-queried:
				case <-time.After(10 * time.Second):
					t.Error("WaitForLockWait sent no query, want the deadline reached in a query")
				}
			}
		})
	}
}

// fatal stands in for a test the helper fails: it keeps the failure's message and ends the helper's goroutine, as
// testing does.
type fatal struct {
	testing.TB
	message string
}

func (*fatal) Helper() {}

func (f *fatal) Fatalf(format string, args ...any) {
	f.message = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (f *fatal) Fatal(args ...any) {
	f.message = fmt.Sprint(args...)
	runtime.Goexit()
}

// stalledServer accepts connections on a loopback port, lets serve answer what it will, then holds each connection
// open without answering until the test ends.
func stalledServer(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	t.Cleanup(func() {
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
			<-t.Context().Done()
			_ = conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	return port
}

// startSession answers a client's TLS request and startup as a PostgreSQL server that trusts it, up to ready for
// query, then closes queried when the first query arrives and answers nothing.
func startSession(conn net.Conn, config *tls.Config, queried chan<- struct{}) {
	if _, err := readMessage(conn, false); err != nil { // the TLS request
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
