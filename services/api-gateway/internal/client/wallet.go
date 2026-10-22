package client

import (
	"fmt"

	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func NewWalletClient() (walletv1.WalletServiceClient, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(
		"localhost:50052",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to wallet service: %w", err)
	}

	return walletv1.NewWalletServiceClient(conn), conn, nil
}
