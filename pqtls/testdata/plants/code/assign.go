package code

import "crypto/tls"

func g(c *tls.Config) {
	c.MinVersion = 0
	c.MinVersion |= tls.VersionTLS13
}
