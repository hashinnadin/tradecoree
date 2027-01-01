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

func TestInternalCallerAuthorizationUnaryInterceptor(t *testing.T) {
	interceptor := InternalCallerAuthorizationUnaryInterceptor("api-gateway", "trading-service")
	tests := []struct {
		name       string
		identity   string
		method     string
		wantStatus codes.Code
	}{
		{name: "gateway can call existing method", identity: "api-gateway", method: walletServicePrefix + "AddFunds", wantStatus: codes.OK},
		{name: "trading can reserve", identity: "trading-service", method: walletServicePrefix + "ReserveFunds", wantStatus: codes.OK},
		{name: "trading can release", identity: "trading-service", method: walletServicePrefix + "ReleaseFunds", wantStatus: codes.OK},
		{name: "trading cannot deposit", identity: "trading-service", method: walletServicePrefix + "AddFunds", wantStatus: codes.PermissionDenied},
		{name: "unknown identity denied", identity: "other-service", method: walletServicePrefix + "ReserveFunds", wantStatus: codes.PermissionDenied},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: credentials.TLSInfo{
				State: tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{test.identity}}}},
			}})
			called := false
			_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: test.method}, func(context.Context, interface{}) (interface{}, error) {
				called = true
				return nil, nil
			})
			if status.Code(err) != test.wantStatus {
				t.Fatalf("interceptor status = %s, want %s (err %v)", status.Code(err), test.wantStatus, err)
			}
			if called != (test.wantStatus == codes.OK) {
				t.Fatalf("handler called = %t, want %t", called, test.wantStatus == codes.OK)
			}
		})
	}
}

func TestInternalCallerAuthorizationRequiresTLSIdentity(t *testing.T) {
	interceptor := InternalCallerAuthorizationUnaryInterceptor("api-gateway", "trading-service")
	_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: walletServicePrefix + "ReserveFunds"}, func(context.Context, interface{}) (interface{}, error) {
		t.Fatal("handler must not run without a TLS peer")
		return nil, nil
	})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("interceptor status = %s, want Unauthenticated", status.Code(err))
	}
}
