package main

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"errors"
	"net/http"
	"sync"
)

const misHost = "mis.bjtu.edu.cn"

//go:embed mis-intermediate.pem
var issuerPEM []byte

// The supplied issuer is a chain-building hint, never an independent trust
// anchor. Any chain through it must also validate against the original roots.
func misRoots(roots *x509.CertPool) (*x509.CertPool, error) {
	block, _ := pem.Decode(issuerPEM)
	if block == nil {
		return nil, errors.New("missing intermediate")
	}
	issuer, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !issuer.IsCA {
		return nil, errors.New("invalid intermediate")
	}
	pool := roots.Clone()
	pool.AddCertWithConstraint(issuer, func(chain []*x509.Certificate) error {
		if len(chain) == 0 {
			return errors.New("no leaf certificate")
		}
		intermediates := x509.NewCertPool()
		intermediates.AddCert(issuer)
		for _, cert := range chain[1:] {
			intermediates.AddCert(cert)
		}
		_, err := chain[0].Verify(x509.VerifyOptions{DNSName: misHost, Roots: roots, Intermediates: intermediates})
		return err
	})
	return pool, nil
}

type misOnly struct{ base, portal http.RoundTripper }

func (tr misOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == misHost && req.URL.Scheme == "https" {
		return tr.portal.RoundTrip(req)
	}
	return tr.base.RoundTrip(req)
}
func (tr misOnly) CloseIdleConnections() {
	for _, t := range []http.RoundTripper{tr.portal, tr.base} {
		if c, ok := t.(interface{ CloseIdleConnections() }); ok {
			c.CloseIdleConnections()
		}
	}
}

var schoolTransport = sync.OnceValue(func() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return base
	}
	pool, err := misRoots(roots)
	if err != nil {
		return base
	}
	portal := base.Clone()
	if portal.TLSClientConfig == nil {
		portal.TLSClientConfig = &tls.Config{}
	}
	portal.TLSClientConfig.RootCAs = pool
	return misOnly{base: base, portal: portal}
})
