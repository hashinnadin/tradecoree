package handler

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func TestTradingMTLSAuthorization(t *testing.T) {
	fixtures := createTradingMTLSFixtures(t)
	userID := uuid.New()
	fake := &mtlsOrderOperations{order: mtlsTestOrder(userID)}

	serverTLS, address, stopServer := startTradingMTLSServer(t, fixtures, fake)
	defer stopServer()

	tests := []struct {
		name       string
		clientCert tls.Certificate
		plaintext  bool
		wantOK     bool
	}{
		{name: "valid Gateway certificate", clientCert: fixtures.gatewayCert, wantOK: true},
		{name: "missing client certificate"},
		{name: "untrusted certificate", clientCert: fixtures.untrustedCert},
		{name: "wrong client identity", clientCert: fixtures.otherTrustedCert},
		{name: "plaintext connection rejection", plaintext: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake.called = ""
			transportCredentials := credentials.TransportCredentials(insecure.NewCredentials())
			if !test.plaintext {
				clientTLS := &tls.Config{
					MinVersion: tls.VersionTLS12, RootCAs: serverTLS.RootCAs,
					ServerName: "trading-service",
				}
				if test.clientCert.Certificate != nil {
					clientTLS.Certificates = []tls.Certificate{test.clientCert}
				}
				transportCredentials = credentials.NewTLS(clientTLS)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			connection, err := grpc.DialContext(ctx, address,
				grpc.WithTransportCredentials(transportCredentials), grpc.WithBlock())
			if err == nil {
				defer connection.Close()
				callCtx := metadata.AppendToOutgoingContext(ctx, "user-id", userID.String())
				_, err = tradingv1.NewTradingServiceClient(connection).GetOrder(callCtx, &tradingv1.GetOrderRequest{
					OrderId: fake.order.ID.String(),
				})
			}

			if test.wantOK {
				if err != nil {
					t.Fatalf("authorized Gateway call failed: %v", err)
				}
				if fake.called != "get" || fake.userID != userID {
					t.Fatalf("authenticated RPC did not reach expected user-scoped service call: called=%q user=%s", fake.called, fake.userID)
				}
				return
			}
			if err == nil {
				t.Fatal("unauthorized connection unexpectedly completed an RPC")
			}
			if fake.called != "" {
				t.Fatalf("unauthorized RPC reached order service: %q", fake.called)
			}
		})
	}
}

type tradingMTLSFixtures struct {
	dir              string
	caCert           *x509.Certificate
	caKey            *ecdsa.PrivateKey
	serverCert       tls.Certificate
	gatewayCert      tls.Certificate
	otherTrustedCert tls.Certificate
	untrustedCert    tls.Certificate
	untrustedCACert  *x509.Certificate
	untrustedCAKey   *ecdsa.PrivateKey
	serverCertFile   string
	serverKeyFile    string
	clientCAFile     string
}

func createTradingMTLSFixtures(t *testing.T) tradingMTLSFixtures {
	t.Helper()
	dir := t.TempDir()
	caCert, caKey := createTradingMTLSCA(t, dir, "trusted-ca", 1)
	serverCert := createTradingMTLSIdentity(t, dir, "trading", "trading-service", caCert, caKey, x509.ExtKeyUsageServerAuth)
	gatewayCert := createTradingMTLSIdentity(t, dir, "gateway", "api-gateway", caCert, caKey, x509.ExtKeyUsageClientAuth)
	otherTrustedCert := createTradingMTLSIdentity(t, dir, "other", "other-service", caCert, caKey, x509.ExtKeyUsageClientAuth)
	untrustedCACert, untrustedCAKey := createTradingMTLSCA(t, dir, "untrusted-ca", 10)
	untrustedCert := createTradingMTLSIdentity(t, dir, "untrusted-client", "api-gateway", untrustedCACert, untrustedCAKey, x509.ExtKeyUsageClientAuth)

	return tradingMTLSFixtures{
		dir: dir, caCert: caCert, caKey: caKey, serverCert: serverCert,
		gatewayCert: gatewayCert, otherTrustedCert: otherTrustedCert, untrustedCert: untrustedCert,
		untrustedCACert: untrustedCACert, untrustedCAKey: untrustedCAKey,
		serverCertFile: filepath.Join(dir, "trading.crt"), serverKeyFile: filepath.Join(dir, "trading.key"),
		clientCAFile: filepath.Join(dir, "trusted-ca.crt"),
	}
}

