package faultrelay

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// passage is one request on its way through the relay.
type passage struct {
	Request
	message
	fault Fault
	hold  *hold
}

// serve takes a client's requests in turn, until one of them ends its connection.
func (r *Relay) serve(epoch context.Context, conn net.Conn) {
	for client := newWire(conn, r.largest); r.request(epoch, client); {
	}
}

// request reads one request and takes it as far as its fault lets it; false: the client's connection is to close.
func (r *Relay) request(epoch context.Context, client *wire) bool {
	request, received, err := client.readRequest()
	if err != nil {
		if !client.over { // else the client ended before its request did
			r.t.Errorf("faultrelay: not an HTTP/1 request the relay carries: %v", err)
		}
		return false
	}
	p := &passage{Request: request, message: received}
	r.enter(p)
	if !r.tell(p, Sent, Lost) {
		return false
	}
	switch p.fault {
	case CloseFirst:
		return r.last(p, Lost)
	case HoldRequest:
		if r.wait(client, p) != delivered {
			return r.last(p, Lost)
		}
		epoch = p.hold.epoch
	}
	answer, fate := r.forward(epoch, p)
	if fate != Landed {
		return r.last(p, fate)
	}
	if !r.tell(p, Landed, Cut) {
		return false
	}
	if p.fault == CutAnswer || p.fault == HoldAnswer && r.wait(client, p) != delivered {
		return r.last(p, Cut)
	}
	if _, err := client.Write(answer.bytes); err != nil {
		if p.fault != HoldRequest { // whose client may be gone since long
			r.last(p, Cut)
		}
		return false
	}
	return !p.closes && !answer.closes
}

// last is a request's last fate; its client's connection closes after it.
func (r *Relay) last(p *passage, fate Fate) bool {
	r.tell(p, fate, fate)
	return false
}

// forward writes the request, or for CutBody a part of it, to a target connection of its own and reads the answer
// beside the write: a target may answer without reading on.
func (r *Relay) forward(epoch context.Context, p *passage) (message, Fate) {
	send := p.bytes
	if p.fault == CutBody {
		body := len(p.bytes) - p.head
		if body == 0 {
			r.t.Errorf("faultrelay: %s %s has no body to cut", p.Method, p.URL)
			return message{}, Lost
		}
		send = p.bytes[:p.head+body/2]
	}
	deadline := time.Now().Add(r.exchange)
	conn, ok := r.dial(epoch, deadline)
	if !ok {
		return message{}, Lost
	}
	_ = conn.SetDeadline(deadline)
	var writing sync.WaitGroup
	writing.Go(func() {
		_, _ = conn.Write(send) // when it fails the answer tells
		if half, ok := conn.(*net.TCPConn); ok && p.fault == CutBody {
			_ = half.CloseWrite()
		}
	})
	if p.fault == CutBody {
		_, _ = io.Copy(io.Discard, conn) // closed with an answer unread, the target could lose a part of what was sent
		writing.Wait()
		r.release(conn)
		return message{}, Lost
	}
	status, answer, err := newWire(conn, r.largest).readAnswer(p.Method)
	r.release(conn)
	writing.Wait()
	if err != nil {
		if errors.Is(err, errNotCarried) {
			r.t.Errorf("faultrelay: the answer to %s %s: %v", p.Method, p.URL, err)
		}
		return message{}, Unanswered
	}
	p.Status = status
	return answer, Landed
}

// wait lasts as long as the request's hold and says how it ended.
func (r *Relay) wait(client *wire, p *passage) ending {
	h := p.hold
	if h.watched {
		var watch sync.WaitGroup
		watch.Go(func() {
			_, err := client.reader.Peek(1)
			r.mu.Lock()
			defer r.mu.Unlock()
			if err != nil {
				r.resolve(h, clientLeft) // nothing when the deadline below ended the watch
			} else if h.end == 0 {
				r.t.Errorf("faultrelay: the client of %s %s sent on while held, so its leaving cannot be seen", p.Method, p.URL)
			}
		})
		defer func() {
			_ = client.SetReadDeadline(time.Unix(1, 0)) // ends the watch
			watch.Wait()
			_ = client.SetReadDeadline(time.Time{})
		}()
	}
	<-h.resolved
	return h.end
}
