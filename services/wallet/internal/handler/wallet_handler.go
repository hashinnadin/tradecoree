package handler

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/usecase"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type WalletHandler struct {
	walletv1.UnimplementedWalletServiceServer
	walletUseCase *usecase.WalletUseCase
}

func NewWalletHandler(walletUseCase *usecase.WalletUseCase) *WalletHandler {
	return &WalletHandler{
		walletUseCase: walletUseCase,
	}
}

// userIDFromContext retrieves the authenticated user ID from gRPC metadata.
func userIDFromContext(ctx context.Context) (uuid.UUID, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return uuid.Nil, status.Error(
			codes.Unauthenticated,
			"missing authentication metadata",
		)
	}

	values := md.Get("user-id")
	if len(values) != 1 || values[0] == "" {
		return uuid.Nil, status.Error(
			codes.Unauthenticated,
			"missing user identity",
		)
	}

	userID, err := uuid.Parse(values[0])
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, status.Error(
			codes.Unauthenticated,
			"invalid user identity",
		)
	}

	return userID, nil
}

// toGRPCError converts service errors into appropriate gRPC status errors.
func toGRPCError(err error) error {
	if err == nil {
		return nil
	}

	log.Printf("Wallet service error: %v", err)

	switch {
	case errors.Is(err, usecase.ErrUserIDRequired),
		errors.Is(err, usecase.ErrInvalidWalletOrOrderID),
		errors.Is(err, usecase.ErrInvalidAmount),
		errors.Is(err, usecase.ErrInvalidReleaseAmount),
		errors.Is(err, usecase.ErrIdempotencyKeyRequired):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, usecase.ErrIdempotencyKeyConflict):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, usecase.ErrDuplicateOrderReservation),
		errors.Is(err, usecase.ErrDuplicateSettlement):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, usecase.ErrInsufficientBalance),
		errors.Is(err, usecase.ErrInsufficientReservedFunds),
		errors.Is(err, usecase.ErrReleaseExceedsReservation),
		errors.Is(err, usecase.ErrReleasedExceedsReservation):
		return status.Error(
			codes.FailedPrecondition,
			err.Error(),
		)
	case errors.Is(err, usecase.ErrWalletNotFound):
		return status.Error(
			codes.NotFound,
			"wallet not found",
		)
	case errors.Is(err, usecase.ErrBalanceOverflow),
		errors.Is(err, usecase.ErrReservedBalanceOverflow):
		return status.Error(codes.OutOfRange, err.Error())
	}

	// Unknown service error.
	return status.Error(
		codes.Internal,
		"wallet operation failed",
	)
}

func (h *WalletHandler) CreateWallet(
	ctx context.Context,
	req *walletv1.CreateWalletRequest,
) (*walletv1.CreateWalletResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	wallet, err := h.walletUseCase.CreateWallet(ctx, userID)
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

	wallet, err := h.walletUseCase.GetBalance(ctx, usecase.GetBalanceRequest{UserID: userID})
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
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid amount",
		)
	}

	result, err := h.walletUseCase.AddFunds(ctx, usecase.AddFundsRequest{
		UserID: userID, AmountPaise: amount, IdempotencyKey: req.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.AddFundsResponse{
		TransactionId:    result.TransactionID.String(),
		AvailableBalance: formatPaise(result.Wallet.AvailableBalance),
		ReservedBalance:  formatPaise(result.Wallet.ReservedBalance),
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
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid amount",
		)
	}

	result, err := h.walletUseCase.WithdrawFunds(ctx, usecase.WithdrawFundsRequest{
		UserID: userID, AmountPaise: amount, IdempotencyKey: req.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.WithdrawFundsResponse{
		TransactionId:    result.TransactionID.String(),
		AvailableBalance: formatPaise(result.Wallet.AvailableBalance),
		ReservedBalance:  formatPaise(result.Wallet.ReservedBalance),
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

	transactions, err := h.walletUseCase.GetTransactionHistory(ctx, usecase.GetTransactionHistoryRequest{
		UserID: userID, Limit: int(req.GetLimit()), Offset: int(req.GetOffset()),
	})
	if err != nil {
		return nil, toGRPCError(err)
	}

	response := &walletv1.GetTransactionHistoryResponse{}

	for _, tx := range transactions {
		response.Transactions = append(
			response.Transactions,
			&walletv1.WalletTransaction{
				TransactionId:   tx.ID.String(),
				TransactionType: tx.Type,
				Amount:          formatPaise(tx.AmountPaise),
				Status:          tx.Status,
				CreatedAt:       tx.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			},
		)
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
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid order ID",
		)
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid amount",
		)
	}

	wallet, err := h.walletUseCase.ReserveFunds(ctx, usecase.ReserveFundsRequest{
		UserID: userID, OrderID: orderID, AmountPaise: amount, IdempotencyKey: req.GetIdempotencyKey(),
	})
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
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid order ID",
		)
	}

	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(
			codes.InvalidArgument,
			"invalid amount",
		)
	}

	wallet, err := h.walletUseCase.ReleaseFunds(ctx, usecase.ReleaseFundsRequest{
		UserID: userID, OrderID: orderID, AmountPaise: amount, IdempotencyKey: req.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, toGRPCError(err)
	}

	return &walletv1.ReleaseFundsResponse{
		AvailableBalance: formatPaise(wallet.AvailableBalance),
		ReservedBalance:  formatPaise(wallet.ReservedBalance),
	}, nil
}

func (h *WalletHandler) SettleFunds(
	ctx context.Context,
	req *walletv1.SettleFundsRequest,
) (*walletv1.SettleFundsResponse, error) {
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := uuid.Parse(req.GetOrderId())
	if err != nil || orderID == uuid.Nil {
		return nil, status.Error(codes.InvalidArgument, "invalid order ID")
	}
	amount, err := parsePaise(req.GetAmount())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid amount")
	}
	result, err := h.walletUseCase.SettleFunds(ctx, usecase.SettleFundsRequest{
		UserID: userID, OrderID: orderID, AmountPaise: amount, IdempotencyKey: req.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, toGRPCError(err)
	}
	return &walletv1.SettleFundsResponse{
		TransactionId:    result.TransactionID.String(),
		AvailableBalance: formatPaise(result.Wallet.AvailableBalance),
		ReservedBalance:  formatPaise(result.Wallet.ReservedBalance),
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
