package service

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/repository"
	wallettesting "github.com/hashinnadin/TradeCore/services/wallet/internal/testing"
	"gorm.io/gorm"
)

func setupWalletTest(t *testing.T) (*WalletService, *gorm.DB, uuid.UUID) {
	t.Helper()

	db, err := wallettesting.ConnectTestDatabase()
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}

	// Never allow this test to run against a production database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get SQL database: %v", err)
	}

	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if os.Getenv("WALLET_TEST_DB_NAME") != "tradecore_wallet_test" {
		t.Fatal("unsafe test database configuration")
	}

	userID := uuid.New()

	wallet := &model.Wallet{
		UserID:           userID,
		Currency:         "INR",
		AvailableBalance: 100000, // ₹1,000.00
		ReservedBalance:  0,
	}

	if err := db.Create(wallet).Error; err != nil {
		t.Fatalf("create test wallet: %v", err)
	}

	t.Cleanup(func() {
		// Delete only records belonging to this test's unique wallet.
		_ = db.Where("wallet_id = ?", wallet.ID).
			Delete(&model.WalletTransaction{}).Error
		_ = db.Where("id = ?", wallet.ID).
			Delete(&model.Wallet{}).Error
	})

	walletRepo := repository.NewWalletRepository(db)
	transactionRepo := repository.NewTransactionRepository(db)
	svc := NewWalletService(db, walletRepo, transactionRepo)

	return svc, db, userID
}

func TestWalletTestDatabaseConnection(t *testing.T) {
	_, db, _ := setupWalletTest(t)

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get SQL database: %v", err)
	}

	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping test database: %v", err)
	}
}

func TestWithdrawFundsSuccess(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Withdraw ₹200 from the initial ₹1,000 balance.
	amount := int64(20000)

	wallet, err := svc.WithdrawFunds(
		userID,
		amount,
		"test-withdraw-success-"+uuid.NewString(),
	)
	if err != nil {
		t.Fatalf("expected successful withdrawal, got error: %v", err)
	}

	// Available balance should be ₹800.
	if wallet.AvailableBalance != 80000 {
		t.Errorf(
			"expected available balance 80000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Reserved balance should remain unchanged.
	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// Verify the transaction was recorded.
	var count int64
	err = db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND amount = ?",
			wallet.ID,
			model.TransactionWithdraw,
			amount,
		).
		Count(&count).Error

	if err != nil {
		t.Fatalf("failed to count withdrawal transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 withdrawal transaction, got %d", count)
	}
}

func TestWithdrawFundsInsufficientBalance(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Initial balance is ₹1,000.
	// Attempt to withdraw ₹1,500.
	_, err := svc.WithdrawFunds(
		userID,
		150000,
		"test-withdraw-insufficient-"+uuid.NewString(),
	)

	if err == nil {
		t.Fatal("expected insufficient balance error, got nil")
	}

	// Verify the wallet balance remains unchanged.
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	if wallet.AvailableBalance != 100000 {
		t.Errorf(
			"expected available balance 100000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// A failed withdrawal must not create a completed transaction.
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ?",
			wallet.ID,
			model.TransactionWithdraw,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count withdrawal transactions: %v", err)
	}

	if count != 0 {
		t.Errorf("expected 0 withdrawal transactions, got %d", count)
	}
}

func TestWithdrawFundsIdempotency(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Use the same idempotency key for both requests.
	idempotencyKey := "test-withdraw-idempotency-" + uuid.NewString()

	// First withdrawal: ₹200.
	_, err := svc.WithdrawFunds(userID, 20000, idempotencyKey)
	if err != nil {
		t.Fatalf("first withdrawal failed: %v", err)
	}

	// Retry the exact same request.
	_, err = svc.WithdrawFunds(userID, 20000, idempotencyKey)
	if err != nil {
		t.Fatalf("retry of the same withdrawal failed: %v", err)
	}

	// Verify the balance was reduced only once.
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Initial ₹1,000 - ₹200 = ₹800.
	if wallet.AvailableBalance != 80000 {
		t.Errorf(
			"expected available balance 80000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Verify only one withdrawal transaction exists.
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND idempotency_key = ?",
			wallet.ID,
			model.TransactionWithdraw,
			idempotencyKey,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count withdrawal transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 withdrawal transaction, got %d", count)
	}
}

func TestReserveFundsSuccess(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()
	amount := int64(30000) // ₹300

	wallet, err := svc.ReserveFunds(
		userID,
		orderID,
		amount,
		"test-reserve-success-"+uuid.NewString(),
	)
	if err != nil {
		t.Fatalf("expected successful reservation, got error: %v", err)
	}

	// ₹1,000 - ₹300 = ₹700.
	if wallet.AvailableBalance != 70000 {
		t.Errorf(
			"expected available balance 70000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// ₹0 + ₹300 = ₹300.
	if wallet.ReservedBalance != 30000 {
		t.Errorf(
			"expected reserved balance 30000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Verify that one reservation transaction was recorded.
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionReserve,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count reservation transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 reservation transaction, got %d", count)
	}
}

func TestReserveFundsInsufficientBalance(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()

	// Initial balance is ₹1,000.
	// Attempt to reserve ₹1,500.
	_, err := svc.ReserveFunds(
		userID,
		orderID,
		150000,
		"test-reserve-insufficient-"+uuid.NewString(),
	)

	if err == nil {
		t.Fatal("expected insufficient balance error, got nil")
	}

	// Verify that the balance remains unchanged.
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	if wallet.AvailableBalance != 100000 {
		t.Errorf(
			"expected available balance 100000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// Verify that no reservation transaction was created.
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionReserve,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count reservation transactions: %v", err)
	}

	if count != 0 {
		t.Errorf("expected 0 reservation transactions, got %d", count)
	}
}
