package faultrelay

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// large is more than two sockets' buffers hold, so a write of it to a client that is gone fails.
var large = strings.Repeat("l", 16<<20)

// Every path of one request: what the target got, what the client saw, the fates heard and recorded, the counts.
func TestEachPathShowsAtTheTargetTheClientAndTheRecord(t *testing.T) {
	whole, landed := put("/k", "abcdefg"), answer(200, "kept")
	then := func(act func(*Relay)) func(*Relay, *net.TCPConn) {
		return func(r *Relay, _ *net.TCPConn) { held(t, r, 1); act(r) }
	}
	gone := func(act func(*Relay)) func(*Relay, *net.TCPConn) {
		return func(r *Relay, c *net.TCPConn) { held(t, r, 1); reset(c); act(r) }
	}
	for _, tc := range []struct {
		name   string
		fault  Fault
		fail   Fate                       // the fate whose observer answers an error
		before func(*Relay, *net.TCPConn) // before the request reaches the target
		got    string                     // what the target got; none: no connection reaches it
		says   string                     // the target's answer; none: it closes
		silent bool                       // the target answers nothing and stays open
		after  func(*Relay, *net.TCPConn) // after the target answered
		sees   string                     // what the client reads until its end
		heard  string
		ends   Fate
		status int
		held   int
	}{
		{name: "passed", got: whole, says: landed, sees: landed, heard: "sent landed", ends: Landed, status: 200},
		{name: "refused by the target", got: whole, says: answer(412, ""), sees: answer(412, ""), heard: "sent landed", ends: Landed, status: 412},
		{name: "passed, the client gone", got: whole, says: answer(200, large),
			before: func(r *Relay, c *net.TCPConn) {
				r.Await("the request read", func() bool { return r.Count("") == 1 })
				reset(c)
			}, heard: "sent landed cut", ends: Cut, status: 200},
		{name: "closed first", fault: CloseFirst, heard: "sent lost", ends: Lost},
		{name: "held, delivered", fault: HoldRequest, before: then((*Relay).Deliver), got: whole, says: landed, sees: landed,
			heard: "sent landed", ends: Landed, status: 200, held: 1},
		{name: "held, delivered, the client gone", fault: HoldRequest, before: gone((*Relay).Deliver), got: whole,
			says: answer(200, large), heard: "sent landed", ends: Landed, status: 200, held: 1},
		{name: "held, dropped", fault: HoldRequest, before: then((*Relay).Drop), heard: "sent lost", ends: Lost, held: 1},
		{name: "body cut", fault: CutBody, got: strings.TrimSuffix(whole, "defg"), heard: "sent lost", ends: Lost},
		{name: "answer held, delivered", fault: HoldAnswer, got: whole, says: landed, after: then((*Relay).Deliver), sees: landed,
			heard: "sent landed", ends: Landed, status: 200, held: 1},
		{name: "answer held, delivered, the client gone", fault: HoldAnswer, got: whole, says: answer(200, large), after: gone((*Relay).Deliver),
			heard: "sent landed cut", ends: Cut, status: 200, held: 1},
		{name: "answer held, dropped", fault: HoldAnswer, got: whole, says: landed, after: then((*Relay).Drop),
			heard: "sent landed cut", ends: Cut, status: 200, held: 1},
		{name: "answer cut", fault: CutAnswer, got: whole, says: landed, heard: "sent landed cut", ends: Cut, status: 200},
		{name: "the target closes", fault: HoldAnswer, got: whole, heard: "sent unanswered", ends: Unanswered},
		{name: "the target is silent", fault: HoldAnswer, got: whole, silent: true, heard: "sent unanswered", ends: Unanswered},
		{name: "an error at sent", fault: HoldRequest, fail: Sent, heard: "sent", ends: Lost},
		{name: "an error at landed", fault: HoldAnswer, fail: Landed, got: whole, says: landed, heard: "sent landed", ends: Cut, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTarget(t)
			r := New(t, store.address())
			if tc.silent {
				r.exchange = 2 * time.Second
			}
			h := hear(r, tc.fail)
			r.Arm(Arming{Fault: tc.fault})
			c := dial(t, r.Address())
			send(t, c, whole)
			if tc.before != nil {
				tc.before(r, c)
			}
			if tc.got != "" {
				conn := store.next(t)
				expect(t, conn, tc.got)
				switch {
				case tc.says != "":
					send(t, conn, tc.says)
				case tc.fault == CutBody:
					if more := rest(t, conn); more != "" {
						t.Errorf("the target got %q more", more)
					}
					_ = conn.Close()
				case !tc.silent:
					_ = conn.Close()
				}
			}
			if tc.after != nil {
				tc.after(r, c)
			}
			if len(tc.says) < len(large) {
				if got := rest(t, c); got != tc.sees {
					t.Errorf("the client read %q, want %q", got, tc.sees)
				}
			}
			fate(t, r, 1, tc.ends)
			r.end() // whatever still ran has ended, so no later fate is missed
			q := r.Requests()[0]
			if h.of(1) != tc.heard || q.Status != tc.status || r.Held() != tc.held || r.Left() != 0 {
				t.Errorf("heard %q, status %d, held %d, left %d; want %q, %d, %d, 0", h.of(1), q.Status, r.Held(), r.Left(), tc.heard, tc.status, tc.held)
			}
			if q.N != 1 || q.Method != "PUT" || q.URL.Path != "/k" || q.Header.Get("Connection") != "close" || string(q.Body) != "abcdefg" {
				t.Errorf("recorded %+v", q)
			}
			store.nothingMore(t)
		})
	}

	t.Run("nothing listens at the target", func(t *testing.T) {
		store := newTarget(t)
		_ = store.listener.Close()
		r := New(t, store.address())
		h := hear(r, "")
		c := dial(t, r.Address())
		send(t, c, whole)
		if got := rest(t, c); got != "" || h.of(1) != "sent lost" || r.Requests()[0].Fate != Lost {
			t.Errorf("the client read %q; heard %q", got, h.of(1))
		}
	})
}

