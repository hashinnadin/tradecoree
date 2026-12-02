package handler

import (
	"context"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func TradingAuthorizationUnaryInterceptor(expectedTradingDNSName string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if expectedTradingDNSName == "" {
			return nil, status.Error(codes.Internal, "Portfolio gRPC Trading identity is not configured")
		}
		remote, ok := peer.FromContext(ctx)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "authenticated Trading client is required")
		}
		tlsInfo, ok := remote.AuthInfo.(credentials.TLSInfo)
		if !ok || len(tlsInfo.State.PeerCertificates) == 0 || len(tlsInfo.State.VerifiedChains) == 0 {
			return nil, status.Error(codes.Unauthenticated, "authenticated Trading client is required")
		}
		for _, name := range tlsInfo.State.PeerCertificates[0].DNSNames {
			if strings.EqualFold(name, expectedTradingDNSName) {
				return next(ctx, request)
			}
		}
		return nil, status.Error(codes.PermissionDenied, "gRPC caller is not the authorized Trading service")
	}
}
