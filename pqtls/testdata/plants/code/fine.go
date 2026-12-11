package code

import "crypto/tls"

var j = &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13}

var l = "CurvePreferences"

type config struct{ x int }

var m = config{}

func n(c *tls.Config) { c.MinVersion = tls.VersionTLS12 }