// The n-th request of a method is faulted on whatever connection it comes; Every, an empty method, a new and an empty
// arming do what they say.
func TestTheNthRequestOfAMethodIsFaultedOnAnyConnection(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(store.Close)
	r := New(t, store.Listener.Addr().String())
	fresh := func() net.Conn { return dial(t, r.Address()) }
	n := 0
	ends := func(c net.Conn, method string, want Fate) {
		t.Helper()
		n++
		send(t, c, bare(method, "/k"))
		fate(t, r, n, want)
	}
	one, two := fresh(), fresh()
	r.Arm(Arming{Method: "PUT", Skip: 1, Fault: CloseFirst})
	ends(one, "PUT", Landed)
	ends(two, "GET", Landed)
	ends(two, "PUT", Lost)
	ends(one, "PUT", Landed) // used up
	r.Arm(Arming{Method: "PUT", Skip: 2, Fault: CloseFirst})
	ends(one, "PUT", Landed)
	r.Arm(Arming{Method: "GET", Skip: 1, Every: true, Fault: CloseFirst}) // counts anew, and the PUT arming is gone
	ends(one, "GET", Landed)
	ends(one, "GET", Lost)
	ends(fresh(), "GET", Lost)
	ends(fresh(), "PUT", Landed)
	r.Arm(Arming{Every: true, Fault: CloseFirst})
	ends(fresh(), "GET", Lost)
	ends(fresh(), "PUT", Lost)
	r.Drop() // removes no fault but a hold
	ends(fresh(), "DELETE", Lost)
	r.Arm(Arming{})
	ends(fresh(), "DELETE", Landed)
	if r.Count("") != n || r.Count("DELETE") != 2 || r.Count("delete") != 0 {
		t.Errorf("counted %d, of DELETE %d, of delete %d; want %d, 2, 0", r.Count(""), r.Count("DELETE"), r.Count("delete"), n)
	}
}

