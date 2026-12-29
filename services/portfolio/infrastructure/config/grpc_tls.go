package config

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"
)

func LoadGRPCServerTLS() (*tls.Config, string, error) {
	certPath := os.Getenv("PORTFOLIO_TLS_SERVER_CERT_FILE")
	keyPath := os.Getenv("PORTFOLIO_TLS_SERVER_KEY_FILE")
	clientCAPath := os.Getenv("PORTFOLIO_TLS_CLIENT_CA_FILE")
	tradingDNSName := strings.TrimSpace(os.Getenv("PORTFOLIO_TLS_TRADING_CLIENT_DNS_NAME"))
	if certPath == "" || keyPath == "" || clientCAPath == "" || tradingDNSName == "" {
		return nil, "", fmt.Errorf("Portfolio gRPC server certificate, key, client CA, and Trading client DNS name are required")
	}

	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, "", fmt.Errorf("load Portfolio gRPC TLS certificate: %w", err)
	}
	clientCABytes, err := os.ReadFile(clientCAPath)
	if err != nil {
		return nil, "", fmt.Errorf("read Portfolio gRPC client CA: %w", err)
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(clientCABytes) {
		return nil, "", fmt.Errorf("Portfolio gRPC client CA file contains no valid certificates")
	}

	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		ClientCAs:    clientCAs,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("Portfolio gRPC Trading client certificate is required")
			}
			if !hasExactDNSName(state.PeerCertificates[0], tradingDNSName) {
				return fmt.Errorf("Portfolio gRPC client certificate identity is invalid")
			}
			return nil
		},
	}, tradingDNSName, nil
}

func hasExactDNSName(certificate *x509.Certificate, expected string) bool {
	for _, name := range certificate.DNSNames {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}
