package code

import "crypto/tls"

var h = &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS12}

func i(c *tls.Config) {
	c.MaxVersion = tls.VersionTLS12
	c.MaxVersion--
}
