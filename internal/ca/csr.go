package ca

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// ErrBadCSR wraps every refusal of a certificate request.
var ErrBadCSR = errors.New("certificate request rejected")

// checkCSR validates PEM shape, the request signature and the key type
// (Ed25519 or ECDSA P-256/P-384; RSA is rejected).
func checkCSR(csrPEM []byte) (*x509.CertificateRequest, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, fmt.Errorf("%w: expected a PEM CERTIFICATE REQUEST", ErrBadCSR)
	}
	req, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCSR, err)
	}
	if err := req.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: signature: %v", ErrBadCSR, err)
	}
	switch k := req.PublicKey.(type) {
	case ed25519.PublicKey:
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return nil, fmt.Errorf("%w: ECDSA keys must use P-256 or P-384", ErrBadCSR)
		}
	default:
		return nil, fmt.Errorf("%w: key must be Ed25519 or ECDSA P-256/P-384", ErrBadCSR)
	}
	return req, nil
}

// CheckCSR reports whether csrPEM would be accepted by SignAgentCSR, so
// callers can refuse a bad request before spending a token on it.
func CheckCSR(csrPEM []byte) error {
	_, err := checkCSR(csrPEM)
	return err
}

// SignAgentCSR issues an agent certificate for the key in csrPEM. The CSR's
// subject and SANs are ignored: the CA sets CN "hortix-agent <name>", the URI
// SAN urn:hortix:agent:<agentID>, 90 days of validity and the client-auth
// extended key usage only. The agent keeps its private key.
func (c *CA) SignAgentCSR(csrPEM []byte, agentID uuid.UUID, name string) ([]byte, *x509.Certificate, error) {
	if err := CheckAgentName(name); err != nil {
		return nil, nil, fmt.Errorf("sign agent certificate request: %w", err)
	}
	if c.cert == nil {
		return nil, nil, fmt.Errorf("sign agent certificate request: %w", ErrNotReady)
	}
	req, err := checkCSR(csrPEM)
	if err != nil {
		return nil, nil, err
	}
	tpl, err := c.leaf(agentCNPrefix+name, LeafValidity, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return nil, nil, err
	}
	tpl.URIs = append(tpl.URIs, agentURI(agentID))
	der, err := x509.CreateCertificate(crand.Reader, tpl, c.cert, req.PublicKey, c.key)
	if err != nil {
		return nil, nil, fmt.Errorf("sign agent certificate: %w", err)
	}
	crt, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, fmt.Errorf("parse signed certificate: %w", err)
	}
	return pemCert(der), crt, nil
}
