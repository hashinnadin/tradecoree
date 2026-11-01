package config

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

func LoadGRPCServerTLS() (*tls.Config, error) {
	certPath := os.Getenv("WALLET_TLS_SERVER_CERT_FILE")
	keyPath := os.Getenv("WALLET_TLS_SERVER_KEY_FILE")
	clientCAPath := os.Getenv("WALLET_TLS_CLIENT_CA_FILE")
	clientDNSName := os.Getenv("WALLET_TLS_CLIENT_DNS_NAME")
	if certPath == "" || keyPath == "" || clientCAPath == "" || clientDNSName == "" {
		return nil, fmt.Errorf("wallet gRPC TLS certificate, key, client CA, and client DNS name are required")
	}

	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("load wallet gRPC TLS certificate: %w", err)
	}

	clientCABytes, err := os.ReadFile(clientCAPath)
	if err != nil {
		return nil, fmt.Errorf("read wallet gRPC client CA: %w", err)
	}

	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(clientCABytes) {
		return nil, fmt.Errorf("wallet gRPC client CA file contains no valid certificates")
	}

	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		ClientCAs:    clientCAs,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("wallet gRPC client certificate is required")
			}
			if err := state.PeerCertificates[0].VerifyHostname(clientDNSName); err != nil {
				return fmt.Errorf("wallet gRPC client certificate identity is invalid: %w", err)
			}
			return nil
		},
	}, nil
}
