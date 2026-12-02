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

const walletServicePrefix = "/wallet.v1.WalletService/"

// InternalCallerAuthorizationUnaryInterceptor gives the API Gateway its
// existing Wallet API access and limits Trading to the reservation lifecycle
// RPCs needed by the order worker.
func InternalCallerAuthorizationUnaryInterceptor(gatewayDNSName, tradingDNSName string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		clientDNSNames, err := authenticatedClientDNSNames(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case containsDNSIdentity(clientDNSNames, gatewayDNSName):
			return handler(ctx, request)
		case containsDNSIdentity(clientDNSNames, tradingDNSName):
			if info.FullMethod == walletServicePrefix+"ReserveFunds" || info.FullMethod == walletServicePrefix+"ReleaseFunds" {
				return handler(ctx, request)
			}
			return nil, status.Error(codes.PermissionDenied, "Trading client is not authorized for this Wallet method")
		default:
			return nil, status.Error(codes.PermissionDenied, "internal client identity is not authorized")
		}
	}
}

func authenticatedClientDNSNames(ctx context.Context) ([]string, error) {
	remote, ok := peer.FromContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}
	var tlsInfo credentials.TLSInfo
	switch authInfo := remote.AuthInfo.(type) {
	case credentials.TLSInfo:
		tlsInfo = authInfo
	case *credentials.TLSInfo:
		if authInfo == nil {
			return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
		}
		tlsInfo = *authInfo
	default:
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}
	if len(tlsInfo.State.PeerCertificates) == 0 {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}
	names := tlsInfo.State.PeerCertificates[0].DNSNames
	if len(names) == 0 {
		return nil, status.Error(codes.Unauthenticated, "client certificate has no DNS identity")
	}
	return names, nil
}

func containsDNSIdentity(names []string, expected string) bool {
	if expected == "" {
		return false
	}
	for _, name := range names {
		if strings.EqualFold(name, expected) {
			return true
		}
	}
	return false
}
