package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"slices"
	"sync"
)

// serverCache keeps the current server certificate in memory; the key is
// never persisted.
type serverCache struct {
	mu    sync.Mutex
	names []string
	cert  tls.Certificate
	ok    bool
}

// ServerCert returns the gRPC server certificate for names: a fresh P-384 key
// signed by the root with the server-auth EKU. It is cached and reissued when
// less than a third of its validity remains or when names differ. IP literals
// become IP SANs, everything else DNS SANs. The chain is leaf plus root.
func (c *CA) ServerCert(names []string) (tls.Certificate, error) {
	if c.cert == nil {
		return tls.Certificate{}, fmt.Errorf("issue server certificate: %w", ErrNotReady)
	}
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	if c.srv.ok && slices.Equal(c.srv.names, names) &&
		c.srv.cert.Leaf.NotAfter.Sub(c.now()) >= LeafValidity/3 {
		return c.srv.cert, nil
	}
	cert, err := c.issueServer(names)
	if err != nil {
		return tls.Certificate{}, err
	}
	c.srv.names, c.srv.cert, c.srv.ok = slices.Clone(names), cert, true
	return cert, nil
}

func (c *CA) issueServer(names []string) (tls.Certificate, error) {
	tpl, err := c.leaf(commonName+" server", LeafValidity, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return tls.Certificate{}, err
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, n)
		}
	}
	priv, err := ecdsa.GenerateKey(elliptic.P384(), crand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate server key: %w", err)
	}
	der, err := x509.CreateCertificate(crand.Reader, tpl, c.cert, &priv.PublicKey, c.key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("sign server certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse server certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der, c.cert.Raw}, PrivateKey: priv, Leaf: leaf}, nil
}