// The third end of a hold, and the calls that meet in one hold: the first resolves it.
func TestAHoldEndsByItsClientLeavingWhenAskedTo(t *testing.T) {
	setup := func(t *testing.T, a Arming) (*target, *Relay, *heard, *net.TCPConn) {
		store := newTarget(t)
		r := New(t, store.address())
		h := hear(r, "")
		r.Arm(a)
		c := dial(t, r.Address())
		send(t, c, put("/k", "body"))
		return store, r, h, c
	}
	left := func(r *Relay, n int) { r.Await("the client leave", func() bool { return r.Left() == n }) }

	t.Run("requests, each later one, and after a new arming", func(t *testing.T) {
		a := Arming{Method: "PUT", Every: true, Fault: HoldRequest, UntilClientLeaves: true}
		store, r, h, c := setup(t, a)
		held(t, r, 1)
		_ = c.Close()
		left(r, 1)
		second := dial(t, r.Address())
		send(t, second, put("/k", "body"))
		held(t, r, 2)
		r.Arm(a) // the second stays held
		_ = second.Close()
		left(r, 2)
		if h.of(1) != "sent lost" || h.of(2) != "sent lost" {
			t.Errorf("heard %q and %q", h.of(1), h.of(2))
		}
		store.nothingMore(t)
	})
	t.Run("an answer", func(t *testing.T) {
		store, r, h, c := setup(t, Arming{Fault: HoldAnswer, UntilClientLeaves: true})
		send(t, store.next(t), answer(204, ""))
		held(t, r, 1)
		_ = c.Close()
		left(r, 1)
		if q := r.Requests()[0]; h.of(1) != "sent landed cut" || q.Fate != Cut || q.Status != 204 {
			t.Errorf("heard %q, recorded %+v", h.of(1), q)
		}
	})
	t.Run("a watched client that stays is served on", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		c := dial(t, r.Address())
		for n := 1; n <= 2; n++ {
			r.Arm(Arming{Fault: HoldRequest, UntilClientLeaves: true})
			send(t, c, bare("DELETE", "/k"))
			held(t, r, n)
			r.Deliver()
			conn := store.next(t)
			expect(t, conn, bare("DELETE", "/k"))
			send(t, conn, answer(200, "x"))
			expect(t, c, answer(200, "x"))
		}
	})
	t.Run("a client that sends on cannot be watched", func(t *testing.T) {
		store := newTarget(t)
		tb := newRecording(t)
		r := New(tb, store.address())
		r.Arm(Arming{Fault: HoldRequest, UntilClientLeaves: true})
		c := dial(t, r.Address())
		send(t, c, bare("DELETE", "/1")+bare("DELETE", "/2")) // both may come in one read
		held(t, r, 1)
		if said := tb.reported(t); !strings.Contains(said, "/1") {
			t.Errorf("reported %q", said)
		}
		r.Deliver()
		send(t, store.next(t), answer(200, ""))
		conn := store.next(t)
		expect(t, conn, bare("DELETE", "/2")) // no byte of it was lost
	})
	t.Run("the first call resolves it, also before it began", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		reached, goOn := make(chan struct{}), make(chan struct{})
		r.Observe(func(q Request) error {
			if q.Fate == Sent {
				close(reached)
				select {
				case <-goOn:
				case <-t.Context().Done(): // the test failed before
				}
			}
			return nil
		})
		r.Arm(Arming{Every: true, Fault: HoldRequest})
		send(t, dial(t, r.Address()), put("/k", "body"))
		select {
		case <-reached:
		case <-time.After(watchdog):
			t.Fatal("the observer never heard sent")
		}
		r.Deliver()
		r.Drop()
		close(goOn)
		send(t, store.next(t), answer(200, ""))
		fate(t, r, 1, Landed)
		r.Observe(nil)
		send(t, dial(t, r.Address()), put("/k", "body")) // Deliver removed the armed hold too
		send(t, store.next(t), answer(200, ""))
		fate(t, r, 2, Landed)
		if r.Held() != 1 {
			t.Errorf("held %d", r.Held())
		}
	})
	t.Run("resolved while its answer is still to come", func(t *testing.T) {
		for _, tc := range []struct {
			resolve func(*Relay)
			ends    Fate
			sees    string
		}{{(*Relay).Deliver, Landed, answer(200, "x")}, {(*Relay).Drop, Cut, ""}} {
			store, r, _, c := setup(t, Arming{Fault: HoldAnswer})
			conn := store.next(t)
			tc.resolve(r)
			send(t, conn, answer(200, "x"))
			if got := rest(t, c); got != tc.sees || r.Requests()[0].Fate != tc.ends || r.Held() != 1 {
				t.Errorf("the client read %q, the record says %s, held %d", got, r.Requests()[0].Fate, r.Held())
			}
		}
	})
	t.Run("refused while held", func(t *testing.T) {
		store, r, _, _ := setup(t, Arming{Every: true, Fault: HoldRequest})
		held(t, r, 1)
		r.Refuse()
		r.Resume()
		r.Deliver()
		send(t, store.next(t), answer(200, "")) // held on through the refusal
		fate(t, r, 1, Landed)
		r.Arm(Arming{Every: true, Fault: HoldRequest, UntilClientLeaves: true})
		send(t, dial(t, r.Address()), put("/k", "body"))
		held(t, r, 2)
		r.Refuse()
		r.Resume()
		r.Deliver() // too late: the refusal closed its client
		fate(t, r, 2, Lost)
		left(r, 1)
		r.Arm(Arming{Fault: HoldRequest})
		send(t, dial(t, r.Address()), put("/k", "body"))
		held(t, r, 3)
		r.Refuse()
		r.Deliver() // while refused: lost, also when the relay resumes at once
		r.Resume()
		fate(t, r, 3, Lost)
		store.nothingMore(t)
	})
	t.Run("refused in mid-exchange", func(t *testing.T) {
		store, r, h, c := setup(t, Arming{})
		expect(t, store.next(t), put("/k", "body"))
		r.Refuse()
		fate(t, r, 1, Unanswered) // the refusal itself closed the client
		if got := rest(t, c); got != "" || h.of(1) != "sent unanswered" {
			t.Errorf("the client read %q; heard %q", got, h.of(1))
		}
	})
}

