package handler

import (
	"context"
	"crypto/x509"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// GatewayAuthorizationUnaryInterceptor permits RPCs only from a verified TLS
// client certificate carrying the configured exact Gateway DNS SAN.
func GatewayAuthorizationUnaryInterceptor(expectedGatewayDNSName string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if expectedGatewayDNSName == "" {
			return nil, status.Error(codes.Internal, "Trading gRPC caller identity is not configured")
		}

		remote, ok := peer.FromContext(ctx)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "authenticated Gateway client is required")
		}
		tlsInfo, ok := remote.AuthInfo.(credentials.TLSInfo)
		if !ok || len(tlsInfo.State.PeerCertificates) == 0 || len(tlsInfo.State.VerifiedChains) == 0 {
			return nil, status.Error(codes.Unauthenticated, "authenticated Gateway client is required")
		}
		if !hasExactDNSName(tlsInfo.State.PeerCertificates[0], expectedGatewayDNSName) {
			return nil, status.Error(codes.PermissionDenied, "gRPC caller is not an authorized Trading client")
		}
		return next(ctx, req)
	}
}

func hasExactDNSName(certificate *x509.Certificate, expected string) bool {
	for _, name := range certificate.DNSNames {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}
