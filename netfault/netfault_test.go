//go:build database

package netfault

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	toxiproxy "github.com/Shopify/toxiproxy/v2/client"
	"github.com/zh0platform/commons/withdb"
)

const (
	wide  = 10 * time.Second // bounds what must happen
	delay = 2 * time.Second  // Slow's
	short = time.Second      // below delay: an answer inside it was not slowed
)

// Each fault as a client of the proxy sees it, and after its removal. The proxy's upstream is Toxiproxy's own API, so
// a request that arrives leaves a trace there: the proxy it created.
func TestEachFaultAsAClientSeesIt(t *testing.T) {
	x := start(t)
	x.answers(t, wide)

	t.Run("a fault that cannot be meant is refused", func(t *testing.T) {
		for _, fault := range []Fault{
			{}, {Name: "latency"}, {Name: Slow}, {Name: Slow, Delay: -delay}, {Name: Slow, Delay: time.Millisecond + 1},
			{Name: Slow, Delay: delay, Bytes: 1}, {Name: Cut}, {Name: Cut, Bytes: -1}, {Name: Cut, Bytes: 1, Delay: delay},
			{Name: Down, Delay: delay}, {Name: Silent, Bytes: 1},
		} {
			if _, err := Apply(x.api, x.name, fault); err == nil {
				t.Errorf("%+v applied", fault)
			}
		}
		x.answers(t, wide)
	})
	t.Run(Down, func(t *testing.T) {
		held := x.dial(t)
		held.answers(t, wide)
		remove := x.apply(t, Fault{Name: Down})
		if said, err := held.read(wide); !ended(err) || len(said) > 0 {
			t.Errorf("a connection open before: %q, %v, want it closed", said, err)
		}
		if said, err := x.fresh(get, wide); !ended(err) || len(said) > 0 {
			t.Errorf("a new connection: %q, %v, want it refused or closed at once", said, err)
		}
		remove()
		x.answers(t, wide)
	})
	t.Run(Slow, func(t *testing.T) {
		held := x.dial(t)
		held.answers(t, wide)
		remove := x.apply(t, Fault{Name: Slow, Delay: delay})
		if said, err := x.fresh(get, short); !errors.Is(err, os.ErrDeadlineExceeded) || len(said) > 0 {
			t.Errorf("a request with a deadline below the delay: %q, %v, want its deadline", said, err)
		}
		// The answer is slowed, not the request: the API has it while the client still waits.
		slowed, began, arrived := x.dial(t), time.Now(), x.name+"-slow"
		slowed.send(t, create(arrived))
		for !x.has(t, arrived) {
			if time.Since(began) > wide {
				t.Fatal("the request never arrived")
			}
		}
		if after := time.Since(began); after >= delay {
			t.Errorf("the request arrived after %v, the delay is %v", after, delay)
		}
		if said, err := slowed.read(wide); err != nil || !bytes.HasPrefix(said, []byte("HTTP/1.1 201 ")) {
			t.Errorf("a request with a longer deadline: %q, %v", said, err)
		}
		if after := time.Since(began); after < delay {
			t.Errorf("answered after %v, the delay is %v", after, delay)
		}
		remove()
		x.answers(t, short)
		held.answers(t, short)
	})
	t.Run(Silent, func(t *testing.T) {
		remove := x.apply(t, Fault{Name: Silent})
		dropped, lost := x.dial(t), x.name+"-silent"
		dropped.send(t, create(lost))
		if said, err := dropped.read(short); !errors.Is(err, os.ErrDeadlineExceeded) || len(said) > 0 {
			t.Errorf("a request: %q, %v, want no answer and no close", said, err)
		}
		remove()
		if said, err := dropped.read(wide); !ended(err) || len(said) > 0 {
			t.Errorf("its connection after the removal: %q, %v, want it closed", said, err)
		}
		if x.has(t, lost) { // the connection is closed, so nothing of it is still under way
			t.Error("the request reached the dependency")
		}
		x.answers(t, wide)
	})
	t.Run(Cut, func(t *testing.T) {
		const n = 50 // inside the answer's head
		remove := x.apply(t, Fault{Name: Cut, Bytes: n})
		for range 2 { // each connection has its own count
			c := x.dial(t)
			c.send(t, get)
			_ = c.SetReadDeadline(time.Now().Add(wide))
			if said, err := io.ReadAll(c); err != nil || len(said) != n {
				t.Errorf("%d bytes, %v, want %d and a normal close", len(said), err, n)
			}
		}
		remove()
		x.answers(t, wide)
	})
}