// Requests and answers go on byte for byte, whatever frames them.
func TestMessagesGoOnAsReceived(t *testing.T) {
	const get, chunks = "GET /k HTTP/1.1\r\nhOST: store\r\n\r\n", "3;a=b\r\nabc\r\n2\r\nde\r\n0\r\nX-Sum: 5\r\n\r\n"
	const chunked = "PUT /k HTTP/1.1\r\nHost: store\r\ntransfer-encoding: chunked\r\nTrailer: X-Sum\r\n\r\n" + chunks
	early := "PUT /k HTTP/1.1\r\nHost: store\r\nContent-Length: 16777216\r\n\r\n" + large
	continued := "HTTP/1.1 100 Continue\r\n\r\n"
	for _, tc := range []struct {
		name, request, body, answer string
		reads                       int  // how much of the request the target reads before it answers; 0: all
		ends                        bool // the answer ends with its connection
		interim                     string
	}{
		{name: "chunked request", request: chunked, body: "abcde", answer: answer(200, "")},
		{name: "chunked answer", request: get, answer: "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: X-Sum\r\n\r\n" + chunks},
		{name: "long trailer", request: strings.Replace(chunked, "X-Sum: 5", "X-Sum: "+strings.Repeat("5", 10000), 1), body: "abcde", answer: answer(200, "")},
		{name: "HEAD with a length", request: strings.Replace(get, "GET", "HEAD", 1), answer: "HTTP/1.1 200 OK\r\nContent-Length: 1234\r\n\r\n"},
		{name: "204", request: get, answer: "HTTP/1.1 204 No Content\r\n\r\n"},
		{name: "304 with a length", request: get, answer: "HTTP/1.1 304 Not Modified\r\nContent-Length: 9\r\n\r\n"},
		{name: "until the target closes", request: get, answer: "HTTP/1.1 200 OK\r\n\r\nall of it", ends: true},
		{name: "an interim answer first", request: get, interim: "HTTP/1.1 103 Early Hints\r\nLink: </a>\r\n\r\n", answer: answer(200, "x")},
		{name: "answered early, the target open and not reading", request: early, body: large, answer: answer(412, "no"), reads: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTarget(t)
			r := New(t, store.address())
			c := dial(t, r.Address())
			for range 2 { // a second request on the kept connection
				if tc.ends {
					c = dial(t, r.Address())
				}
				send(t, c, tc.request)
				conn := store.next(t)
				if tc.reads == 0 {
					tc.reads = len(tc.request)
				}
				expect(t, conn, tc.request[:tc.reads])
				send(t, conn, tc.interim+tc.answer)
				if tc.ends {
					_ = conn.Close()
					if got := rest(t, c); got != tc.answer {
						t.Errorf("the client read %q", got)
					}
					continue
				}
				expect(t, c, tc.answer)
			}
			for _, q := range r.Requests() {
				if string(q.Body) != tc.body || q.Fate != Landed {
					t.Errorf("recorded a body of %d bytes, %s", len(q.Body), q.Fate)
				}
			}
		})
	}
	t.Run("pipelined", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		c := dial(t, r.Address())
		send(t, c, chunked+get+chunked)
		for _, want := range []string{chunked, get, chunked} {
			conn := store.next(t)
			expect(t, conn, want)
			send(t, conn, answer(200, "x"))
			expect(t, c, answer(200, "x"))
		}
	})
	t.Run("expecting 100 Continue", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		c := dial(t, r.Address())
		for framing, body := range map[string]string{"Content-Length: 4": "body", "Transfer-Encoding: chunked": chunks} {
			head := "PUT /k HTTP/1.1\r\nHost: store\r\nExpect: 100-continue\r\n" + framing + "\r\n\r\n"
			send(t, c, head)
			expect(t, c, continued) // before the body
			send(t, c, body)
			conn := store.next(t)
			expect(t, conn, head+body)
			send(t, conn, continued+answer(200, "x"))
			expect(t, c, answer(200, "x"))
		}
	})
	t.Run("a body cut at half of its bytes, whatever the target says meanwhile", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		for _, request := range []struct{ whole, body string }{{chunked, chunks}, {early, large}} {
			r.Arm(Arming{Fault: CutBody})
			send(t, dial(t, r.Address()), request.whole)
			conn := store.next(t)
			send(t, conn, continued+large) // more than the sockets hold: the relay has to read while it writes
			want := request.whole[:len(request.whole)-len(request.body)+len(request.body)/2]
			if got := rest(t, conn); got != want {
				t.Errorf("the target got %d bytes, want %d", len(got), len(want))
			}
			_ = conn.Close()
		}
	})
}

