//go:build linux && portalcheck

package main

import (
	"crypto/x509"
	"net/http"
	"testing"
	"time"
)

func TestMISPublicTLS(t *testing.T) {
	c := &http.Client{Transport: schoolTransport(), Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Head(home)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
		t.Fatal("TLS not verified")
	}
	leaf := res.TLS.PeerCertificates[0]
	pool, err := misRoots(x509.NewCertPool())
	if err != nil {
		t.Fatal(err)
	}
	if _, e := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: misHost}); e == nil {
		t.Fatal("accepted without trusted root")
	}
	pool, err = x509.SystemCertPool()
	if err != nil {
		t.Fatal(err)
	}
	pool, err = misRoots(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "invalid.example"}); e == nil {
		t.Fatal("wrong host accepted")
	}
	t.Logf("MIS HTTP %d, verified TLS, negative checks passed", res.StatusCode)
}