// system is one proxy of the run's Toxiproxy, before Toxiproxy's own API.
type system struct {
	api           *toxiproxy.Client
	name, address string
}

func start(t *testing.T) system {
	t.Helper()
	address := func(port string) string {
		at, err := withdb.Service(t.Context(), "toxiproxy", port)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	x := system{api: toxiproxy.NewClient(address("8474")), name: fmt.Sprintf("netfault-%d", time.Now().UnixNano()), address: address("8666")}
	proxy, err := x.api.CreateProxy(x.name, "0.0.0.0:8666", "127.0.0.1:8474")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // the client takes no context, so this outlives the test's
		if err := proxy.Delete(); err != nil {
			t.Error(err)
		}
	})
	return x
}

// apply applies the fault, sees a second application refused, and returns the removal.
func (x system) apply(t *testing.T, fault Fault) (remove func()) {
	t.Helper()
	undo, err := Apply(x.api, x.name, fault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(x.api, x.name, fault); err == nil {
		t.Errorf("%s applied twice", fault.Name)
	}
	return func() {
		t.Helper()
		if err := undo(); err != nil {
			t.Fatal(err)
		}
	}
}

// has asks the API directly whether a request created the proxy, and deletes it.
func (x system) has(t *testing.T, name string) bool {
	t.Helper()
	all, err := x.api.Proxies()
	if err != nil {
		t.Fatal(err)
	}
	made, ok := all[name]
	if ok {
		if err := made.Delete(); err != nil {
			t.Error(err)
		}
	}
	return ok
}

const get = "GET /version HTTP/1.1\r\nHost: toxiproxy\r\n\r\n"

// create is a request that leaves a proxy of this name, not listening, in the API.
func create(name string) string {
	body := fmt.Sprintf(`{"name": %q, "listen": "127.0.0.1:0", "upstream": "127.0.0.1:1", "enabled": false}`, name)
	return fmt.Sprintf("POST /proxies HTTP/1.1\r\nHost: toxiproxy\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
}

type connection struct{ net.Conn }

func (x system) open() (connection, error) {
	c, err := (&net.Dialer{Timeout: wide}).DialContext(context.Background(), "tcp", x.address)
	return connection{c}, err
}

func (x system) dial(t *testing.T) connection {
	t.Helper()
	c, err := x.open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// fresh sends the request on a connection of its own and reads what comes first.
func (x system) fresh(request string, within time.Duration) ([]byte, error) {
	c, err := x.open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	if _, err := io.WriteString(c, request); err != nil {
		return nil, err
	}
	return c.read(within)
}

// answers fails the test unless a request on a new connection is answered in full.
func (x system) answers(t *testing.T, within time.Duration) {
	t.Helper()
	x.dial(t).answers(t, within)
}

func (c connection) send(t *testing.T, request string) {
	t.Helper()
	if _, err := io.WriteString(c, request); err != nil {
		t.Fatal(err)
	}
}

// read returns what the connection's next read brings.
func (c connection) read(within time.Duration) ([]byte, error) {
	_ = c.SetReadDeadline(time.Now().Add(within))
	said := make([]byte, 4096)
	n, err := c.Read(said)
	return said[:n], err
}

func (c connection) answers(t *testing.T, within time.Duration) {
	t.Helper()
	c.send(t, get)
	said, err := c.read(within)
	if err != nil || !bytes.HasPrefix(said, []byte("HTTP/1.1 200 ")) || !bytes.Contains(said, []byte(`"version"`)) {
		t.Errorf("a request: %q, %v, want the API's version", said, err)
	}
}

// ended says that the connection failed or ended, which a deadline is not.
func ended(err error) bool {
	return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
}