// What the relay does not carry, and calls that cannot be meant, fail the test with a message; a client that ends in
// the middle of a request does not.
func TestWhatIsNotCarriedFailsTheTest(t *testing.T) {
	for _, tc := range []struct {
		name, sends, says, want string
		fault                   Fault
		ends                    Fate // none: no entry
	}{
		{name: "TLS", sends: "\x16\x03\x01\x02\x00\x01", want: "HTTP/1"},
		{name: "no method", sends: ":", want: "HTTP/1"},
		{name: "no request", sends: "hello\r\n\r\n", want: "HTTP/1"},
		{name: "HTTP/2", sends: "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n", want: "HTTP/2.0"},
		{name: "too long a trailer", sends: "PUT /k HTTP/1.1\r\nHost: s\r\nTransfer-Encoding: chunked\r\n\r\n0\r\nX: " + strings.Repeat("x", 70000) + "\r\n\r\n", want: "trailer"},
		{name: "a request too large", sends: put("/k", strings.Repeat("x", 200000)), want: "100000"},
		{name: "an answer too large", sends: bare("GET", "/k"), says: answer(200, strings.Repeat("x", 200000)), want: "GET /k", ends: Unanswered},
		{name: "an answer with too long a trailer", sends: bare("GET", "/k"), says: "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n0\r\nX: " + strings.Repeat("x", 70000) + "\r\n\r\n", want: "trailer", ends: Unanswered},
		{name: "an upgrade", sends: bare("GET", "/k"), says: "HTTP/1.1 101 Switching Protocols\r\n\r\n", want: "101", ends: Unanswered},
		{name: "no body to cut", sends: bare("GET", "/k"), fault: CutBody, want: "GET /k", ends: Lost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTarget(t)
			tb := newRecording(t)
			r := New(tb, store.address())
			r.largest = 100000
			r.Arm(Arming{Fault: tc.fault})
			c := dial(t, r.Address())
			go func() { _, _ = c.Write([]byte(tc.sends)) }() // the relay may close before it read all
			if tc.says != "" {
				conn := store.next(t)
				go func() { _, _ = conn.Write([]byte(tc.says)) }()
			}
			if got := rest(t, c); got != "" {
				t.Errorf("the client read %q", got)
			}
			if said := tb.failed(func() {}); !strings.Contains(said, tc.want) {
				t.Errorf("reported %q, want %q in it", said, tc.want)
			}
			q := r.Requests()
			if (tc.ends == "") != (len(q) == 0) || len(q) == 1 && q[0].Fate != tc.ends {
				t.Errorf("recorded %+v, want %q", q, tc.ends)
			}
			store.nothingMore(t)
		})
	}
	t.Run("a client that ends in the middle", func(t *testing.T) {
		store := newTarget(t)
		r := New(t, store.address())
		for _, part := range []string{"", "PU", "PUT /k HTTP/1.1\r\nHo", strings.TrimSuffix(put("/k", "body"), "dy")} {
			c := dial(t, r.Address())
			send(t, c, part)
			if c.CloseWrite() != nil {
				t.Fatal("the client could not end its side")
			}
			if got := rest(t, c); got != "" || r.Count("") != 0 {
				t.Errorf("after %q the client read %q, counted %d", part, got, r.Count(""))
			}
		}
	})
	t.Run("calls", func(t *testing.T) {
		tb := newRecording(t)
		raw, relay := NewRaw(tb, "127.0.0.1:1"), New(tb, "127.0.0.1:1")
		for name, call := range map[string]func(){
			"Endpoint": func() { raw.Endpoint() }, "Arm": func() { raw.Arm(Arming{}) }, "Deliver": raw.Deliver, "Drop": raw.Drop,
			"Observe": func() { raw.Observe(nil) }, "Requests": func() { raw.Requests() }, "Count": func() { raw.Count("") },
			"Held": func() { raw.Held() }, "Left": func() { raw.Left() },
			"Skip": func() { relay.Arm(Arming{Skip: -1, Fault: CutBody}) },
		} {
			if said := tb.failed(call); !strings.Contains(said, name) {
				t.Errorf("%s reported %q", name, said)
			}
		}
		relay.patience = time.Millisecond
		if said := tb.failed(func() { relay.Await("the moon", func() bool { return false }) }); !strings.Contains(said, "the moon") {
			t.Errorf("Await reported %q", said)
		}
	})
}

