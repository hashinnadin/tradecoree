package handler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashinnadin/TradeCore/services/portfolio/infrastructure/config"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func TestPortfolioServerAcceptsTradingClientMTLS(t *testing.T) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal("could not determine Portfolio test working directory")
	}
	projectRoot, err := filepath.Abs(filepath.Join(workingDirectory, "..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal("could not resolve TradeCore project root")
	}
	settings, err := godotenv.Read(filepath.Join(projectRoot, ".env.portfolio"))
	if err != nil {
		t.Skip(".env.portfolio is unavailable; skipping local mTLS integration test")
	}
	caPath := filepath.Join(projectRoot, filepath.FromSlash(settings["PORTFOLIO_TLS_CLIENT_CA_FILE"]))
	clientCertPath := filepath.Join(projectRoot, "secrets", "trading-mtls", "portfolio-client.crt")
	clientKeyPath := filepath.Join(projectRoot, "secrets", "trading-mtls", "portfolio-client.key")
	serverCertPath := filepath.Join(projectRoot, "secrets", "portfolio-mtls", "portfolio-server.crt")
	serverKeyPath := filepath.Join(projectRoot, "secrets", "portfolio-mtls", "portfolio-server.key")
	for _, path := range []string{caPath, clientCertPath, clientKeyPath, serverCertPath, serverKeyPath} {
		if _, err := os.Stat(path); err != nil {
			t.Skip("Portfolio mTLS certificate files are unavailable; skipping local mTLS integration test")
		}
	}

	t.Setenv("PORTFOLIO_TLS_SERVER_CERT_FILE", serverCertPath)
	t.Setenv("PORTFOLIO_TLS_SERVER_KEY_FILE", serverKeyPath)
	t.Setenv("PORTFOLIO_TLS_CLIENT_CA_FILE", caPath)
	t.Setenv("PORTFOLIO_TLS_TRADING_CLIENT_DNS_NAME", settings["PORTFOLIO_TLS_TRADING_CLIENT_DNS_NAME"])
	serverTLS, tradingDNSName, err := config.LoadGRPCServerTLS()
	if err != nil {
		t.Fatalf("load configured Portfolio mTLS: %v", err)
	}
	clientCertificate, err := tls.LoadX509KeyPair(clientCertPath, clientKeyPath)
	if err != nil {
		t.Fatal("could not load the Trading client identity")
	}
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal("could not read the configured Portfolio trust CA")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("configured Portfolio trust CA contains no valid certificates")
	}

	server, _ := NewGRPCServer(tradingDNSName, grpc.Creds(credentials.NewTLS(serverTLS)))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for mTLS health check: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, err := grpc.NewClient(
		listener.Addr().String(),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{clientCertificate},
			RootCAs: roots, ServerName: "localhost",
		})),
	)
	if err != nil {
		t.Fatalf("create mTLS gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	response, err := grpc_health_v1.NewHealthClient(connection).Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: portfolioServiceName})
	if err != nil {
		t.Fatalf("authorized Trading mTLS health RPC failed: %v", err)
	}
	if response.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("health status = %s, want SERVING", response.GetStatus())
	}
}
