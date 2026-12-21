// Package faultrelay is a relay for tests: it stands between a program and a test system, passes every byte on as it
// came, and breaks one stated thing at a stated request. Every hold ends by a call, by its client leaving or by the
// test's end; nothing in it waits for time to pass.
//
// Go's HTTP client silently repeats a request that failed on a reused connection when it may be repeated, so a count can
// be one higher than the calls a test made. Count moves when a request is read, before its fate is Sent. Each message is
// held in memory whole and each body until the test ends. Not carried, with a message that fails the test: TLS in HTTP
// mode, HTTP/2, upgrades, and messages above 256 MiB; a body that never ends is not carried either. Resume fails the test
// when another process took the port meanwhile.
package faultrelay

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

const (
	exchangeBound = time.Minute     // one exchange with the target: dial, write and answer
	awaitBound    = 2 * time.Minute // Await
	messageBound  = 256 << 20       // one request or answer, as received
)

// Relay is one relay. Its calls are safe from any goroutine; those that can fail the test at once (Await, Resume, and a
// call that cannot be meant) belong on the test's own.
type Relay struct {
	t       testing.TB
	target  string
	address string
	raw     bool

	exchange, patience time.Duration
	largest            int
	running            sync.WaitGroup // accept loops and connections, started under mu while the relay has not ended

	mu       sync.Mutex // never held across a dial, a read, a write or an observer's call
	changed  chan struct{}
	ended    bool
	epoch    context.Context // over from a Refuse, or the test's end, on; a Resume begins the next
	shut     context.CancelFunc
	listener net.Listener
	sockets  map[net.Conn]struct{} // every open one, clients' and target's

	accepted, closeFrom int
	record
}

// New starts a relay for HTTP/1 in front of target (host:port), until the test ends. It dials nothing yet.
func New(t testing.TB, target string) *Relay {
	t.Helper()
	return start(t, target, false)
}

// NewRaw starts a relay that passes bytes unread, for TLS and anything else that is not HTTP/1. Each connection gets
// one of its own to the target; when either side ends, both are closed.
func NewRaw(t testing.TB, target string) *Relay {
	t.Helper()
	return start(t, target, true)
}

func start(t testing.TB, target string, raw bool) *Relay {
	t.Helper()
	r := &Relay{
		t: t, target: target, address: "127.0.0.1:0", raw: raw,
		exchange: exchangeBound, patience: awaitBound, largest: messageBound,
		changed: make(chan struct{}), sockets: map[net.Conn]struct{}{},
		holds: map[*hold]struct{}{},
	}
	r.mu.Lock()
	err := r.listen()
	if err == nil {
		r.address = r.listener.Addr().String() // from here on it never changes
	}
	r.mu.Unlock()
	if err != nil {
		t.Fatalf("faultrelay: listen: %v", err)
	}
	t.Cleanup(r.end)
	return r
}

// Address is the relay's host:port, the same for its whole life.
func (r *Relay) Address() string { return r.address }

// Accepted is how many connections the relay accepted so far, those it closed at once included.
func (r *Relay) Accepted() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.accepted
}

// Await returns once condition holds, looking again whenever a connection or a request gets on; after two minutes, or once the test's
// end began, it fails the test with what it waited for.
func (r *Relay) Await(what string, condition func() bool) {
	r.t.Helper()
	patience := time.NewTimer(r.patience)
	defer patience.Stop()
	for {
		r.mu.Lock()
		changed, ended := r.changed, r.ended
		r.mu.Unlock()
		if condition() {
			return
		}
		if ended {
			r.t.Fatalf("faultrelay: the relay ended before: %s", what)
		}
		select {
		case <-changed:
		case <-patience.C:
			r.t.Fatalf("faultrelay: not within %s: %s", r.patience, what)
		}
	}
}

// Refuse closes the listener and every connection; a dial is refused until Resume.
func (r *Relay) Refuse() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.close()
	for h := range r.holds {
		if h.watched {
			r.resolve(h, clientLeft) // the client is gone by this call; a Resume and a Deliver may follow at once
		}
	}
	r.change()
}

// Resume listens again, on the same address, after a Refuse.
func (r *Relay) Resume() {
	r.t.Helper()
	r.mu.Lock()
	var err error
	if !r.ended && r.epoch.Err() != nil {
		err = r.listen()
	}
	r.mu.Unlock()
	if err != nil {
		r.t.Fatalf("faultrelay: listen again: %v", err)
	}
}

// CloseFrom closes the n-th accepted connection, counted from 1 since the relay began, and every later one at once,
// before a byte is read or the target dialled; 0 or less lifts it.
func (r *Relay) CloseFrom(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeFrom = n
}

// change wakes every Await. Under mu.
func (r *Relay) change() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// listen begins an epoch. Under mu.
func (r *Relay) listen() error {
	listener, err := net.Listen("tcp", r.address)
	if err != nil {
		return err
	}
	r.listener = listener
	epoch, shut := context.WithCancel(context.Background()) // the test's own context is over before its cleanups run
	r.epoch, r.shut = epoch, shut
	r.running.Go(func() { r.accept(epoch, listener) })
	return nil
}

// close ends the epoch with its listener and sockets. Under mu.
func (r *Relay) close() {
	r.shut()
	_ = r.listener.Close()
	for conn := range r.sockets {
		_ = conn.Close()
	}
	clear(r.sockets)
}

// end is the cleanup: nothing held is sent on, and no socket and no goroutine is left.
func (r *Relay) end() {
	r.mu.Lock()
	r.ended = true
	r.close()
	r.resolveAll(dropped)
	r.change()
	r.mu.Unlock()
	r.running.Wait()
}

// admit is the one place where a socket becomes the relay's: one of an epoch that is over is closed instead. Under mu.
func (r *Relay) admit(epoch context.Context, conn net.Conn) bool {
	if epoch.Err() != nil {
		_ = conn.Close()
		return false
	}
	r.sockets[conn] = struct{}{}
	return true
}

// release closes a socket; again is harmless.
func (r *Relay) release(conn net.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = conn.Close() // with its entry, so that no Refuse returns between the two
	delete(r.sockets, conn)
}

func (r *Relay) accept(epoch context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if epoch.Err() == nil {
				r.t.Errorf("faultrelay: accept: %v", err)
			}
			return
		}
		r.mu.Lock()
		r.accepted++
		if r.closeFrom > 0 && r.accepted >= r.closeFrom {
			_ = conn.Close()
		} else if r.admit(epoch, conn) {
			r.running.Go(func() {
				defer r.release(conn)
				if r.raw {
					r.pipe(epoch, conn)
				} else {
					r.serve(epoch, conn)
				}
			})
		}
		r.change()
		r.mu.Unlock()
	}
}

// dial opens a connection to the target, unless the epoch is over or ends meanwhile.
func (r *Relay) dial(epoch context.Context, deadline time.Time) (net.Conn, bool) {
	ctx, cancel := context.WithDeadline(epoch, deadline)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", r.target)
	if err != nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return conn, r.admit(epoch, conn)
}

func (r *Relay) pipe(epoch context.Context, client net.Conn) {
	target, ok := r.dial(epoch, time.Now().Add(r.exchange))
	if !ok {
		return
	}
	var back sync.WaitGroup
	carry := func(to, from net.Conn) {
		_, _ = io.Copy(to, from)
		r.release(to)
		r.release(from)
	}
	back.Go(func() { carry(client, target) })
	carry(target, client)
	back.Wait()
}
