package code

import "crypto/tls"

// tlsmlkem in a comment sets nothing.
//go:debugging tlsmlkem=0 is no directive.

var j = &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13}

var k = `
//go:debug tlsmlkem=0
`

var l = "CurvePreferences"

type config struct{ x int }

var m = config{}

func n(c *tls.Config) { c.MinVersion = tls.VersionTLS12 }