// lateListener is a listener that hands over one connection when told to, whatever became of it meanwhile.
type lateListener struct {
	net.Listener
	conn chan net.Conn
}

func (l lateListener) Accept() (net.Conn, error) {
	if conn, ok := <-l.conn; ok {
		return conn, nil
	}
	return nil, net.ErrClosed
}

func TestRefuseResumeAndCloseFromInBothModes(t *testing.T) {
	for name, make := range map[string]func(testing.TB, string) *Relay{"raw": NewRaw, "HTTP": New} {
		t.Run(name, func(t *testing.T) {
			store := newTarget(t)
			r := make(t, store.address())
			address := r.Address()
			works := func() {
				t.Helper()
				c := dial(t, address)
				message, reply := "\x16\x03 no request\n", "\x15 no answer"
				if name == "HTTP" {
					message, reply = bare("GET", "/k"), answer(200, "x")
				}
				send(t, c, message)
				conn := store.next(t)
				expect(t, conn, message)
				send(t, conn, reply)
				expect(t, c, reply)
			}
			works()
			r.Resume() // not refused: nothing
			works()
			open := dial(t, address)
			r.Await("three connections", func() bool { return r.Accepted() == 3 })
			var beyond net.Conn // the target's side of it
			if name == "raw" {
				beyond = store.next(t)
			}
			r.Refuse()
			r.Refuse()
			if got := rest(t, open); got != "" {
				t.Errorf("an open connection read %q", got)
			}
			if conn, err := net.Dial("tcp", address); err == nil {
				_ = conn.Close()
				t.Error("a refusing relay was reached")
			}
			var addressed sync.WaitGroup
			addressed.Go(func() { r.Address() }) // from any goroutine, at any time
			r.Resume()
			addressed.Wait()
			if beyond != nil && rest(t, beyond) != "" {
				t.Error("the target got bytes nobody sent")
			}
			works()
			if r.Address() != address || r.Accepted() != 4 {
				t.Errorf("address %s, accepted %d; want %s, 4", r.Address(), r.Accepted(), address)
			}
		})
	}
	t.Run("close from the second", func(t *testing.T) {
		store := newTarget(t)
		r := NewRaw(t, store.address())
		r.CloseFrom(2)
		first := dial(t, r.Address())
		conn := store.next(t)
		for range 2 {
			if got := rest(t, dial(t, r.Address())); got != "" {
				t.Errorf("a closed connection read %q", got)
			}
		}
		send(t, first, "on")
		expect(t, conn, "on")
		store.nothingMore(t)
		r.CloseFrom(0)
		dial(t, r.Address())
		store.next(t)
		if r.Accepted() != 4 {
			t.Errorf("accepted %d, want 4", r.Accepted())
		}
	})
	t.Run("when either side ends", func(t *testing.T) {
		store := newTarget(t)
		r := NewRaw(t, store.address())
		a := dial(t, r.Address())
		_ = store.next(t).Close()
		if got := rest(t, a); got != "" {
			t.Errorf("read %q", got)
		}
		b := dial(t, r.Address())
		conn := store.next(t)
		_ = b.Close()
		if got := rest(t, conn); got != "" {
			t.Errorf("the target read %q", got)
		}
		_ = store.listener.Close()
		if got := rest(t, dial(t, r.Address())); got != "" { // nothing to dial
			t.Errorf("read %q", got)
		}
	})
	// A connection the system accepted before a refusal or the end, and the relay takes only after it.
	t.Run("a connection taken late", func(t *testing.T) {
		store := newTarget(t)
		late := func(t *testing.T, r *Relay, epoch context.Context) {
			ours, theirs := net.Pipe()
			l := lateListener{conn: make(chan net.Conn, 1)}
			l.conn <- theirs
			close(l.conn)
			r.accept(epoch, l)
			_ = ours.SetDeadline(time.Now().Add(watchdog))
			if _, err := ours.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Errorf("the late connection stayed open: %v", err)
			}
		}
		var r *Relay
		t.Run("refused, then resumed", func(owner *testing.T) {
			r = New(owner, store.address())
			epoch := r.epoch
			r.Refuse()
			late(owner, r, epoch)
			r.Resume()
			late(owner, r, epoch)
		})
		late(t, r, r.epoch)
		r.Resume()
		if conn, err := net.Dial("tcp", r.Address()); err == nil {
			_ = conn.Close()
			t.Error("a relay listened again after its test ended")
		}
		store.nothingMore(t)
	})
}

