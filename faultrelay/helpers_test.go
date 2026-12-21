package faultrelay

import (
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// watchdog bounds what a broken relay would let hang; no pass depends on it.
const watchdog = 2 * time.Minute

// target is a test system the test plays itself: its connections in the order they were accepted.
type target struct {
	listener net.Listener
	accepted chan net.Conn
}

func newTarget(t *testing.T) *target {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &target{listener, make(chan net.Conn, 100)}
	var done sync.WaitGroup
	done.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(watchdog))
			t.Cleanup(func() { _ = conn.Close() })
			s.accepted <- conn
		}
	})
	t.Cleanup(func() { _ = listener.Close(); done.Wait() })
	return s
}

func (s *target) address() string { return s.listener.Addr().String() }

// next is the target's next connection.
func (s *target) next(t *testing.T) net.Conn {
	t.Helper()
	select {
	case conn := <-s.accepted:
		return conn
	case <-time.After(watchdog):
		t.Fatal("no connection reached the target")
		return nil
	}
}

// nothingMore shows that no connection but those taken reached the target: one the test opens now is its next.
func (s *target) nothingMore(t *testing.T) {
	t.Helper()
	marker := dial(t, s.address())
	if next := s.next(t); next.RemoteAddr().String() != marker.LocalAddr().String() {
		t.Errorf("a connection more reached the target than expected")
	}
}

// dial is a client on a plain connection, so that every byte and its end are the test's to see.
func dial(t *testing.T, address string) *net.TCPConn {
	t.Helper()
	dialled, err := net.Dial("tcp", address)
	conn, ok := dialled.(*net.TCPConn)
	if !ok {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(watchdog))
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func send(t *testing.T, conn net.Conn, message string) {
	t.Helper()
	if _, err := io.WriteString(conn, message); err != nil {
		t.Fatal(err)
	}
}

// expect reads exactly want.
func expect(t *testing.T, conn net.Conn, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if n, err := io.ReadFull(conn, got); err != nil || string(got) != want {
		t.Fatalf("read %.200q (%v), want %.200q", got[:n], err, want)
	}
}

// rest is what still comes until the connection ends, however it ends; one that stays open fails the test.
func rest(t *testing.T, conn net.Conn) string {
	t.Helper()
	got, err := io.ReadAll(conn)
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatalf("the connection stayed open after %.200q", got)
	}
	return string(got)
}

// reset ends the connection with a reset, so that the other side's writes fail.
func reset(conn *net.TCPConn) {
	_ = conn.SetLinger(0)
	_ = conn.Close()
}

func put(path, body string) string {
	return fmt.Sprintf("PUT %s HTTP/1.1\r\nhost: Store\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", path, len(body), body)
}

func bare(method, path string) string {
	return method + " " + path + " HTTP/1.1\r\nHost: store\r\n\r\n"
}

func answer(status int, body string) string {
	return fmt.Sprintf("HTTP/1.1 %d Said\r\ncontent-length: %d\r\n\r\n%s", status, len(body), body)
}

// heard keeps the fates an observer heard, by request.
type heard struct {
	mu    sync.Mutex
	fates map[int][]string
}

func hear(r *Relay, fail Fate) *heard {
	h := &heard{fates: map[int][]string{}}
	r.Observe(func(q Request) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.fates[q.N] = append(h.fates[q.N], string(q.Fate))
		if q.Fate == fail {
			return fmt.Errorf("no record of %s", fail)
		}
		return nil
	})
	return h
}

func (h *heard) of(n int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.fates[n], " ")
}

// fate waits until request n ends as want.
func fate(t *testing.T, r *Relay, n int, want Fate) {
	t.Helper()
	r.Await(fmt.Sprintf("request %d end %s", n, want), func() bool {
		q := r.Requests()
		return len(q) >= n && q[n-1].Fate == want
	})
}

// held waits until n holds have begun.
func held(t *testing.T, r *Relay, n int) {
	t.Helper()
	r.Await(fmt.Sprintf("hold %d", n), func() bool { return r.Held() == n })
}

// openSockets is how many of the relay's connections are open: a closed one takes no deadline.
func openSockets(r *Relay) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for conn := range r.sockets {
		if conn.SetWriteDeadline(time.Time{}) == nil {
			n++
		}
	}
	return n
}

// recording is a test's TB whose failures the test reads; Fatalf ends the calling goroutine, as the real one does.
type recording struct {
	testing.TB
	said chan string
}

func newRecording(t *testing.T) *recording { return &recording{t, make(chan string, 100)} }

func (r *recording) Errorf(format string, args ...any) { r.said <- fmt.Sprintf(format, args...) }

func (r *recording) Fatalf(format string, args ...any) {
	r.Errorf(format, args...)
	runtime.Goexit()
}

// reported waits for a failure one of the relay's goroutines reports.
func (r *recording) reported(t *testing.T) string {
	t.Helper()
	select {
	case said := <-r.said:
		return said
	case <-time.After(watchdog):
		t.Fatal("the relay never failed its test")
		return ""
	}
}

// failed is what call reported; empty when nothing.
func (r *recording) failed(call func()) string {
	var done sync.WaitGroup
	done.Go(call)
	done.Wait()
	select {
	case said := <-r.said:
		return said
	default:
		return ""
	}
}
