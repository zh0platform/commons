package faultrelay

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
)

// headroom is a wire's reader: net/http takes a chunked body's trailers only when they fit in it.
const headroom = 64 << 10

// errNotCarried marks what the relay itself does not carry, which fails the test, apart from a peer that failed.
var errNotCarried = errors.New("not carried")

// wire reads messages off one connection and keeps their bytes as they came: net/http frames a message, and what it
// consumed is the message.
type wire struct {
	net.Conn
	reader  *bufio.Reader
	kept    []byte // read off the connection and not yet taken, what reader still buffers included
	largest int
	over    bool // the connection ended
}

// source is the wire as its reader reads it.
type source struct{ *wire }

func (s source) Read(p []byte) (int, error) {
	room := s.largest - len(s.kept)
	n, err := s.Conn.Read(p[:min(len(p), max(room, 1))]) // at the bound only the connection's end may follow
	if n > room {
		return 0, fmt.Errorf("%w: a message of more than %d bytes", errNotCarried, s.largest)
	}
	s.kept = append(s.kept, p[:n]...)
	s.over = err != nil
	return n, err
}

func newWire(conn net.Conn, largest int) *wire {
	w := &wire{Conn: conn, largest: largest}
	w.reader = bufio.NewReaderSize(source{w}, headroom)
	return w
}

// consumed is how many of the kept bytes the message being read has so far.
func (w *wire) consumed() int { return len(w.kept) - w.reader.Buffered() }

// expect makes room for a body of a stated length, which else is copied over and over as it grows.
func (w *wire) expect(body io.Reader, length int64) {
	if body != http.NoBody && length > 0 { // an answer to HEAD states a length and has no body
		w.kept = slices.Grow(w.kept, int(min(length, int64(w.largest))))
	}
}

// take cuts the message just read off the kept bytes.
func (w *wire) take() []byte {
	n := w.consumed()
	message := w.kept[:n:n]
	w.kept = slices.Clone(w.kept[n:])
	return message
}

// message is one request or answer.
type message struct {
	bytes  []byte
	head   int  // where the body begins
	closes bool // the client's connection ends with it
}

// readRequest reads one request whole. A client that waits for it gets its 100 Continue here, since nothing is sent on
// before the body is read.
func (w *wire) readRequest() (Request, message, error) {
	first, err := w.reader.Peek(1)
	if err != nil {
		return Request{}, message{}, err
	}
	if first[0] <= ' ' || first[0] > '~' { // TLS, say, whose client may wait without ever ending a line
		return Request{}, message{}, fmt.Errorf("it begins with %q", first)
	}
	parsed, err := http.ReadRequest(w.reader)
	if err != nil {
		return Request{}, message{}, err
	}
	if parsed.ProtoMajor != 1 {
		return Request{}, message{}, fmt.Errorf("it is %s", parsed.Proto)
	}
	m := message{head: w.consumed(), closes: parsed.Close}
	if parsed.ContentLength != 0 && strings.EqualFold(parsed.Header.Get("Expect"), "100-continue") {
		_, _ = io.WriteString(w, "HTTP/1.1 100 Continue\r\n\r\n") // a client that is gone shows in the read
	}
	w.expect(parsed.Body, parsed.ContentLength)
	var decoded bytes.Buffer
	sink := io.Discard
	if parsed.TransferEncoding != nil {
		sink = &decoded
	}
	if _, err := io.Copy(sink, parsed.Body); err != nil {
		return Request{}, message{}, err
	}
	m.bytes = w.take()
	body := m.bytes[m.head:]
	if parsed.TransferEncoding != nil {
		body = decoded.Bytes()
	}
	return Request{Method: parsed.Method, URL: parsed.URL, Header: parsed.Header, Body: body}, m, nil
}

// readAnswer reads the target's answer to a request of method whole, past every interim one.
func (w *wire) readAnswer(method string) (int, message, error) {
	for {
		parsed, err := http.ReadResponse(w.reader, &http.Request{Method: method})
		if err != nil {
			return 0, message{}, err
		}
		w.expect(parsed.Body, parsed.ContentLength)
		if _, err = io.Copy(io.Discard, parsed.Body); err != nil {
			if w.reader.Buffered() == w.reader.Size() {
				err = fmt.Errorf("%w: %w", errNotCarried, err)
			}
			return 0, message{}, err
		}
		answer := w.take()
		if parsed.StatusCode == http.StatusSwitchingProtocols {
			return 0, message{}, fmt.Errorf("%w: the target answered 101", errNotCarried)
		}
		if parsed.StatusCode >= http.StatusOK {
			return parsed.StatusCode, message{bytes: answer, closes: parsed.Close}, nil
		}
	}
}
