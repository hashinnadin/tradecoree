package client

import "testing"

func TestNewWalletClientRequiresTLSConfiguration(t *testing.T) {
	t.Setenv("WALLET_SERVICE_ADDR", "")
	t.Setenv("WALLET_TLS_CERT_FILE", "")
	t.Setenv("WALLET_TLS_KEY_FILE", "")
	t.Setenv("WALLET_TLS_CA_FILE", "")

	client, conn, err := NewWalletClient()
	if err == nil {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatal("expected missing TLS configuration to fail")
	}
	if client != nil || conn != nil {
		t.Fatal("expected no client or connection when TLS configuration is missing")
	}
}
