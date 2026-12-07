package handler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestPortfolioGRPCHealthCheck(t *testing.T) {
	certificate := &x509.Certificate{DNSNames: []string{"trading-service"}}
	creds := testTLSCredentials{authInfo: credentials.TLSInfo{State: tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{certificate},
		VerifiedChains:   [][]*x509.Certificate{{certificate}},
	}}}
	server, _ := NewGRPCServer("trading-service", grpc.Creds(creds))
	listener := bufconn.Listen(1024 * 1024)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(
		"passthrough:///portfolio-test",
		grpc.WithTransportCredentials(creds),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
	)
	if err != nil {
		t.Fatalf("create gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	response, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: portfolioServiceName})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if response.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("health status = %s, want SERVING", response.GetStatus())
	}
}

type testTLSCredentials struct {
	authInfo credentials.TLSInfo
}

func (c testTLSCredentials) ClientHandshake(_ context.Context, _ string, conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return conn, c.authInfo, nil
}

func (c testTLSCredentials) ServerHandshake(conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return conn, c.authInfo, nil
}

func (c testTLSCredentials) Info() credentials.ProtocolInfo {
	return credentials.ProtocolInfo{SecurityProtocol: "tls"}
}

func (c testTLSCredentials) Clone() credentials.TransportCredentials { return c }

func (testTLSCredentials) OverrideServerName(string) error { return nil }

func TestTradingAuthorizationUnaryInterceptor(t *testing.T) {
	interceptor := TradingAuthorizationUnaryInterceptor("trading-service")
	verifiedTradingCertificate := &x509.Certificate{DNSNames: []string{"trading-service"}}
	verifiedOtherCertificate := &x509.Certificate{DNSNames: []string{"api-gateway"}}

	tests := []struct {
		name        string
		certificate *x509.Certificate
		verified    bool
		wantCode    codes.Code
	}{
		{name: "authorized Trading identity", certificate: verifiedTradingCertificate, verified: true, wantCode: codes.OK},
		{name: "wrong identity", certificate: verifiedOtherCertificate, verified: true, wantCode: codes.PermissionDenied},
		{name: "unverified certificate", certificate: verifiedTradingCertificate, wantCode: codes.Unauthenticated},
		{name: "missing certificate", wantCode: codes.Unauthenticated},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			if test.certificate != nil {
				state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{test.certificate}}
				if test.verified {
					state.VerifiedChains = [][]*x509.Certificate{{test.certificate}}
				}
				ctx = peer.NewContext(ctx, &peer.Peer{AuthInfo: credentials.TLSInfo{State: state}})
			}

			called := false
			_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/grpc.health.v1.Health/Check"}, func(context.Context, any) (any, error) {
				called = true
				return nil, nil
			})
			if got := status.Code(err); got != test.wantCode {
				t.Fatalf("status code = %s, want %s (error=%v)", got, test.wantCode, err)
			}
			if called != (test.wantCode == codes.OK) {
				t.Fatalf("handler called = %t, want %t", called, test.wantCode == codes.OK)
			}
		})
	}
}

func TestAuthenticatedUserIDRequiresOneValidMetadataValue(t *testing.T) {
	want := uuid.New()
	tests := []struct {
		name string
		ctx  context.Context
		ok   bool
	}{
		{name: "valid", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", want.String())), ok: true},
		{name: "missing", ctx: context.Background()},
		{name: "invalid UUID", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", "invalid"))},
		{name: "ambiguous", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", want.String(), "user-id", uuid.NewString()))},
		{name: "nil UUID", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", uuid.Nil.String()))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := authenticatedUserID(test.ctx)
			if test.ok {
				if err != nil || got != want {
					t.Fatalf("user=%s err=%v want=%s", got, err, want)
				}
			} else if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("error=%v, want UNAUTHENTICATED", err)
			}
		})
	}
}