func startTradingMTLSServer(
	t *testing.T,
	fixtures tradingMTLSFixtures,
	fake *mtlsOrderOperations,
) (*tls.Config, string, func()) {
	t.Helper()
	t.Setenv("TRADING_TLS_SERVER_CERT_FILE", fixtures.serverCertFile)
	t.Setenv("TRADING_TLS_SERVER_KEY_FILE", fixtures.serverKeyFile)
	t.Setenv("TRADING_TLS_CLIENT_CA_FILE", fixtures.clientCAFile)
	t.Setenv("TRADING_TLS_CLIENT_DNS_NAME", "api-gateway")
	serverTLS, gatewayDNSName, err := config.LoadGRPCServerTLS()
	if err != nil {
		t.Fatalf("load Trading gRPC TLS config: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(serverTLS)),
		grpc.UnaryInterceptor(GatewayAuthorizationUnaryInterceptor(gatewayDNSName)),
	)
	tradingv1.RegisterTradingServiceServer(grpcServer, NewTradingGRPCServer(fake))
	go func() { _ = grpcServer.Serve(listener) }()
	stop := func() {
		grpcServer.Stop()
		_ = listener.Close()
	}
	t.Cleanup(stop)
	return &tls.Config{RootCAs: testRootPool(t, fixtures.caCert), ServerName: "trading-service"}, listener.Addr().String(), stop
}

type mtlsOrderOperations struct {
	order  *domain.Order
	called string
	userID uuid.UUID
}

func (f *mtlsOrderOperations) CreateOrder(_ context.Context, request usecase.CreateOrderRequest) (*domain.Order, error) {
	f.called, f.userID = "create", request.UserID
	return f.order, nil
}

func (f *mtlsOrderOperations) GetOrder(_ context.Context, userID, _ uuid.UUID) (*domain.Order, error) {
	f.called, f.userID = "get", userID
	return f.order, nil
}

func (f *mtlsOrderOperations) GetOrderHistory(_ context.Context, userID uuid.UUID, _ usecase.GetOrderHistoryRequest) ([]domain.Order, error) {
	f.called, f.userID = "history", userID
	return nil, nil
}

func (f *mtlsOrderOperations) ModifyOrder(_ context.Context, userID, _ uuid.UUID, _ int64, _ usecase.ModifyOrderRequest) (*domain.Order, error) {
	f.called, f.userID = "modify", userID
	return f.order, nil
}

func (f *mtlsOrderOperations) CancelOrder(_ context.Context, userID, _ uuid.UUID) (*domain.Order, error) {
	f.called, f.userID = "cancel", userID
	return f.order, nil
}

func mtlsTestOrder(userID uuid.UUID) *domain.Order {
	return &domain.Order{
		ID: uuid.New(), UserID: userID, Symbol: "TEST", Side: domain.OrderSideBuy,
		Type: domain.OrderTypeMarket, Status: domain.OrderStatusPending, Quantity: 1, Version: 1,
	}
}

func testRootPool(t *testing.T, certificate *x509.Certificate) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(certificate)
	return pool
}

func createTradingMTLSCA(t *testing.T, dir, name string, serial int64) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	writeTradingMTLSPem(t, filepath.Join(dir, name+".crt"), "CERTIFICATE", der)
	return certificate, key
}

func createTradingMTLSIdentity(
	t *testing.T,
	dir, filename, dnsName string,
	ca *x509.Certificate,
	caKey *ecdsa.PrivateKey,
	usage x509.ExtKeyUsage,
) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(int64(len(filename) + 30)),
		Subject:      pkix.Name{CommonName: dnsName}, DNSNames: []string{dnsName},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(dir, filename+".crt")
	keyFile := filepath.Join(dir, filename+".key")
	writeTradingMTLSPem(t, certFile, "CERTIFICATE", der)
	writeTradingMTLSPem(t, keyFile, "EC PRIVATE KEY", keyDER)
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}

func writeTradingMTLSPem(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}
