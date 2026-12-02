package nettest

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// A connection to the closed port is refused at once, not left waiting.
func TestClosedPortRefusesConnections(t *testing.T) {
	_, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ClosedPort(t))), 5*time.Second)
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("dial the closed port = %v, want connection refused", err)
	}
}

// Apple refuses a TLS server certificate valid for more than 825 days, private roots included, and public roots allow
// 398; the authority itself keeps its ten years.
func TestServerCertificateStaysWithinAppleValidityLimit(t *testing.T) {
	authority, err := NewAuthority()
	if err != nil {
		t.Fatal(err)
	}
	certPEM, _, err := authority.ServerCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if got := validity(t, certPEM); got > 398*24*time.Hour {
		t.Errorf("server certificate valid for %v, want at most 398 days", got)
	}
	if got := validity(t, authority.PEM()); got < 10*365*24*time.Hour {
		t.Errorf("authority valid for %v, want ten years", got)
	}
}

func validity(t *testing.T, certPEM string) time.Duration {
	t.Helper()
	block, _ := pem.Decode([]byte(certPEM))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert.NotAfter.Sub(cert.NotBefore)
}
