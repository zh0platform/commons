package code

import (
	"crypto/tls"
	"os"
)

// tlsmlkem in a test's comment sets nothing.
//go:debugging tlsmlkem=0 is no directive.

var k = `
//go:debug tlsmlkem=0
`

var o = "//go:debug tlsmlkem=0"

var p = &tls.Config{MinVersion: tls.VersionTLS11, MaxVersion: tls.VersionTLS11}

func r() { _ = os.Setenv("GODEBUG", "tlsmlkem=0") }
