package code

import "crypto/tls"

var o = "//go:debug tlsmlkem=0"

var p = &tls.Config{MinVersion: tls.VersionTLS11, MaxVersion: tls.VersionTLS11}
