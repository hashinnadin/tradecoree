package client

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func TestLoadTradingClientConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("TRADING_GRPC_ADDRESS", "")
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "")
	t.Setenv("TRADING_GRPC_RPC_TIMEOUT", "")
	t.Setenv("TRADING_TLS_CERT_FILE", "gateway.crt")
	t.Setenv("TRADING_TLS_KEY_FILE", "gateway.key")
	t.Setenv("TRADING_TLS_CA_FILE", "trading-ca.crt")
	t.Setenv("TRADING_TLS_SERVER_NAME", "trading-service")
	config, err := LoadTradingClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Address != "localhost:50053" || config.DialTimeout != 3*time.Second || config.RPCTimeout != 5*time.Second {
		t.Fatalf("default Trading client config = %+v", config)
	}
	t.Setenv("TRADING_GRPC_ADDRESS", "trading.internal:50053")
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "750ms")
	t.Setenv("TRADING_GRPC_RPC_TIMEOUT", "2s")
	config, err = LoadTradingClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Address != "trading.internal:50053" || config.DialTimeout != 750*time.Millisecond || config.RPCTimeout != 2*time.Second {
		t.Fatalf("overridden Trading client config = %+v", config)
	}
}

func TestLoadTradingClientConfigRejectsInvalidTimeout(t *testing.T) {
	t.Setenv("TRADING_TLS_CERT_FILE", "gateway.crt")
	t.Setenv("TRADING_TLS_KEY_FILE", "gateway.key")
	t.Setenv("TRADING_TLS_CA_FILE", "trading-ca.crt")
	t.Setenv("TRADING_TLS_SERVER_NAME", "trading-service")
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "0s")
	if _, err := LoadTradingClientConfig(); err == nil {
		t.Fatal("expected non-positive dial timeout to be rejected")
	}
}

func TestLoadTradingClientConfigRequiresMTLSSettings(t *testing.T) {
	t.Setenv("TRADING_TLS_CERT_FILE", "")
	t.Setenv("TRADING_TLS_KEY_FILE", "")
	t.Setenv("TRADING_TLS_CA_FILE", "")
	t.Setenv("TRADING_TLS_SERVER_NAME", "")
	if _, err := LoadTradingClientConfig(); err == nil {
		t.Fatal("expected missing Trading mTLS settings to fail")
	}
}

func TestNewTradingClientWithConfigReportsConnectionFailure(t *testing.T) {
	certFile, keyFile, caFile, _, _ := createGatewayTLSFiles(t)
	client, connection, err := NewTradingClientWithConfig(TradingClientConfig{
		Address: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, RPCTimeout: time.Second,
		ClientCertFile: certFile, ClientKeyFile: keyFile, ServerCAFile: caFile, ServerName: "trading-service",
	})
	if err == nil {
		if connection != nil {
			_ = connection.Close()
		}
		t.Fatal("expected connection to unavailable Trading Service to fail")
	}
	if client != nil || connection != nil {
		t.Fatal("expected no client or connection after failed dial")
	}
}

func TestNewTradingClientWithConfigEstablishesVerifiedMTLSConnection(t *testing.T) {
	clientCertFile, clientKeyFile, caFile, serverCertFile, serverKeyFile := createGatewayTLSFiles(t)
	caBytes, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(caBytes) {
		t.Fatal("failed to load client CA")
	}
	serverCertificate, err := tls.LoadX509KeyPair(serverCertFile, serverKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	serverTLS := &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{serverCertificate},
		ClientCAs: clientCAs, ClientAuth: tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || !hasDNSName(state.PeerCertificates[0], "api-gateway") {
				return errors.New("unexpected Gateway client identity")
			}
			return nil
		},
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(grpc.Creds(credentials.NewTLS(serverTLS)))
	tradingv1.RegisterTradingServiceServer(grpcServer, &tradingClientTestServer{})
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(func() { grpcServer.Stop(); _ = listener.Close() })

	client, connection, err := NewTradingClientWithConfig(TradingClientConfig{
		Address: listener.Addr().String(), DialTimeout: 3 * time.Second, RPCTimeout: time.Second,
		ClientCertFile: clientCertFile, ClientKeyFile: clientKeyFile,
		ServerCAFile: caFile, ServerName: "trading-service",
	})
	if err != nil {
		t.Fatalf("create mTLS Trading client: %v", err)
	}
	defer connection.Close()
	response, err := client.GetOrder(context.Background(), &tradingv1.GetOrderRequest{OrderId: "order-id"})
	if err != nil || response.GetOrderId() != "order-id" {
		t.Fatalf("mTLS Trading RPC response=%v error=%v", response, err)
	}
}

type tradingClientTestServer struct {
	tradingv1.UnimplementedTradingServiceServer
}

func (*tradingClientTestServer) GetOrder(_ context.Context, request *tradingv1.GetOrderRequest) (*tradingv1.OrderResponse, error) {
	return &tradingv1.OrderResponse{OrderId: request.GetOrderId()}, nil
}

func hasDNSName(certificate *x509.Certificate, expected string) bool {
	for _, name := range certificate.DNSNames {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}

func createGatewayTLSFiles(t *testing.T) (string, string, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "api-gateway"},
		DNSNames: []string{"api-gateway"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	clientKeyDER, err := x509.MarshalECPrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(dir, "gateway.crt")
	keyFile := filepath.Join(dir, "gateway.key")
	caFile := filepath.Join(dir, "ca.crt")
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "trading-service"},
		DNSNames: []string{"trading-service"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	serverKeyDER, err := x509.MarshalECPrivateKey(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	serverCertFile := filepath.Join(dir, "trading.crt")
	serverKeyFile := filepath.Join(dir, "trading.key")
	writeTestPEM(t, certFile, "CERTIFICATE", clientDER)
	writeTestPEM(t, keyFile, "EC PRIVATE KEY", clientKeyDER)
	writeTestPEM(t, caFile, "CERTIFICATE", caDER)
	writeTestPEM(t, serverCertFile, "CERTIFICATE", serverDER)
	writeTestPEM(t, serverKeyFile, "EC PRIVATE KEY", serverKeyDER)
	return certFile, keyFile, caFile, serverCertFile, serverKeyFile
}

func writeTestPEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}
