package client

import (
	"fmt"

	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func NewAuthClient() (authv1.AuthServiceClient, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(
		"localhost:50051",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to auth service: %w", err)
	}

	return authv1.NewAuthServiceClient(conn), conn, nil
}
