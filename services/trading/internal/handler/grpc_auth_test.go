package handler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func TestGatewayAuthorizationUnaryInterceptor(t *testing.T) {
	fixtures := createTradingMTLSFixtures(t)
	parseLeaf := func(certificate tls.Certificate) *x509.Certificate {
		t.Helper()
		leaf, err := x509.ParseCertificate(certificate.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return leaf
	}

	called := false
	next := func(context.Context, any) (any, error) {
		called = true
		return "ok", nil
	}
	interceptor := GatewayAuthorizationUnaryInterceptor("api-gateway")
	info := &grpc.UnaryServerInfo{FullMethod: "/trading.v1.TradingService/GetOrder"}

	if _, err := interceptor(context.Background(), nil, info, next); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing TLS peer error = %v, want Unauthenticated", err)
	}
	if called {
		t.Fatal("handler ran without an authenticated TLS peer")
	}

	for _, test := range []struct {
		name        string
		certificate tls.Certificate
		want        codes.Code
	}{
		{name: "configured Gateway", certificate: fixtures.gatewayCert, want: codes.OK},
		{name: "wrong service identity", certificate: fixtures.otherTrustedCert, want: codes.PermissionDenied},
	} {
		t.Run(test.name, func(t *testing.T) {
			leaf := parseLeaf(test.certificate)
			ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: credentials.TLSInfo{
				State: tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{leaf},
					VerifiedChains:   [][]*x509.Certificate{{leaf}},
				},
			}})
			called = false
			_, err := interceptor(ctx, nil, info, next)
			if got := status.Code(err); got != test.want {
				t.Fatalf("interceptor error code = %s, want %s (error %v)", got, test.want, err)
			}
			if called != (test.want == codes.OK) {
				t.Fatalf("next handler called = %t, want %t", called, test.want == codes.OK)
			}
		})
	}
}
