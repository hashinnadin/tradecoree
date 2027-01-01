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

func TestLoadGRPCServerTLSRequiresClientCertificate(t *testing.T) {
	t.Setenv("WALLET_TLS_SERVER_CERT_FILE", "")
	t.Setenv("WALLET_TLS_SERVER_KEY_FILE", "")
	t.Setenv("WALLET_TLS_CLIENT_CA_FILE", "")
	t.Setenv("WALLET_TLS_CLIENT_DNS_NAME", "")
	t.Setenv("WALLET_TLS_CLIENT_DNS_NAMES", "")

	if _, err := LoadGRPCServerTLS(); err == nil {
		t.Fatal("expected missing TLS configuration to fail")
	}
}

func TestLoadGRPCClientIdentitiesSupportsTradingIdentity(t *testing.T) {
	t.Setenv("WALLET_TLS_GATEWAY_CLIENT_DNS_NAME", "api-gateway")
	t.Setenv("WALLET_TLS_TRADING_CLIENT_DNS_NAME", "trading-service")
	t.Setenv("WALLET_TLS_CLIENT_DNS_NAMES", "api-gateway,trading-service")
	gateway, trading, err := LoadGRPCClientIdentities()
	if err != nil || gateway != "api-gateway" || trading != "trading-service" {
		t.Fatalf("client identities = %q, %q, %v", gateway, trading, err)
	}
}

func TestLoadGRPCServerTLSRequiresExpectedClientIdentity(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey := createTestCA(t, dir)
	serverCert := createTestCertificate(t, dir, "wallet", "wallet", caCert, caKey)
	clientCert := createTestCertificate(t, dir, "gateway", "api-gateway", caCert, caKey)
	tradingCert := createTestCertificate(t, dir, "trading", "trading-service", caCert, caKey)

	t.Setenv("WALLET_TLS_SERVER_CERT_FILE", filepath.Join(dir, "wallet.crt"))
	t.Setenv("WALLET_TLS_SERVER_KEY_FILE", filepath.Join(dir, "wallet.key"))
	t.Setenv("WALLET_TLS_CLIENT_CA_FILE", filepath.Join(dir, "ca.crt"))
	t.Setenv("WALLET_TLS_CLIENT_DNS_NAME", "")
	t.Setenv("WALLET_TLS_CLIENT_DNS_NAMES", "api-gateway, trading-service")

	config, err := LoadGRPCServerTLS()
	if err != nil {
		t.Fatalf("load wallet TLS config: %v", err)
	}
	if config.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatalf("client auth = %v, want RequireAndVerifyClientCert", config.ClientAuth)
	}
	if err := config.VerifyConnection(tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{clientCert},
	}); err != nil {
		t.Fatalf("expected gateway certificate to be accepted: %v", err)
	}
	if err := config.VerifyConnection(tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{tradingCert},
	}); err != nil {
		t.Fatalf("expected Trading certificate to be accepted: %v", err)
	}
	if err := config.VerifyConnection(tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{serverCert},
	}); err == nil {
		t.Fatal("expected certificate with unexpected DNS identity to be rejected")
	}
	if err := config.VerifyConnection(tls.ConnectionState{}); err == nil {
		t.Fatal("expected missing client certificate to be rejected")
	}
}

func createTestCA(t *testing.T, dir string) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create CA certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatalf("parse CA certificate: %v", err)
	}
	writePEM(t, filepath.Join(dir, "ca.crt"), "CERTIFICATE", certDER)
	return cert, key
}

func createTestCertificate(
	t *testing.T,
	dir string,
	name string,
	dnsName string,
	ca *x509.Certificate,
	caKey *ecdsa.PrivateKey,
) *x509.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate %s key: %v", name, err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(int64(len(name) + 1)),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create %s certificate: %v", name, err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatalf("parse %s certificate: %v", name, err)
	}
	writePEM(t, filepath.Join(dir, name+".crt"), "CERTIFICATE", certDER)
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal %s key: %v", name, err)
	}
	writePEM(t, filepath.Join(dir, name+".key"), "EC PRIVATE KEY", keyDER)
	return cert
}

func writePEM(t *testing.T, path, blockType string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{
		Type:  blockType,
		Bytes: data,
	}), 0600); err != nil {
		t.Fatalf("write PEM file: %v", err)
	}
}
