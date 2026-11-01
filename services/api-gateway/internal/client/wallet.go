package client

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func NewWalletClient() (walletv1.WalletServiceClient, *grpc.ClientConn, error) {
	address := os.Getenv("WALLET_SERVICE_ADDR")
	if address == "" {
		address = "localhost:50052"
	}

	certPath := os.Getenv("WALLET_TLS_CERT_FILE")
	keyPath := os.Getenv("WALLET_TLS_KEY_FILE")
	caPath := os.Getenv("WALLET_TLS_CA_FILE")
	if certPath == "" || keyPath == "" || caPath == "" {
		return nil, nil, fmt.Errorf("wallet gRPC TLS certificate, key, and CA are required")
	}

	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("load wallet gRPC client certificate: %w", err)
	}

	caBytes, err := os.ReadFile(caPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read wallet gRPC server CA: %w", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caBytes) {
		return nil, nil, fmt.Errorf("wallet gRPC CA file contains no valid certificates")
	}

	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		RootCAs:      roots,
	}

	conn, err := grpc.NewClient(
		address,
		grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to wallet service: %w", err)
	}

	return walletv1.NewWalletServiceClient(conn), conn, nil
}
