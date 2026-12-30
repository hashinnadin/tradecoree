package handler

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/usecase"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/adapter"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/repository"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/service"
	wallettesting "github.com/hashinnadin/TradeCore/services/wallet/internal/testing"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func TestToGRPCError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "invalid amount", err: usecase.ErrInvalidAmount, code: codes.InvalidArgument},
		{name: "missing idempotency key", err: usecase.ErrIdempotencyKeyRequired, code: codes.InvalidArgument},
		{name: "reused idempotency key", err: usecase.ErrIdempotencyKeyConflict, code: codes.AlreadyExists},
		{name: "insufficient available balance", err: usecase.ErrInsufficientBalance, code: codes.FailedPrecondition},
		{name: "insufficient reserved balance", err: usecase.ErrInsufficientReservedFunds, code: codes.FailedPrecondition},
		{name: "wallet not found", err: usecase.ErrWalletNotFound, code: codes.NotFound},
		{name: "balance overflow", err: usecase.ErrBalanceOverflow, code: codes.OutOfRange},
		{name: "unknown error", err: errUnknownWalletFailure{}, code: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := status.Code(toGRPCError(tt.err))
			if got != tt.code {
				t.Errorf("toGRPCError() code = %s, want %s", got, tt.code)
			}
		})
	}
}

type errUnknownWalletFailure struct{}

func (errUnknownWalletFailure) Error() string { return "database unavailable" }

func setupWalletHandlerTest(t *testing.T) (*WalletHandler, *gorm.DB, uuid.UUID) {
	t.Helper()
	db, err := wallettesting.ConnectTestDatabase()
	if err != nil {
		t.Fatalf("connect wallet test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get SQL database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if os.Getenv("WALLET_TEST_DB_NAME") != "tradecore_wallet_test" {
		t.Fatal("unsafe test database configuration")
	}
	userID := uuid.New()
	wallet := &model.Wallet{UserID: userID, Currency: "INR", AvailableBalance: 100000}
	if err := db.Create(wallet).Error; err != nil {
		t.Fatalf("create test wallet: %v", err)
	}
	t.Cleanup(func() {
		// Keep immutable ledger rows in the dedicated test database.
		_ = db.Where("id = ?", wallet.ID).Delete(&model.Wallet{}).Error
	})
	walletService := service.NewWalletService(db, repository.NewWalletRepository(db), repository.NewTransactionRepository(db))
	walletPort := adapter.NewWalletServiceAdapter(walletService)
	return NewWalletHandler(usecase.NewWalletUseCase(walletPort)), db, userID
}

func walletContextForUser(userID uuid.UUID) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", userID.String()))
}

func TestUserIDFromContextRequiresSingleValidIdentity(t *testing.T) {
	want := uuid.New()
	tests := []struct {
		name string
		ctx  context.Context
		want uuid.UUID
	}{
		{name: "valid propagated identity", ctx: walletContextForUser(want), want: want},
		{name: "missing identity", ctx: metadata.NewIncomingContext(context.Background(), metadata.MD{})},
		{name: "malformed identity", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", "not-a-uuid"))},
		{name: "nil identity", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", uuid.Nil.String()))},
		{name: "ambiguous identity", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", want.String(), "user-id", uuid.NewString()))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := userIDFromContext(tt.ctx)
			if tt.want == uuid.Nil {
				if err == nil {
					t.Fatalf("expected invalid identity error, got %s", got)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("identity = %s, error = %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestWalletHandlerUsesPropagatedUserIdentity(t *testing.T) {
	handler, db, userID := setupWalletHandlerTest(t)
	otherWallet := model.Wallet{UserID: uuid.New(), Currency: "INR", AvailableBalance: 4321}
	if err := db.Create(&otherWallet).Error; err != nil {
		t.Fatalf("create second wallet: %v", err)
	}
	response, err := handler.GetBalance(walletContextForUser(otherWallet.UserID), &walletv1.GetBalanceRequest{})
	if err != nil {
		t.Fatalf("GetBalance with propagated identity: %v", err)
	}
	if response.GetWalletId() != otherWallet.ID.String() || response.GetAvailableBalance() != "43.21" {
		t.Fatalf("wallet response = (%s, %s), want (%s, 43.21)", response.GetWalletId(), response.GetAvailableBalance(), otherWallet.ID)
	}
	if response.GetWalletId() == userID.String() {
		t.Fatal("response exposed an unrelated wallet")
	}
}

func TestAddFundsReturnsTransactionID(t *testing.T) {
	handler, db, userID := setupWalletHandlerTest(t)
	response, err := handler.AddFunds(walletContextForUser(userID), &walletv1.AddFundsRequest{
		Amount: "12.34", IdempotencyKey: "grpc-deposit-" + uuid.NewString(),
	})
	if err != nil {
		t.Fatalf("AddFunds returned error: %v", err)
	}
	if response.GetTransactionId() == "" {
		t.Fatal("AddFunds returned an empty transaction ID")
	}
	var transaction model.WalletTransaction
	if err := db.First(&transaction, "id = ?", response.GetTransactionId()).Error; err != nil {
		t.Fatalf("response transaction ID not found in database: %v", err)
	}
}

func TestWithdrawFundsReturnsTransactionID(t *testing.T) {
	handler, db, userID := setupWalletHandlerTest(t)
	response, err := handler.WithdrawFunds(walletContextForUser(userID), &walletv1.WithdrawFundsRequest{
		Amount: "12.34", IdempotencyKey: "grpc-withdraw-" + uuid.NewString(),
	})
	if err != nil {
		t.Fatalf("WithdrawFunds returned error: %v", err)
	}
	if response.GetTransactionId() == "" {
		t.Fatal("WithdrawFunds returned an empty transaction ID")
	}
	var transaction model.WalletTransaction
	if err := db.First(&transaction, "id = ?", response.GetTransactionId()).Error; err != nil {
		t.Fatalf("response transaction ID not found in database: %v", err)
	}
}
