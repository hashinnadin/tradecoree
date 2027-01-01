package service

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	wallettesting "github.com/hashinnadin/TradeCore/services/wallet/infrastructure/testing"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/repository"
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
		// Keep immutable ledger rows in the dedicated test database.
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

	wallet, transactionID, err := svc.WithdrawFunds(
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
	var transaction model.WalletTransaction
	if err := db.First(&transaction, "id = ?", transactionID).Error; err != nil {
		t.Fatalf("withdrawal transaction ID was not persisted: %v", err)
	}
}

func TestWithdrawFundsInsufficientBalance(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Initial balance is ₹1,000.
	// Attempt to withdraw ₹1,500.
	_, _, err := svc.WithdrawFunds(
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
	_, originalTransactionID, err := svc.WithdrawFunds(userID, 20000, idempotencyKey)
	if err != nil {
		t.Fatalf("first withdrawal failed: %v", err)
	}

	// Retry the exact same request.
	_, retryTransactionID, err := svc.WithdrawFunds(userID, 20000, idempotencyKey)
	if err != nil {
		t.Fatalf("retry of the same withdrawal failed: %v", err)
	}
	if retryTransactionID != originalTransactionID {
		t.Fatalf("retry transaction ID = %s, want %s", retryTransactionID, originalTransactionID)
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

func TestReserveFundsIdempotency(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()
	idempotencyKey := "test-reserve-idempotency-" + uuid.NewString()

	// First reserve request
	_, err := svc.ReserveFunds(
		userID,
		orderID,
		30000,
		idempotencyKey,
	)
	if err != nil {
		t.Fatalf("first reserve failed: %v", err)
	}

	// Send the same request again
	_, err = svc.ReserveFunds(
		userID,
		orderID,
		30000,
		idempotencyKey,
	)
	if err != nil {
		t.Fatalf("second reserve failed: %v", err)
	}

	// Check wallet balance
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	if wallet.AvailableBalance != 70000 {
		t.Errorf(
			"expected available balance 70000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	if wallet.ReservedBalance != 30000 {
		t.Errorf(
			"expected reserved balance 30000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Check the number of reserve transactions
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionReserve,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count reserve transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 reserve transaction, got %d", count)
	}
}

func TestReleaseFundsSuccess(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()

	// Step 1: Reserve ₹300 first.
	reserveKey := "test-release-reserve-" + uuid.NewString()
	_, err := svc.ReserveFunds(
		userID,
		orderID,
		30000,
		reserveKey,
	)
	if err != nil {
		t.Fatalf("reserve funds failed: %v", err)
	}

	// Step 2: Release ₹300.
	releaseKey := "test-release-" + uuid.NewString()
	_, err = svc.ReleaseFunds(
		userID,
		orderID,
		30000,
		releaseKey,
	)
	if err != nil {
		t.Fatalf("release funds failed: %v", err)
	}

	// Step 3: Fetch the wallet from the database.
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 4: Check available balance.
	if wallet.AvailableBalance != 100000 {
		t.Errorf(
			"expected available balance 100000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 5: Check reserved balance.
	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 6: Check that one RELEASE transaction exists.
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionRelease,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count release transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 release transaction, got %d", count)
	}
}

func TestReleaseFundsPartial(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()

	// Step 1: Reserve ₹300
	reserveKey := "test-partial-reserve-" + uuid.NewString()

	_, err := svc.ReserveFunds(
		userID,
		orderID,
		30000,
		reserveKey,
	)
	if err != nil {
		t.Fatalf("reserve funds failed: %v", err)
	}

	// Step 2: Release only ₹100
	releaseKey := "test-partial-release-" + uuid.NewString()

	_, err = svc.ReleaseFunds(
		userID,
		orderID,
		10000,
		releaseKey,
	)
	if err != nil {
		t.Fatalf("partial release failed: %v", err)
	}

	// Step 3: Fetch wallet from database
	var wallet model.Wallet

	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 4: Check available balance
	if wallet.AvailableBalance != 80000 {
		t.Errorf(
			"expected available balance 80000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 5: Check reserved balance
	if wallet.ReservedBalance != 20000 {
		t.Errorf(
			"expected reserved balance 20000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 6: Check RELEASE transaction count
	var count int64

	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionRelease,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count release transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 release transaction, got %d", count)
	}
}

func TestReleaseFundsInsufficientAmount(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()

	// Step 1: Reserve ₹300
	reserveKey := "test-insufficient-release-reserve-" + uuid.NewString()

	_, err := svc.ReserveFunds(
		userID,
		orderID,
		30000,
		reserveKey,
	)
	if err != nil {
		t.Fatalf("reserve funds failed: %v", err)
	}

	// Step 2: Try to release ₹400
	releaseKey := "test-insufficient-release-" + uuid.NewString()

	_, err = svc.ReleaseFunds(
		userID,
		orderID,
		40000,
		releaseKey,
	)

	// Step 3: Release should fail
	if err == nil {
		t.Fatal("expected error when releasing more than reserved amount")
	}

	// Step 4: Fetch wallet from database
	var wallet model.Wallet

	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 5: Available balance should remain ₹700
	if wallet.AvailableBalance != 70000 {
		t.Errorf(
			"expected available balance 70000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 6: Reserved balance should remain ₹300
	if wallet.ReservedBalance != 30000 {
		t.Errorf(
			"expected reserved balance 30000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 7: No RELEASE transaction should be created
	var count int64

	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionRelease,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count release transactions: %v", err)
	}

	if count != 0 {
		t.Errorf("expected 0 release transactions, got %d", count)
	}
}

func TestReleaseFundsIdempotency(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	orderID := uuid.New()

	// Step 1: Reserve ₹300
	reserveKey := "test-release-idempotency-reserve-" + uuid.NewString()

	_, err := svc.ReserveFunds(
		userID,
		orderID,
		30000,
		reserveKey,
	)
	if err != nil {
		t.Fatalf("reserve funds failed: %v", err)
	}

	// Step 2: Create one release request for ₹100
	releaseKey := "test-release-idempotency-" + uuid.NewString()

	_, err = svc.ReleaseFunds(
		userID,
		orderID,
		10000,
		releaseKey,
	)
	if err != nil {
		t.Fatalf("first release failed: %v", err)
	}

	// Step 3: Retry the exact same request with the same key
	_, err = svc.ReleaseFunds(
		userID,
		orderID,
		10000,
		releaseKey,
	)
	if err != nil {
		t.Fatalf("second release retry failed: %v", err)
	}

	// Step 4: Fetch wallet
	var wallet model.Wallet

	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 5: Verify available balance is ₹800
	if wallet.AvailableBalance != 80000 {
		t.Errorf(
			"expected available balance 80000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 6: Verify reserved balance is ₹200
	if wallet.ReservedBalance != 20000 {
		t.Errorf(
			"expected reserved balance 20000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 7: Verify only one RELEASE transaction exists
	var count int64

	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionRelease,
			orderID,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count release transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 release transaction, got %d", count)
	}
}

func TestReleaseFundsWrongOrder(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Step 1: Create two different orders
	orderA := uuid.New()
	orderB := uuid.New()

	// Step 2: Reserve ₹300 for Order A
	reserveKey := "test-wrong-order-reserve-" + uuid.NewString()

	_, err := svc.ReserveFunds(
		userID,
		orderA,
		30000,
		reserveKey,
	)
	if err != nil {
		t.Fatalf("reserve funds failed: %v", err)
	}

	// Step 3: Try to release Order A's ₹300 using Order B
	releaseKey := "test-wrong-order-release-" + uuid.NewString()

	_, err = svc.ReleaseFunds(
		userID,
		orderB,
		30000,
		releaseKey,
	)

	// Step 4: Release should fail
	if err == nil {
		t.Fatal("expected error when releasing funds for the wrong order")
	}

	// Step 5: Fetch wallet from database
	var wallet model.Wallet

	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 6: Verify available balance remains ₹700
	if wallet.AvailableBalance != 70000 {
		t.Errorf(
			"expected available balance 70000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 7: Verify reserved balance remains ₹300
	if wallet.ReservedBalance != 30000 {
		t.Errorf(
			"expected reserved balance 30000 paise, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 8: Verify no RELEASE transaction was created for Order B
	var count int64

	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND order_id = ?",
			wallet.ID,
			model.TransactionRelease,
			orderB,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count release transactions: %v", err)
	}

	if count != 0 {
		t.Errorf(
			"expected 0 release transactions for Order B, got %d",
			count,
		)
	}
}

func TestAddFundsSuccess(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Step 1: Add ₹500 to the wallet
	idempotencyKey := "test-add-funds-" + uuid.NewString()

	_, transactionID, err := svc.AddFunds(
		userID,
		50000,
		idempotencyKey,
	)
	if err != nil {
		t.Fatalf("add funds failed: %v", err)
	}

	// Step 2: Fetch wallet from database
	var wallet model.Wallet

	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 3: Verify available balance is ₹1500
	if wallet.AvailableBalance != 150000 {
		t.Errorf(
			"expected available balance 150000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 4: Verify reserved balance remains ₹0
	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 5: Verify one DEPOSIT transaction exists
	var count int64

	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND idempotency_key = ?",
			wallet.ID,
			model.TransactionDeposit,
			idempotencyKey,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count deposit transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 deposit transaction, got %d", count)
	}
	var transaction model.WalletTransaction
	if err := db.First(&transaction, "id = ?", transactionID).Error; err != nil {
		t.Fatalf("deposit transaction ID was not persisted: %v", err)
	}
}

func TestAddFundsIdempotency(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Step 1: Use one idempotency key for both requests
	idempotencyKey := "test-add-funds-idempotency-" + uuid.NewString()

	// Step 2: First deposit of ₹500
	_, originalTransactionID, err := svc.AddFunds(userID, 50000, idempotencyKey)
	if err != nil {
		t.Fatalf("first add funds failed: %v", err)
	}

	// Step 3: Retry the same request with the same key
	_, retryTransactionID, err := svc.AddFunds(userID, 50000, idempotencyKey)
	if err != nil {
		t.Fatalf("second add funds retry failed: %v", err)
	}
	if retryTransactionID != originalTransactionID {
		t.Fatalf("retry transaction ID = %s, want %s", retryTransactionID, originalTransactionID)
	}

	// Step 4: Fetch wallet
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 5: Balance should be ₹1500, not ₹2000
	if wallet.AvailableBalance != 150000 {
		t.Errorf(
			"expected available balance 150000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 6: Only one DEPOSIT transaction should exist
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND idempotency_key = ?",
			wallet.ID,
			model.TransactionDeposit,
			idempotencyKey,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count deposit transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 deposit transaction, got %d", count)
	}
}

func TestAddFundsInvalidAmount(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	invalidAmounts := []int64{0, -50000}

	for _, amount := range invalidAmounts {
		idempotencyKey := "test-add-funds-invalid-" + uuid.NewString()

		_, _, err := svc.AddFunds(userID, amount, idempotencyKey)
		if err == nil {
			t.Errorf("expected error for invalid amount %d", amount)
		}
	}

	// Check wallet balance remains ₹1000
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

	// No DEPOSIT transaction should be created
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ?",
			wallet.ID,
			model.TransactionDeposit,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count deposit transactions: %v", err)
	}

	if count != 0 {
		t.Errorf("expected 0 deposit transactions, got %d", count)
	}
}

func TestAddFundsWrongIdempotencyKey(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	// Step 1: First request adds ₹500
	idempotencyKey := "test-add-funds-wrong-key-" + uuid.NewString()

	_, _, err := svc.AddFunds(userID, 50000, idempotencyKey)
	if err != nil {
		t.Fatalf("first add funds failed: %v", err)
	}

	// Step 2: Same key, but a different amount: ₹700
	_, _, err = svc.AddFunds(userID, 70000, idempotencyKey)

	// Step 3: The second request must be rejected
	if err == nil {
		t.Fatal("expected error for the same idempotency key with a different amount")
	}

	// Step 4: Fetch wallet
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).
		First(&wallet).Error; err != nil {
		t.Fatalf("failed to fetch wallet: %v", err)
	}

	// Step 5: Balance must remain ₹1500
	if wallet.AvailableBalance != 150000 {
		t.Errorf(
			"expected available balance 150000 paise, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 6: Only one DEPOSIT transaction should exist
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where(
			"wallet_id = ? AND type = ? AND idempotency_key = ?",
			wallet.ID,
			model.TransactionDeposit,
			idempotencyKey,
		).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count deposit transactions: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 deposit transaction, got %d", count)
	}
}

func TestCreateWalletSuccess(t *testing.T) {
	svc, db, _ := setupWalletTest(t)

	// Step 1: Create a new user ID
	userID := uuid.New()

	// Step 2: Create wallet for the new user
	wallet, err := svc.CreateWallet(userID)
	if err != nil {
		t.Fatalf("create wallet failed: %v", err)
	}

	// Step 3: Verify wallet is returned
	if wallet == nil {
		t.Fatal("expected wallet, got nil")
	}

	// Step 4: Verify user ID
	if wallet.UserID != userID {
		t.Errorf(
			"expected user ID %s, got %s",
			userID,
			wallet.UserID,
		)
	}

	// Step 5: Verify initial available balance is ₹0
	if wallet.AvailableBalance != 0 {
		t.Errorf(
			"expected available balance 0, got %d",
			wallet.AvailableBalance,
		)
	}

	// Step 6: Verify initial reserved balance is ₹0
	if wallet.ReservedBalance != 0 {
		t.Errorf(
			"expected reserved balance 0, got %d",
			wallet.ReservedBalance,
		)
	}

	// Step 7: Verify currency is INR
	if wallet.Currency != "INR" {
		t.Errorf(
			"expected currency INR, got %s",
			wallet.Currency,
		)
	}

	// Step 8: Verify wallet exists in database
	var count int64

	if err := db.Model(&model.Wallet{}).
		Where("user_id = ?", userID).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count wallets: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 wallet, got %d", count)
	}

	// Step 9: Clean up the wallet created by this test
	if err := db.Where("user_id = ?", userID).
		Delete(&model.Wallet{}).Error; err != nil {
		t.Errorf("failed to clean up test wallet: %v", err)
	}
}

func TestGetOrCreateWallet_ExistingWallet(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	wallet1, err := svc.walletRepository.GetOrCreateWallet(userID)
	if err != nil {
		t.Fatalf("GetOrCreateWallet failed: %v", err)
	}

	wallet2, err := svc.walletRepository.GetOrCreateWallet(userID)
	if err != nil {
		t.Fatalf("GetOrCreateWallet second call failed: %v", err)
	}

	if wallet1.ID != wallet2.ID {
		t.Fatal("expected the same wallet to be returned")
	}

	var count int64
	if err := db.Model(&model.Wallet{}).
		Where("user_id = ?", userID).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count wallets: %v", err)
	}

	if count != 1 {
		t.Fatalf("expected 1 wallet, got %d", count)
	}
}

func TestGetOrCreateWallet_CreatesWallet(t *testing.T) {
	svc, db, _ := setupWalletTest(t)

	userID := uuid.New()

	wallet, err := svc.walletRepository.GetOrCreateWallet(userID)
	if err != nil {
		t.Fatalf("GetOrCreateWallet failed: %v", err)
	}

	if wallet.UserID != userID {
		t.Fatal("wallet user ID does not match")
	}

	if wallet.Currency != "INR" {
		t.Fatalf("expected INR, got %s", wallet.Currency)
	}

	if wallet.AvailableBalance != 0 {
		t.Fatalf("expected available balance 0, got %d", wallet.AvailableBalance)
	}

	if wallet.ReservedBalance != 0 {
		t.Fatalf("expected reserved balance 0, got %d", wallet.ReservedBalance)
	}

	if err := db.Unscoped().Where("user_id = ?", userID).
		Delete(&model.Wallet{}).Error; err != nil {
		t.Fatalf("failed to clean up test wallet: %v", err)
	}
}

func TestGetOrCreateWallet_Concurrent(t *testing.T) {
	svc, db, _ := setupWalletTest(t)

	userID := uuid.New()

	const goroutines = 10

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	walletIDs := make(chan uuid.UUID, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			wallet, err := svc.walletRepository.GetOrCreateWallet(userID)
			if err != nil {
				errs <- err
				return
			}

			walletIDs <- wallet.ID
		}()
	}

	wg.Wait()
	close(errs)
	close(walletIDs)

	for err := range errs {
		t.Errorf("GetOrCreateWallet failed: %v", err)
	}

	var expectedID uuid.UUID
	for id := range walletIDs {
		if expectedID == uuid.Nil {
			expectedID = id
			continue
		}

		if id != expectedID {
			t.Errorf("expected same wallet ID, got different IDs: %s and %s", expectedID, id)
		}
	}

	var count int64
	if err := db.Model(&model.Wallet{}).
		Where("user_id = ?", userID).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count wallets: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 wallet, got %d", count)
	}

	if err := db.Unscoped().Where("user_id = ?", userID).
		Delete(&model.Wallet{}).Error; err != nil {
		t.Errorf("failed to clean up test wallet: %v", err)
	}
}

func TestGetBalance(t *testing.T) {
	svc, db, userID := setupWalletTest(t)

	wallet, err := svc.GetBalance(userID)
	if err != nil {
		t.Fatalf("GetBalance failed: %v", err)
	}

	if wallet == nil {
		t.Fatal("expected wallet, got nil")
	}

	if wallet.UserID != userID {
		t.Errorf("expected user ID %s, got %s", userID, wallet.UserID)
	}

	if wallet.Currency != "INR" {
		t.Errorf("expected currency INR, got %s", wallet.Currency)
	}

	if wallet.AvailableBalance != 100000 {
		t.Errorf("expected available balance 100000, got %d", wallet.AvailableBalance)
	}

	if wallet.ReservedBalance != 0 {
		t.Errorf("expected reserved balance 0, got %d", wallet.ReservedBalance)
	}

	_ = db // db is returned by the setup helper.
}

func TestGetBalance_InvalidUserID(t *testing.T) {
	svc, _, _ := setupWalletTest(t)

	_, err := svc.GetBalance(uuid.Nil)
	if err == nil {
		t.Fatal("expected error for invalid user ID, got nil")
	}
}

func TestReserveFundsConcurrentSameIdempotencyKey(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	idempotencyKey := "test-concurrent-reserve-" + uuid.NewString()

	const requests = 12
	start := make(chan struct{})
	errs := make(chan error, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.ReserveFunds(userID, orderID, 15000, idempotencyKey)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("identical concurrent reservation failed: %v", err)
		}
	}

	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("fetch wallet: %v", err)
	}
	if wallet.AvailableBalance != 85000 || wallet.ReservedBalance != 15000 {
		t.Fatalf("wallet balances = (%d available, %d reserved), want (85000, 15000)", wallet.AvailableBalance, wallet.ReservedBalance)
	}
	var count int64
	if err := db.Model(&model.WalletTransaction{}).
		Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
		Count(&count).Error; err != nil {
		t.Fatalf("count reservation transactions: %v", err)
	}
	if count != 1 {
		t.Fatalf("reservation transaction count = %d, want 1", count)
	}
}

func TestIdempotencyKeyIsScopedToWallet(t *testing.T) {
	svc, db, firstUserID := setupWalletTest(t)
	secondWallet := model.Wallet{UserID: uuid.New(), Currency: "INR", AvailableBalance: 100000}
	if err := db.Create(&secondWallet).Error; err != nil {
		t.Fatalf("create second wallet: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Where("id = ?", secondWallet.ID).Delete(&model.Wallet{}).Error
	})

	key := "same-key-different-wallets-" + uuid.NewString()
	if _, _, err := svc.AddFunds(firstUserID, 1000, key); err != nil {
		t.Fatalf("deposit to first wallet: %v", err)
	}
	if _, _, err := svc.AddFunds(secondWallet.UserID, 2000, key); err != nil {
		t.Fatalf("same idempotency key on second wallet: %v", err)
	}

	var count int64
	if err := db.Model(&model.WalletTransaction{}).Where("idempotency_key = ?", key).Count(&count).Error; err != nil {
		t.Fatalf("count idempotency rows: %v", err)
	}
	if count != 2 {
		t.Fatalf("transactions for shared key = %d, want 2", count)
	}
}

func TestFailedReserveRollsBackWalletUpdate(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	// The DB column is varchar(100). This makes transaction insertion fail
	// after the balance update, exercising rollback of the whole DB transaction.
	key := strings.Repeat("x", 101)
	_, err := svc.ReserveFunds(userID, uuid.New(), 10000, key)
	if err == nil {
		t.Fatal("expected overlong idempotency key to fail")
	}

	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("fetch wallet: %v", err)
	}
	if wallet.AvailableBalance != 100000 || wallet.ReservedBalance != 0 {
		t.Fatalf("failed reserve partially changed balances: available=%d reserved=%d", wallet.AvailableBalance, wallet.ReservedBalance)
	}
	var count int64
	if err := db.Model(&model.WalletTransaction{}).Where("wallet_id = ? AND type = ?", wallet.ID, model.TransactionReserve).Count(&count).Error; err != nil {
		t.Fatalf("count reserve transactions: %v", err)
	}
	if count != 0 {
		t.Fatalf("failed reserve created %d transaction rows, want 0", count)
	}
}

func TestSettleFundsSuccess(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 30000, "settle-reserve-"+uuid.NewString()); err != nil {
		t.Fatalf("reserve funds: %v", err)
	}
	wallet, transactionID, err := svc.SettleFunds(userID, orderID, 30000, "settle-"+uuid.NewString())
	if err != nil {
		t.Fatalf("settle funds: %v", err)
	}
	if wallet.AvailableBalance != 70000 || wallet.ReservedBalance != 0 {
		t.Fatalf("settled balances = (%d available, %d reserved), want (70000, 0)", wallet.AvailableBalance, wallet.ReservedBalance)
	}
	var tx model.WalletTransaction
	if err := db.First(&tx, "id = ?", transactionID).Error; err != nil {
		t.Fatalf("settlement ledger entry not found: %v", err)
	}
	if tx.Type != model.TransactionSettle || tx.OrderID == nil || *tx.OrderID != orderID || tx.Amount != 30000 {
		t.Fatalf("incorrect settlement ledger entry: %+v", tx)
	}
}

func TestSettleFundsDuplicateSameKeyIsIdempotent(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 30000, "settle-duplicate-reserve-"+uuid.NewString()); err != nil {
		t.Fatalf("reserve funds: %v", err)
	}
	key := "settle-duplicate-" + uuid.NewString()
	_, firstID, err := svc.SettleFunds(userID, orderID, 30000, key)
	if err != nil {
		t.Fatalf("first settlement: %v", err)
	}
	wallet, retryID, err := svc.SettleFunds(userID, orderID, 30000, key)
	if err != nil {
		t.Fatalf("idempotent settlement retry: %v", err)
	}
	if firstID != retryID || wallet.ReservedBalance != 0 {
		t.Fatalf("retry changed result: IDs %s / %s; reserved=%d", firstID, retryID, wallet.ReservedBalance)
	}
	var count int64
	if err := db.Model(&model.WalletTransaction{}).Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, orderID, model.TransactionSettle).Count(&count).Error; err != nil {
		t.Fatalf("count settlement rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("settlement rows = %d, want 1", count)
	}
}

func TestSettleFundsRejectsSecondSettlementWithDifferentKey(t *testing.T) {
	svc, _, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 30000, "settle-second-reserve-"+uuid.NewString()); err != nil {
		t.Fatalf("reserve funds: %v", err)
	}
	if _, _, err := svc.SettleFunds(userID, orderID, 20000, "settle-first-"+uuid.NewString()); err != nil {
		t.Fatalf("first settlement: %v", err)
	}
	if _, _, err := svc.SettleFunds(userID, orderID, 10000, "settle-second-"+uuid.NewString()); !errors.Is(err, model.ErrDuplicateSettlement) {
		t.Fatalf("second settlement error = %v, want duplicate settlement", err)
	}
}

func TestSettleFundsInsufficientReservedBalance(t *testing.T) {
	svc, _, userID := setupWalletTest(t)
	if _, _, err := svc.SettleFunds(userID, uuid.New(), 100, "settle-unreserved-"+uuid.NewString()); !errors.Is(err, model.ErrInsufficientReservedFunds) {
		t.Fatalf("settlement error = %v, want insufficient reserved funds", err)
	}
}

func TestReserveSameOrderWithDifferentKeysRejected(t *testing.T) {
	svc, _, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 10000, "reserve-order-a-"+uuid.NewString()); err != nil {
		t.Fatalf("first reservation: %v", err)
	}
	if _, err := svc.ReserveFunds(userID, orderID, 10000, "reserve-order-b-"+uuid.NewString()); !errors.Is(err, model.ErrDuplicateOrderReservation) {
		t.Fatalf("second reservation error = %v, want duplicate reservation", err)
	}
}

func TestConcurrentReservationsForSameOrderDifferentKeys(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	const requests = 8
	start := make(chan struct{})
	results := make(chan error, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.ReserveFunds(userID, orderID, 10000, "reserve-race-"+uuid.NewString())
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, model.ErrDuplicateOrderReservation) {
			t.Errorf("unexpected reservation result: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful reservations = %d, want 1", successes)
	}
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("fetch wallet: %v", err)
	}
	if wallet.AvailableBalance != 90000 || wallet.ReservedBalance != 10000 {
		t.Fatalf("balances after duplicate race = (%d, %d), want (90000, 10000)", wallet.AvailableBalance, wallet.ReservedBalance)
	}
}

func TestSettleFundsRollsBackWhenLedgerInsertFails(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 10000, "settle-rollback-reserve-"+uuid.NewString()); err != nil {
		t.Fatalf("reserve funds: %v", err)
	}
	_, _, err := svc.SettleFunds(userID, orderID, 10000, strings.Repeat("x", 101))
	if err == nil {
		t.Fatal("expected overlong idempotency key to fail ledger insertion")
	}
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("fetch wallet: %v", err)
	}
	if wallet.AvailableBalance != 90000 || wallet.ReservedBalance != 10000 {
		t.Fatalf("failed settlement changed balances: (%d, %d)", wallet.AvailableBalance, wallet.ReservedBalance)
	}
	var count int64
	if err := db.Model(&model.WalletTransaction{}).Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, orderID, model.TransactionSettle).Count(&count).Error; err != nil {
		t.Fatalf("count settlement rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("failed settlement created %d ledger rows", count)
	}
}

func TestReleaseAndSettlementSerializeOnWalletRow(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	orderID := uuid.New()
	if _, err := svc.ReserveFunds(userID, orderID, 30000, "release-settle-reserve-"+uuid.NewString()); err != nil {
		t.Fatalf("reserve funds: %v", err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, err := svc.ReleaseFunds(userID, orderID, 10000, "release-race-"+uuid.NewString())
		results <- err
	}()
	go func() {
		defer wg.Done()
		<-start
		_, _, err := svc.SettleFunds(userID, orderID, 20000, "settle-race-"+uuid.NewString())
		results <- err
	}()
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("release/settlement operation failed: %v", err)
		}
	}
	var wallet model.Wallet
	if err := db.Where("user_id = ?", userID).First(&wallet).Error; err != nil {
		t.Fatalf("fetch wallet: %v", err)
	}
	if wallet.AvailableBalance != 80000 || wallet.ReservedBalance != 0 {
		t.Fatalf("final balances = (%d, %d), want (80000, 0)", wallet.AvailableBalance, wallet.ReservedBalance)
	}
}

func TestWalletTransactionHistoryIsImmutable(t *testing.T) {
	svc, db, userID := setupWalletTest(t)
	wallet, transactionID, err := svc.AddFunds(userID, 100, "immutable-ledger-"+uuid.NewString())
	if err != nil {
		t.Fatalf("create transaction: %v", err)
	}
	if err := db.Model(&model.WalletTransaction{}).Where("id = ?", transactionID).Update("amount", 200).Error; err == nil {
		t.Fatal("expected transaction update to be rejected")
	}
	var transaction model.WalletTransaction
	if err := db.First(&transaction, "id = ?", transactionID).Error; err != nil {
		t.Fatalf("read immutable transaction: %v", err)
	}
	if transaction.Amount != 100 || wallet.AvailableBalance != 100100 {
		t.Fatalf("ledger or wallet changed unexpectedly: transaction amount=%d, balance=%d", transaction.Amount, wallet.AvailableBalance)
	}
}
