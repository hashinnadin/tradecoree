package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadGRPCServerTLSRequiresConfiguration(t *testing.T) {
	for _, name := range []string{
		"TRADING_TLS_SERVER_CERT_FILE", "TRADING_TLS_SERVER_KEY_FILE",
		"TRADING_TLS_CLIENT_CA_FILE", "TRADING_TLS_CLIENT_DNS_NAME",
	} {
		t.Setenv(name, "")
	}
	if _, _, err := LoadGRPCServerTLS(); err == nil {
		t.Fatal("expected missing Trading TLS settings to fail")
	}
}

func TestLoadGRPCServerTLSRequiresConfiguredGatewayIdentity(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey := createTradingTestCA(t, dir)
	serverCert := createTradingTestIdentity(t, dir, "trading", "trading-service", caCert, caKey, x509.ExtKeyUsageServerAuth)
	gatewayCert := createTradingTestIdentity(t, dir, "gateway", "api-gateway", caCert, caKey, x509.ExtKeyUsageClientAuth)

	t.Setenv("TRADING_TLS_SERVER_CERT_FILE", filepath.Join(dir, "trading.crt"))
	t.Setenv("TRADING_TLS_SERVER_KEY_FILE", filepath.Join(dir, "trading.key"))
	t.Setenv("TRADING_TLS_CLIENT_CA_FILE", filepath.Join(dir, "ca.crt"))
	t.Setenv("TRADING_TLS_CLIENT_DNS_NAME", "api-gateway")

	config, identity, err := LoadGRPCServerTLS()
	if err != nil {
		t.Fatalf("load Trading TLS config: %v", err)
	}
	if identity != "api-gateway" {
		t.Fatalf("Gateway identity = %q, want api-gateway", identity)
	}
	if config.ClientAuth != tls.RequireAndVerifyClientCert || config.MinVersion != tls.VersionTLS12 {
		t.Fatalf("server TLS requirements = clientAuth %v, minVersion %v", config.ClientAuth, config.MinVersion)
	}
	if err := config.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{gatewayCert}}); err != nil {
		t.Fatalf("expected configured Gateway certificate to pass identity check: %v", err)
	}
	if err := config.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{serverCert}}); err == nil {
		t.Fatal("expected a different DNS identity to be rejected")
	}
	if err := config.VerifyConnection(tls.ConnectionState{}); err == nil {
		t.Fatal("expected missing peer certificate to be rejected")
	}
}

func createTradingTestCA(t *testing.T, dir string) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	writeTradingTestPEM(t, filepath.Join(dir, "ca.crt"), "CERTIFICATE", der)
	return certificate, key
}

func createTradingTestIdentity(
	t *testing.T,
	dir, fileName, dnsName string,
	ca *x509.Certificate,
	caKey *ecdsa.PrivateKey,
	usage x509.ExtKeyUsage,
) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(int64(len(fileName) + 1)),
		Subject:      pkix.Name{CommonName: dnsName}, DNSNames: []string{dnsName},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	writeTradingTestPEM(t, filepath.Join(dir, fileName+".crt"), "CERTIFICATE", der)
	writeTradingTestPEM(t, filepath.Join(dir, fileName+".key"), "EC PRIVATE KEY", keyDER)
	return certificate
}

func writeTradingTestPEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}