// G-15: the observer has returned before anything that follows from the fate it heard can be seen.
func TestObserverHearsAFateBeforeItsEffects(t *testing.T) {
	store := newTarget(t)
	r := New(t, store.address())
	var heard atomic.Int32 // fates whose observer is at its last step
	r.Observe(func(q Request) error {
		shown := r.Requests()[q.N-1].Fate
		before := map[Fate]Fate{Sent: "", Landed: Sent, Lost: Sent, Unanswered: Sent, Cut: Landed}[q.Fate]
		if shown != before {
			t.Errorf("%d at %s: the record shows %q, want %q", q.N, q.Fate, shown, before)
		}
		if (q.Status == 200) != (q.Fate == Landed || q.Fate == Cut) {
			t.Errorf("%d at %s: status %d", q.N, q.Fate, q.Status)
		}
		if q.Fate == Sent {
			dial(t, store.address()) // must be the target's next
		}
		if q.Fate != Sent && q.Fate != Landed && openSockets(r) != 1 {
			t.Errorf("%d at %s: the client's connection was closed before", q.N, q.Fate)
		}
		heard.Add(1)
		if q.N == 1 && q.Fate == Landed {
			return errors.New("no record")
		}
		return nil
	})
	for n, tc := range []struct {
		fault Fault
		ends  Fate
		heard int32
	}{{"", Cut, 2}, {CutAnswer, Cut, 5}, {CloseFirst, Lost, 7}, {"", Unanswered, 9}} {
		r.Arm(Arming{Fault: tc.fault})
		c := dial(t, r.Address())
		send(t, c, put("/k", "body"))
		store.next(t) // the observer's own; the relay's comes after it
		if tc.fault != CloseFirst {
			conn := store.next(t)
			expect(t, conn, put("/k", "body"))
			if tc.ends == Unanswered {
				_ = conn.Close()
			} else {
				send(t, conn, answer(200, "secret"))
			}
		}
		fate(t, r, n+1, tc.ends)
		if got := heard.Load(); got != tc.heard {
			t.Errorf("request %d ended %s with %d fates heard, want %d", n+1, tc.ends, got, tc.heard)
		}
		if got := rest(t, c); got != "" {
			t.Errorf("the client read %q", got)
		}
	}
	store.nothingMore(t)
}

