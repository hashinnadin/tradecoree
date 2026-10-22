package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

type WalletHandler struct {
	walletv1.UnimplementedWalletServiceServer
	walletService *service.WalletService
}

func NewWalletHandler(walletService *service.WalletService) *WalletHandler {
	return &WalletHandler{
		walletService: walletService,
	}
}

// userIDFromContext retrieves the authenticated user ID from gRPC metadata.
// The API Gateway must validate the JWT and forward this identity.
// The Wallet Service must only trust metadata from authenticated internal callers.
func userIDFromContext(ctx context.Context) (uuid.UUID, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return uuid.Nil, status.Error(codes.Unauthenticated, "missing authentication metadata")
	}

	values := md.Get("user-id")
	if len(values) == 0 || values[0] == "" {
		return uuid.Nil, status.Error(codes.Unauthenticated, "missing user identity")
	}

	userID, err := uuid.Parse(values[0])
	if err != nil {
		return uuid.Nil, status.Error(codes.Unauthenticated, "invalid user identity")
	}

	return userID, nil
}

func toGRPCError(err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, model.ErrInsufficientBalance) ||
		err.Error() == "insufficient available balance" {
		return status.Error(codes.FailedPrecondition, "insufficient available balance")
	}

	if errors.Is(err, model.ErrWalletNotFound) ||
		errors.Is(err, gorm.ErrRecordNotFound) {
		return status.Error(codes.NotFound, "wallet not found")
	}

	return status.Error(codes.Internal, "wallet operation failed")
}
func (h *WalletHandler) CreateWallet(
	ctx context.Context,
	req *walletv1.CreateWalletRequest,
) (*walletv1.CreateWalletResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	wallet, err := h.walletService.CreateWallet(userID)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.CreateWalletResponse{
		WalletId:         wallet.ID.String(),
		Currency:         wallet.Currency,
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) GetBalance(
	ctx context.Context,
	req *walletv1.GetBalanceRequest,
) (*walletv1.GetBalanceResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	wallet, err := h.walletService.GetBalance(userID)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.GetBalanceResponse{
		WalletId:         wallet.ID.String(),
		Currency:         wallet.Currency,
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) AddFunds(
	ctx context.Context,
	req *walletv1.AddFundsRequest,
) (*walletv1.AddFundsResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid amount")
	}

	wallet, err := h.walletService.AddFunds(
		userID,
		amount,
		req.GetIdempotencyKey(),
	)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.AddFundsResponse{
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) WithdrawFunds(
	ctx context.Context,
	req *walletv1.WithdrawFundsRequest,
) (*walletv1.WithdrawFundsResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid amount")
	}

	wallet, err := h.walletService.WithdrawFunds(
		userID,
		amount,
		req.GetIdempotencyKey(),
	)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.WithdrawFundsResponse{
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) GetTransactionHistory(
	ctx context.Context,
	req *walletv1.GetTransactionHistoryRequest,
) (*walletv1.GetTransactionHistoryResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	transactions, err := h.walletService.GetTransactionHistory(
		userID,
		int(req.GetLimit()),
		int(req.GetOffset()),
	)
	if err != nil {
		return nil, toGRPCError(err)
	}

	response := &walletv1.GetTransactionHistoryResponse{}

	for _, tx := range transactions {
		response.Transactions = append(response.Transactions, &walletv1.WalletTransaction{
			TransactionId:   tx.ID.String(),
			TransactionType: string(tx.Type),
			Amount:          formatPaise(tx.Amount),
			Status:          string(tx.Status),
			CreatedAt:       tx.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}

	return response, nil
}

func (h *WalletHandler) ReserveFunds(
	ctx context.Context,
	req *walletv1.ReserveFundsRequest,
) (*walletv1.ReserveFundsResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	orderID, err := uuid.Parse(req.GetOrderId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid order ID")
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid amount")
	}

	wallet, err := h.walletService.ReserveFunds(
		userID,
		orderID,
		amount,
		req.GetIdempotencyKey(),
	)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.ReserveFundsResponse{
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) ReleaseFunds(
	ctx context.Context,
	req *walletv1.ReleaseFundsRequest,
) (*walletv1.ReleaseFundsResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	orderID, err := uuid.Parse(req.GetOrderId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid order ID")
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid amount")
	}

	wallet, err := h.walletService.ReleaseFunds(
		userID,
		orderID,
		amount,
		req.GetIdempotencyKey(),
	)
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.ReleaseFundsResponse{
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

// Amounts are transmitted as decimal INR strings and stored as integer paise.
func parsePaise(value string) (int64, error) {
	return parseINRToPaise(value)
}

func formatPaise(amount int64) string {
	rupees := amount / 100
	paise := amount % 100
	return fmt.Sprintf("%d.%02d", rupees, paise)
}
