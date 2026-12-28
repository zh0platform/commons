// Package netfault names the network faults the products' tests share, over Toxiproxy's own Go client.
//
//	Down    a new connection is refused or closed at once, open ones are closed
//	Slow    every answer arrives later by Delay
//	Silent  the connection is accepted and the request dropped before the dependency: no answer, no close
//	Cut     the answer ends after Bytes bytes with a normal close, on each connection
//
// After Down or Slow is removed, new connections work; under Slow, open ones do too. After Silent or Cut is removed,
// only new connections work: the ones opened under it are closed or not to be relied on.
package netfault

import (
	"fmt"
	"time"

	toxiproxy "github.com/Shopify/toxiproxy/v2/client"
)

// The faults' names. A go-live record's network faults are Down and Slow (package golive).
const (
	Down   = "down"
	Slow   = "slow"
	Silent = "silent"
	Cut    = "cut"
)

// Fault is one fault: Slow with its Delay in whole milliseconds, Cut with its Bytes, Down and Silent with neither.
type Fault struct {
	Name  string
	Delay time.Duration
	Bytes int64
}

// Apply puts the fault on the named proxy of the Toxiproxy behind api and returns its removal, to be called once. A
// fault the proxy already has is an error. After any other error of Apply or of the removal the proxy's state is unknown:
// reset it with api.ResetState, which removes the faults of every proxy.
func Apply(api *toxiproxy.Client, proxy string, fault Fault) (remove func() error, err error) {
	valid := fault.Delay == 0 && fault.Bytes == 0
	var toxic, stream string
	var attributes toxiproxy.Attributes
	switch fault.Name {
	case Down:
	case Slow:
		valid = fault.Delay > 0 && fault.Delay%time.Millisecond == 0 && fault.Bytes == 0
		toxic, stream, attributes = "latency", "downstream", toxiproxy.Attributes{"latency": fault.Delay.Milliseconds()}
	case Silent:
		toxic, stream, attributes = "timeout", "upstream", toxiproxy.Attributes{"timeout": 0}
	case Cut:
		valid = fault.Bytes > 0 && fault.Delay == 0
		toxic, stream, attributes = "limit_data", "downstream", toxiproxy.Attributes{"bytes": fault.Bytes}
	default:
		valid = false
	}
	if !valid {
		return nil, fmt.Errorf("netfault: %+v is no fault: slow takes a delay of whole milliseconds, cut a number of bytes, down and silent neither", fault)
	}
	found, err := api.Proxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("netfault: %w", err)
	}
	if fault.Name == Down {
		if !found.Enabled { // Toxiproxy would accept it twice
			return nil, fmt.Errorf("netfault: %s is down already", proxy)
		}
		if err := found.Disable(); err != nil {
			return nil, fmt.Errorf("netfault: %w", err)
		}
		return found.Enable, nil
	}
	// Toxiproxy refuses a second toxic of one name.
	if _, err := found.AddToxic(fault.Name, toxic, stream, 1, attributes); err != nil {
		return nil, fmt.Errorf("netfault: %w", err)
	}
	return func() error { return found.RemoveToxic(fault.Name) }, nil
}
