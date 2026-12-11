package code

import "crypto/tls"

func f(c *tls.Config) { c.CurvePreferences = nil }
