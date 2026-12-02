package config

import "testing"

func TestLoadGRPCServerTLSRequiresConfiguration(t *testing.T) {
	for _, name := range []string{
		"PORTFOLIO_TLS_SERVER_CERT_FILE", "PORTFOLIO_TLS_SERVER_KEY_FILE",
		"PORTFOLIO_TLS_CLIENT_CA_FILE", "PORTFOLIO_TLS_TRADING_CLIENT_DNS_NAME",
	} {
		t.Setenv(name, "")
	}
	if _, _, err := LoadGRPCServerTLS(); err == nil {
		t.Fatal("expected missing TLS settings to fail")
	}
}
