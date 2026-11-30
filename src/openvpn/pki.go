package openvpn

// The certificates of the VPN (plan 56). Cosmos is the certificate authority:
// one CA for the server, a server certificate and one certificate per client,
// all ECDSA P-256, and a CRL rewritten at every revocation. The CA's key never
// leaves Cosmos's folder; the container sees the server's own key and the
// public pieces only.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"time"
)

// validity of everything the CA signs. Revocation, not expiry, ends a client.
const certYears = 10

// KeyPair is a certificate and its key, both PEM.
type KeyPair struct {
	Cert string
	Key  string
}

func newSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	return rand.Int(rand.Reader, limit)
}

func newKey() (*ecdsa.PrivateKey, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, "", err
	}
	return key, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

func certPEM(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// NewCA makes the authority. name is only a label (the server's name).
func NewCA(name string, now time.Time) (KeyPair, error) {
	key, keyPEM, err := newKey()
	if err != nil {
		return KeyPair{}, err
	}
	serial, err := newSerial()
	if err != nil {
		return KeyPair{}, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Cosmos VPN CA " + name},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(certYears, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{Cert: certPEM(der), Key: keyPEM}, nil
}

type parsedCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func parseCA(ca KeyPair) (parsedCA, error) {
	cb, _ := pem.Decode([]byte(ca.Cert))
	kb, _ := pem.Decode([]byte(ca.Key))
	if cb == nil || kb == nil {
		return parsedCA{}, errors.New("the VPN's CA is not readable")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return parsedCA{}, err
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return parsedCA{}, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || !cert.IsCA {
		return parsedCA{}, errors.New("the VPN's CA is not an ECDSA authority")
	}
	return parsedCA{cert: cert, key: key}, nil
}

// Issue signs a certificate for the server (server true) or for a client.
// The common name is what OpenVPN reports and what the client is known by.
func Issue(ca KeyPair, commonName string, server bool, now time.Time) (KeyPair, string, error) {
	if !validCommonName(commonName) {
		return KeyPair{}, "", errors.New("invalid certificate name")
	}
	p, err := parseCA(ca)
	if err != nil {
		return KeyPair{}, "", err
	}
	key, keyPEM, err := newKey()
	if err != nil {
		return KeyPair{}, "", err
	}
	serial, err := newSerial()
	if err != nil {
		return KeyPair{}, "", err
	}
	usage := x509.ExtKeyUsageClientAuth
	if server {
		usage = x509.ExtKeyUsageServerAuth
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(certYears, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyAgreement,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, p.cert, &key.PublicKey, p.key)
	if err != nil {
		return KeyPair{}, "", err
	}
	return KeyPair{Cert: certPEM(der), Key: keyPEM}, serial.Text(16), nil
}

// CRL lists the revoked serials (hex, as Issue returns them). It is valid
// for as long as the certificates: OpenVPN refuses every client once a CRL
// has expired, and a new one is written at every revocation anyway.
func CRL(ca KeyPair, revoked []string, now time.Time) (string, error) {
	p, err := parseCA(ca)
	if err != nil {
		return "", err
	}
	entries := []x509.RevocationListEntry{}
	for _, s := range revoked {
		n, ok := new(big.Int).SetString(s, 16)
		if !ok {
			return "", errors.New("invalid serial in the revocation list")
		}
		entries = append(entries, x509.RevocationListEntry{SerialNumber: n, RevocationTime: now})
	}
	number := big.NewInt(now.Unix())
	der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:                    number,
		ThisUpdate:                now.Add(-time.Hour),
		NextUpdate:                now.AddDate(certYears, 0, 0),
		RevokedCertificateEntries: entries,
	}, p.cert, p.key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})), nil
}

// validCommonName: what the fork uses as names (client ids and "server"):
// lower-case letters, digits and dashes, 1 to 40, so it is safe in file
// names, OpenVPN's configuration and the management interface.
func validCommonName(s string) bool {
	if len(s) < 1 || len(s) > 40 {
		return false
	}
	for i, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(s)-1:
		default:
			return false
		}
	}
	return true
}