// G-8: a relay ends with its test, whatever is held or under way, and sends nothing held on.
func TestAFaultRelayEndsWithItsTest(t *testing.T) {
	store, tls := newTarget(t), newTarget(t)
	var r *Relay
	var h *heard
	var fates []string
	var conns []net.Conn
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		t.Run("owner", func(owner *testing.T) {
			owner.Cleanup(func() { // runs as soon as the relay's own cleanup returned
				for _, q := range r.Requests() {
					fates = append(fates, h.of(q.N)+": "+string(q.Fate))
				}
			})
			r = New(owner, store.address())
			r.exchange = time.Hour // only the cleanup can end the silent exchange
			h = hear(r, "")
			listen := r.observer
			r.Observe(func(q Request) error {
				if q.Fate == Lost {
					r.Observe(nil) // after the end began: nothing
				}
				return listen(q)
			})
			request := func() {
				c := dial(t, r.Address())
				send(owner, c, put("/k", "body"))
				conns = append(conns, c)
			}
			for n, a := range []Arming{{Fault: HoldRequest}, {Fault: HoldRequest, UntilClientLeaves: true}, {Fault: HoldAnswer}} {
				r.Arm(a)
				request()
				if a.Fault == HoldAnswer {
					send(owner, store.next(owner), answer(200, ""))
				}
				held(owner, r, n+1)
			}
			request()
			silent := store.next(owner)
			expect(owner, silent, put("/k", "body"))
			raw := NewRaw(owner, tls.address())
			conns = append(conns, silent, dial(t, raw.Address()), tls.next(owner))
		})
	}()
	select {
	case <-ended:
	case <-time.After(watchdog):
		t.Fatal("the test that owns the relay never ended")
	}
	for i, conn := range conns {
		if got := rest(t, conn); got != "" {
			t.Errorf("connection %d read %q after the end", i, got)
		}
	}
	store.nothingMore(t)
	if want := []string{"sent lost: lost", "sent lost: lost", "sent landed cut: cut", "sent unanswered: unanswered"}; !slices.Equal(fates, want) || r.Left() != 0 {
		t.Errorf("heard %q, left %d; want %q, 0", fates, r.Left(), want)
	}
	var stacks strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&stacks, 1)
	if strings.Contains(stacks.String(), "faultrelay.(*Relay)") {
		t.Errorf("a goroutine of the relay outlived its test:\n%s", stacks.String())
	}
}
