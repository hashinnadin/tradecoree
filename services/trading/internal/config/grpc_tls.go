package config

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"
)

// LoadGRPCServerTLS loads the Trading server identity and the CA used to
// authenticate Gateway clients. The expected Gateway DNS SAN is returned for
// use by the gRPC authorization interceptor as well.
func LoadGRPCServerTLS() (*tls.Config, string, error) {
	certPath := os.Getenv("TRADING_TLS_SERVER_CERT_FILE")
	keyPath := os.Getenv("TRADING_TLS_SERVER_KEY_FILE")
	clientCAPath := os.Getenv("TRADING_TLS_CLIENT_CA_FILE")
	gatewayDNSName := os.Getenv("TRADING_TLS_CLIENT_DNS_NAME")
	if certPath == "" || keyPath == "" || clientCAPath == "" || gatewayDNSName == "" {
		return nil, "", fmt.Errorf("Trading gRPC TLS server certificate, key, client CA, and Gateway DNS name are required")
	}

	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, "", fmt.Errorf("load Trading gRPC TLS certificate: %w", err)
	}

	clientCABytes, err := os.ReadFile(clientCAPath)
	if err != nil {
		return nil, "", fmt.Errorf("read Trading gRPC client CA: %w", err)
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(clientCABytes) {
		return nil, "", fmt.Errorf("Trading gRPC client CA file contains no valid certificates")
	}

	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		ClientCAs:    clientCAs,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("Trading gRPC client certificate is required")
			}
			if !hasExactDNSName(state.PeerCertificates[0], gatewayDNSName) {
				return fmt.Errorf("Trading gRPC client certificate identity is invalid")
			}
			return nil
		},
	}, gatewayDNSName, nil
}

func hasExactDNSName(certificate *x509.Certificate, expected string) bool {
	for _, name := range certificate.DNSNames {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}
