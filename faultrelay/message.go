package faultrelay

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

// headroom is a wire's reader: net/http takes a chunked body's trailers only when they fit in it.
const headroom = 64 << 10

var errTooLarge = errors.New("the message is too large")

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
	if len(s.kept) > s.largest {
		return 0, fmt.Errorf("%w: more than %d bytes", errTooLarge, s.largest)
	}
	n, err := s.Conn.Read(p)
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

// take cuts the message just read off the kept bytes.
func (w *wire) take() ([]byte, error) {
	n := w.consumed()
	message := w.kept[:n:n]
	w.kept = append([]byte(nil), w.kept[n:]...)
	if n > w.largest {
		return nil, fmt.Errorf("%w: more than %d bytes", errTooLarge, w.largest)
	}
	return message, nil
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
	body, err := io.ReadAll(parsed.Body)
	if err == nil {
		m.bytes, err = w.take()
	}
	return Request{Method: parsed.Method, URL: parsed.URL, Header: parsed.Header, Body: body}, m, err
}

// readAnswer reads the target's answer to a request of method whole, past every interim one.
func (w *wire) readAnswer(method string) (int, message, error) {
	for {
		parsed, err := http.ReadResponse(w.reader, &http.Request{Method: method})
		if err != nil {
			return 0, message{}, err
		}
		if _, err = io.Copy(io.Discard, parsed.Body); err != nil {
			if w.reader.Buffered() == w.reader.Size() {
				err = fmt.Errorf("%w: %w", errTooLarge, err)
			}
			return 0, message{}, err
		}
		answer, err := w.take()
		if err != nil {
			return 0, message{}, err
		}
		if parsed.StatusCode == http.StatusSwitchingProtocols {
			return 0, message{}, errUpgrade
		}
		if parsed.StatusCode >= http.StatusOK {
			return parsed.StatusCode, message{bytes: answer, closes: parsed.Close}, nil
		}
	}
}

var errUpgrade = errors.New("the target answered 101, and upgrades are not relayed")
