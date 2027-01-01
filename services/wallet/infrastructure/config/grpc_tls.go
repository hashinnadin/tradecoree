package config

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"
)

func LoadGRPCServerTLS() (*tls.Config, error) {
	certPath := os.Getenv("WALLET_TLS_SERVER_CERT_FILE")
	keyPath := os.Getenv("WALLET_TLS_SERVER_KEY_FILE")
	clientCAPath := os.Getenv("WALLET_TLS_CLIENT_CA_FILE")
	clientDNSNames := parseClientDNSNames(os.Getenv("WALLET_TLS_CLIENT_DNS_NAMES"))
	if len(clientDNSNames) == 0 {
		if legacyName := strings.TrimSpace(os.Getenv("WALLET_TLS_CLIENT_DNS_NAME")); legacyName != "" {
			clientDNSNames = []string{legacyName}
		}
	}
	if certPath == "" || keyPath == "" || clientCAPath == "" || len(clientDNSNames) == 0 {
		return nil, fmt.Errorf("wallet gRPC TLS certificate, key, client CA, and at least one client DNS name are required")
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
			for _, clientDNSName := range clientDNSNames {
				if err := state.PeerCertificates[0].VerifyHostname(clientDNSName); err == nil {
					return nil
				}
			}
			return fmt.Errorf("wallet gRPC client certificate identity is not allowlisted")
		},
	}, nil
}

// LoadGRPCClientIdentities returns the DNS identities used by Wallet's RPC
// authorization layer. The legacy single-client setting remains the Gateway
// identity when the explicit setting is absent.
func LoadGRPCClientIdentities() (gatewayDNSName, tradingDNSName string, err error) {
	gatewayDNSName = strings.TrimSpace(os.Getenv("WALLET_TLS_GATEWAY_CLIENT_DNS_NAME"))
	if gatewayDNSName == "" {
		gatewayDNSName = strings.TrimSpace(os.Getenv("WALLET_TLS_CLIENT_DNS_NAME"))
	}
	tradingDNSName = strings.TrimSpace(os.Getenv("WALLET_TLS_TRADING_CLIENT_DNS_NAME"))
	if gatewayDNSName == "" {
		return "", "", fmt.Errorf("WALLET_TLS_GATEWAY_CLIENT_DNS_NAME is required for RPC authorization")
	}
	if tradingDNSName != "" && strings.EqualFold(gatewayDNSName, tradingDNSName) {
		return "", "", fmt.Errorf("Wallet Gateway and Trading client DNS identities must be different")
	}
	trustedNames := parseClientDNSNames(os.Getenv("WALLET_TLS_CLIENT_DNS_NAMES"))
	if len(trustedNames) == 0 {
		trustedNames = parseClientDNSNames(os.Getenv("WALLET_TLS_CLIENT_DNS_NAME"))
	}
	if !containsClientDNSName(trustedNames, gatewayDNSName) ||
		(tradingDNSName != "" && !containsClientDNSName(trustedNames, tradingDNSName)) {
		return "", "", fmt.Errorf("Wallet RPC client identities must also be present in WALLET_TLS_CLIENT_DNS_NAMES")
	}
	return gatewayDNSName, tradingDNSName, nil
}

func containsClientDNSName(names []string, expected string) bool {
	for _, name := range names {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}

func parseClientDNSNames(value string) []string {
	var names []string
	for _, name := range strings.Split(value, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}
