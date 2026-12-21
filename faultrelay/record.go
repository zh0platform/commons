package faultrelay

import (
	"context"
	"net/http"
	"net/url"
	"slices"
)

// Fault is what Arm does to a request; the zero value is none.
type Fault string

// The faults.
const (
	CloseFirst  Fault = "close first"  // the client's connection closes, the target is not dialled
	HoldRequest Fault = "hold request" // held before the target is dialled
	CutBody     Fault = "cut body"     // the target gets the head and half of the body's bytes, then its connection closes
	HoldAnswer  Fault = "hold answer"  // the target's whole answer is held
	CutAnswer   Fault = "cut answer"   // the target's whole answer was read, and the client's connection closes
)

// holdsAt is the fate at which the fault holds a request; empty: it is no hold.
func (f Fault) holdsAt() Fate {
	switch f {
	case HoldRequest:
		return Sent
	case HoldAnswer:
		return Landed
	}
	return ""
}

// Fate is what became of a request, as far as the relay knows.
type Fate string

// The fates; a consumer may read these words.
const (
	Sent       Fate = "sent"       // read whole from its client; nothing has reached the target yet
	Landed     Fate = "landed"     // the target's whole answer was read
	Lost       Fate = "lost"       // the target never got it whole
	Cut        Fate = "cut"        // it landed, and the client did not get the answer
	Unanswered Fate = "unanswered" // the write to the target began and no whole answer came: the target may have acted
)

// Arming says which requests get a fault: of those read from now on whose method is Method (empty: any) the first Skip
// pass, and the next one, or with Every each later one, gets Fault.
type Arming struct {
	Method            string
	Skip              int
	Every             bool
	Fault             Fault
	UntilClientLeaves bool // a hold also ends when its client leaves: the request is lost, the answer cut
}

// Request is one request as the relay read it. URL, Header and Body are shared and not to be changed.
type Request struct {
	N      int // from 1, over all connections
	Method string
	URL    *url.URL
	Header http.Header // without Host, as net/http parses it
	Body   []byte      // decoded, when it came in chunks
	Fate   Fate        // empty until the observer returned from Sent
	Status int         // the target's, from Landed on
}

// record is what a relay in HTTP mode knows, under the relay's mu.
type record struct {
	arming     Arming // its Skip counts down
	observer   func(Request) error
	requests   []Request
	holds      map[*hold]struct{} // unresolved, also those that have not begun
	held, left int
}

// hold is resolved once, by whichever end comes first.
type hold struct {
	watched  bool
	end      ending
	epoch    context.Context // the relay's when it was resolved: a held request outlives its client's, and a Refuse
	resolved chan struct{}
}

type ending int

const (
	_ ending = iota
	delivered
	dropped
	clientLeft
)

// Endpoint is http:// and the relay's address.
func (r *Relay) Endpoint() string {
	r.t.Helper()
	r.onlyHTTP("Endpoint")
	return "http://" + r.address
}

// Arm sets the relay's one arming in place of any other; Arm(Arming{}) clears it. What is held stays held.
func (r *Relay) Arm(a Arming) {
	r.t.Helper()
	r.onlyHTTP("Arm")
	if a.Skip < 0 {
		r.t.Fatalf("faultrelay: Arm: a negative Skip: %d", a.Skip)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ended {
		r.arming = a
	}
}

// Deliver sends every held request on to the target and every held answer to its client, and removes an armed hold. It
// does not wait for what becomes of them.
func (r *Relay) Deliver() {
	r.t.Helper()
	r.onlyHTTP("Deliver")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolveAll(delivered)
}

// Drop loses every held request, cuts every held answer, closes their clients' connections and removes an armed hold.
func (r *Relay) Drop() {
	r.t.Helper()
	r.onlyHTTP("Drop")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolveAll(dropped)
}

// Observe sets the one observer; nil removes it. It hears each fate of each request before anything that follows from
// it can be seen, the record included; its error fails that request. Calls for different requests can overlap. It must
// return, and may call neither Await nor Resume.
func (r *Relay) Observe(observer func(Request) error) {
	r.t.Helper()
	r.onlyHTTP("Observe")
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ended {
		r.observer = observer // else the one that is there hears the last fates too
	}
}

// Requests is every request read whole so far; request N is at index N-1.
func (r *Relay) Requests() []Request {
	r.t.Helper()
	r.onlyHTTP("Requests")
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

// Count is how many requests of method, as received, were read whole so far; an empty method counts all.
func (r *Relay) Count(method string) int {
	r.t.Helper()
	r.onlyHTTP("Count")
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, q := range r.requests {
		if method == "" || q.Method == method {
			n++
		}
	}
	return n
}

// Held is how many holds have begun so far, of requests and of answers.
func (r *Relay) Held() int {
	r.t.Helper()
	r.onlyHTTP("Held")
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held
}

// Left is how many holds have ended so far by their client leaving.
func (r *Relay) Left() int {
	r.t.Helper()
	r.onlyHTTP("Left")
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.left
}

func (r *Relay) onlyHTTP(call string) {
	r.t.Helper()
	if r.raw {
		r.t.Fatalf("faultrelay: %s: a raw relay knows no requests", call)
	}
}

// enter gives a request its number and its fault.
func (r *Relay) enter(p *passage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p.N = len(r.requests) + 1
	r.requests = append(r.requests, p.Request)
	switch a := r.arming; {
	case a.Fault == "" || a.Method != "" && a.Method != p.Method:
	case a.Skip > 0:
		r.arming.Skip--
	default:
		p.fault = a.Fault
		if !a.Every {
			r.arming = Arming{}
		}
		if a.Fault.holdsAt() != "" {
			p.hold = &hold{watched: a.UntilClientLeaves, resolved: make(chan struct{})}
			r.holds[p.hold] = struct{}{}
			if r.ended {
				r.resolve(p.hold, dropped)
			}
		}
	}
	r.change()
}

// tell lets the observer hear a fate and then records it. After the observer's error it records failed instead and
// answers false: the request ends there.
func (r *Relay) tell(p *passage, fate, failed Fate) bool {
	r.mu.Lock()
	observer := r.observer
	r.mu.Unlock()
	p.Fate = fate
	var err error
	if observer != nil {
		err = observer(p.Request)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		p.Fate = failed
	}
	began := r.requests[p.N-1].Fate == p.fault.holdsAt() // only of a hold
	r.requests[p.N-1] = p.Request
	switch {
	case p.hold == nil:
	case p.Fate != Sent && p.Fate != Landed: // the last one
		r.resolve(p.hold, dropped)
		if began && p.hold.end == clientLeft {
			r.left++
		}
	case p.Fate == p.fault.holdsAt():
		r.held++
	}
	r.change()
	return err == nil
}

// resolve ends a hold, unless it has ended. Under mu.
func (r *Relay) resolve(h *hold, end ending) {
	if h.end == 0 {
		h.end, h.epoch = end, r.epoch
		close(h.resolved)
		delete(r.holds, h)
	}
}

// resolveAll ends every hold and removes an armed one. Under mu.
func (r *Relay) resolveAll(end ending) {
	for h := range r.holds {
		r.resolve(h, end)
	}
	if r.arming.Fault.holdsAt() != "" {
		r.arming = Arming{}
	}
}
