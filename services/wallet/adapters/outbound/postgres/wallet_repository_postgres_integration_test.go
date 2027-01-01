package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/port/out"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
	wallettesting "github.com/hashinnadin/TradeCore/services/wallet/infrastructure/testing"
	"gorm.io/gorm"
)

const walletPostgresTestDBName = "tradecore_wallet_test"

func TestWalletRepositoryPostgresFinancialWorkflows(t *testing.T) {
	if configured := os.Getenv("WALLET_TEST_DB_NAME"); configured != "" && configured != walletPostgresTestDBName {
		t.Fatalf("refusing Wallet integration tests against database %q", configured)
	}
	db, err := wallettesting.ConnectTestDatabase()
	if err != nil {
		t.Fatal("connect to the dedicated Wallet test database")
	}
	if os.Getenv("WALLET_TEST_DB_NAME") != walletPostgresTestDBName {
		t.Fatal("Wallet test database safety check did not resolve to the required database")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get Wallet test SQL connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	repository := NewWalletRepository(db)
	// Fixtures use random user IDs. Ledger-backed wallets are left in the
	// disposable database because the production schema makes ledger rows
	// append-only and does not cascade-delete them.
	t.Run("CreateWallet persists default INR balances", func(t *testing.T) {
		userID := uuid.New()
		wallet, err := repository.CreateWallet(context.Background(), userID)
		if err != nil {
			t.Fatalf("CreateWallet: %v", err)
		}
		if wallet.ID == uuid.Nil || wallet.UserID != userID || wallet.Currency != "INR" ||
			wallet.AvailableBalance != 0 || wallet.ReservedBalance != 0 {
			t.Fatalf("created wallet = %#v, want default zero-balance INR wallet", wallet)
		}
		assertAdapterWalletCount(t, db, userID, 1)
		assertAdapterWallet(t, db, wallet.ID, 0, 0)
	})

	t.Run("GetBalance returns existing balances and remains consistent", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 12345)
		if err := db.Model(&WalletRecord{}).Where("id = ?", wallet.ID).
			Update("reserved_balance", 6789).Error; err != nil {
			t.Fatalf("seed reserved balance: %v", err)
		}

		for call := 0; call < 2; call++ {
			got, err := repository.GetBalance(context.Background(), wallet.UserID)
			if err != nil {
				t.Fatalf("GetBalance call %d: %v", call+1, err)
			}
			if got.ID != wallet.ID || got.AvailableBalance != 12345 || got.ReservedBalance != 6789 {
				t.Fatalf("GetBalance call %d = %#v, want wallet %s with balances 12345/6789", call+1, got, wallet.ID)
			}
		}
		assertAdapterWalletCount(t, db, wallet.UserID, 1)
	})

	t.Run("GetBalance creates a missing wallet", func(t *testing.T) {
		userID := uuid.New()
		got, err := repository.GetBalance(context.Background(), userID)
		if err != nil {
			t.Fatalf("GetBalance for new user: %v", err)
		}
		if got.ID == uuid.Nil || got.UserID != userID || got.Currency != "INR" ||
			got.AvailableBalance != 0 || got.ReservedBalance != 0 {
			t.Fatalf("new wallet = %#v, want zero-balance INR wallet for user %s", got, userID)
		}
		assertAdapterWalletCount(t, db, userID, 1)

		repeated, err := repository.GetBalance(context.Background(), userID)
		if err != nil {
			t.Fatalf("repeated GetBalance: %v", err)
		}
		if repeated.ID != got.ID || repeated.AvailableBalance != got.AvailableBalance ||
			repeated.ReservedBalance != got.ReservedBalance {
			t.Fatalf("repeated GetBalance = %#v, first result = %#v", repeated, got)
		}
		assertAdapterWalletCount(t, db, userID, 1)
	})

	t.Run("concurrent first GetBalance calls create one wallet", func(t *testing.T) {
		userID := uuid.New()
		const workers = 8
		var wait sync.WaitGroup
		results := make(chan domain.Wallet, workers)
		errorsOut := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				wallet, err := repository.GetBalance(context.Background(), userID)
				if err != nil {
					errorsOut <- err
					return
				}
				results <- wallet
			}()
		}
		wait.Wait()
		close(results)
		close(errorsOut)
		for err := range errorsOut {
			t.Errorf("concurrent GetBalance: %v", err)
		}
		var walletID uuid.UUID
		count := 0
		for wallet := range results {
			if count == 0 {
				walletID = wallet.ID
			} else if wallet.ID != walletID {
				t.Errorf("concurrent GetBalance returned wallet IDs %s and %s", walletID, wallet.ID)
			}
			if wallet.UserID != userID || wallet.AvailableBalance != 0 || wallet.ReservedBalance != 0 {
				t.Errorf("concurrent GetBalance returned unexpected wallet: %#v", wallet)
			}
			count++
		}
		if count != workers {
			t.Fatalf("successful GetBalance responses = %d, want %d", count, workers)
		}
		assertAdapterWalletCount(t, db, userID, 1)
	})

	t.Run("GetTransactionHistory filters orders and paginates", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 0)
		otherWallet := createAdapterTestWallet(t, db, repository, 0)
		baseTime := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)

		// Seed timestamps explicitly so ordering assertions do not depend on
		// statement timing or the database timestamp resolution.
		records := make([]WalletTransactionRecord, 0, 108)
		for i := 0; i < 105; i++ {
			records = append(records, WalletTransactionRecord{
				ID: uuid.New(), WalletID: wallet.ID, Type: domain.TransactionDeposit,
				Amount: int64(i + 1), Status: domain.TransactionCompleted,
				IdempotencyKey: "history-main-" + uuid.NewString(), CreatedAt: baseTime.Add(time.Duration(i) * time.Minute),
			})
		}
		for i := 0; i < 3; i++ {
			records = append(records, WalletTransactionRecord{
				ID: uuid.New(), WalletID: otherWallet.ID, Type: domain.TransactionDeposit,
				Amount: int64(1000 + i), Status: domain.TransactionCompleted,
				IdempotencyKey: "history-other-" + uuid.NewString(), CreatedAt: baseTime.Add(time.Duration(200+i) * time.Minute),
			})
		}
		if err := db.Create(&records).Error; err != nil {
			t.Fatalf("seed wallet transaction history: %v", err)
		}

		defaultPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID})
		if err != nil {
			t.Fatalf("default history: %v", err)
		}
		assertHistoryAmounts(t, defaultPage, wallet.ID, 105, 86)

		zeroLimitPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID, Limit: 0})
		if err != nil || len(zeroLimitPage) != 20 {
			t.Fatalf("zero-limit history count = %d, err = %v; want 20", len(zeroLimitPage), err)
		}
		negativeLimitPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID, Limit: -4})
		if err != nil || len(negativeLimitPage) != 20 {
			t.Fatalf("negative-limit history count = %d, err = %v; want 20", len(negativeLimitPage), err)
		}

		maximumPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID, Limit: 200})
		if err != nil {
			t.Fatalf("maximum history: %v", err)
		}
		assertHistoryAmounts(t, maximumPage, wallet.ID, 105, 6)

		offsetPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID, Limit: 10, Offset: 5})
		if err != nil {
			t.Fatalf("offset history: %v", err)
		}
		assertHistoryAmounts(t, offsetPage, wallet.ID, 100, 91)

		negativeOffsetPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID, Limit: 10, Offset: -5})
		if err != nil {
			t.Fatalf("negative-offset history: %v", err)
		}
		assertHistoryAmounts(t, negativeOffsetPage, wallet.ID, 105, 96)

		otherPage, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: otherWallet.UserID, Limit: 10})
		if err != nil {
			t.Fatalf("other wallet history: %v", err)
		}
		if len(otherPage) != 3 {
			t.Fatalf("other wallet history count = %d, want 3", len(otherPage))
		}
		for _, transaction := range otherPage {
			if transaction.WalletID != otherWallet.ID {
				t.Errorf("history leaked transaction from wallet %s into wallet %s", transaction.WalletID, otherWallet.ID)
			}
		}
	})

	t.Run("GetTransactionHistory returns empty history for wallet without transactions", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 0)
		transactions, err := repository.GetTransactionHistory(context.Background(), out.TransactionHistoryQuery{UserID: wallet.UserID})
		if err != nil {
			t.Fatalf("empty history: %v", err)
		}
		if len(transactions) != 0 {
			t.Fatalf("empty history returned %d transactions, want 0", len(transactions))
		}
	})

	t.Run("deposit success duplicate and conflicting idempotency", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 1000)
		operation := out.FundsOperation{UserID: wallet.UserID, AmountPaise: 5000, IdempotencyKey: "deposit-" + uuid.NewString()}
		first, err := repository.AddFunds(context.Background(), operation)
		if err != nil {
			t.Fatalf("first deposit: %v", err)
		}
		retry, err := repository.AddFunds(context.Background(), operation)
		if err != nil || retry.TransactionID != first.TransactionID {
			t.Fatalf("duplicate deposit result = %#v, err = %v", retry, err)
		}
		conflict := operation
		conflict.AmountPaise++
		if _, err := repository.AddFunds(context.Background(), conflict); !errors.Is(err, domain.ErrIdempotencyKeyConflict) {
			t.Fatalf("conflicting deposit error = %v", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 6000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionDeposit, 1)
	})

	t.Run("deposit rolls back balance when ledger insert fails", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 2000)
		operation := out.FundsOperation{UserID: wallet.UserID, AmountPaise: 700, IdempotencyKey: strings.Repeat("x", 101)}
		if _, err := repository.AddFunds(context.Background(), operation); err == nil {
			t.Fatal("expected the oversized ledger idempotency key to fail")
		}
		assertAdapterWallet(t, db, wallet.ID, 2000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionDeposit, 0)
	})

	t.Run("same deposit idempotency key is independent across wallets", func(t *testing.T) {
		firstWallet := createAdapterTestWallet(t, db, repository, 1000)
		secondWallet := createAdapterTestWallet(t, db, repository, 2000)
		key := "cross-wallet-deposit-" + uuid.NewString()

		first, err := repository.AddFunds(context.Background(), out.FundsOperation{
			UserID: firstWallet.UserID, AmountPaise: 300, IdempotencyKey: key,
		})
		if err != nil {
			t.Fatalf("deposit to first wallet: %v", err)
		}
		second, err := repository.AddFunds(context.Background(), out.FundsOperation{
			UserID: secondWallet.UserID, AmountPaise: 700, IdempotencyKey: key,
		})
		if err != nil {
			t.Fatalf("same idempotency key on second wallet: %v", err)
		}
		if first.TransactionID == second.TransactionID {
			t.Fatalf("different wallets returned the same transaction ID %s", first.TransactionID)
		}
		assertAdapterWallet(t, db, firstWallet.ID, 1300, 0)
		assertAdapterWallet(t, db, secondWallet.ID, 2700, 0)
		assertLedgerCount(t, db, firstWallet.ID, domain.TransactionDeposit, 1)
		assertLedgerCount(t, db, secondWallet.ID, domain.TransactionDeposit, 1)
	})

	t.Run("ledger transaction update is rejected and original values remain", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 1000)
		result, err := repository.AddFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, AmountPaise: 250, IdempotencyKey: "immutable-deposit-" + uuid.NewString(),
		})
		if err != nil {
			t.Fatalf("create ledger transaction: %v", err)
		}

		update := db.Model(&WalletTransactionRecord{}).
			Where("id = ?", result.TransactionID).
			Update("amount", 999)
		if update.Error == nil {
			t.Fatal("expected database to reject ledger transaction update")
		}

		var transaction WalletTransactionRecord
		if err := db.First(&transaction, "id = ?", result.TransactionID).Error; err != nil {
			t.Fatalf("reload immutable ledger transaction: %v", err)
		}
		if transaction.Amount != 250 || transaction.Type != domain.TransactionDeposit || transaction.WalletID != wallet.ID {
			t.Fatalf("ledger transaction changed after rejected update: %#v", transaction)
		}
		assertAdapterWallet(t, db, wallet.ID, 1250, 0)
	})

	t.Run("withdraw success duplicate insufficient and conflicting idempotency", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 10000)
		operation := out.FundsOperation{UserID: wallet.UserID, AmountPaise: 4000, IdempotencyKey: "withdraw-" + uuid.NewString()}
		first, err := repository.WithdrawFunds(context.Background(), operation)
		if err != nil {
			t.Fatalf("withdraw: %v", err)
		}
		retry, err := repository.WithdrawFunds(context.Background(), operation)
		if err != nil || retry.TransactionID != first.TransactionID {
			t.Fatalf("duplicate withdrawal result = %#v, err = %v", retry, err)
		}
		conflict := operation
		conflict.AmountPaise++
		if _, err := repository.WithdrawFunds(context.Background(), conflict); !errors.Is(err, domain.ErrIdempotencyKeyConflict) {
			t.Fatalf("conflicting withdrawal error = %v", err)
		}
		if _, err := repository.WithdrawFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, AmountPaise: 7000, IdempotencyKey: "withdraw-insufficient-" + uuid.NewString(),
		}); !errors.Is(err, domain.ErrInsufficientBalance) {
			t.Fatalf("insufficient withdrawal error = %v", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 6000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionWithdraw, 1)
	})

	t.Run("concurrent withdrawals preserve wallet balance", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 1000)
		const workers = 8
		var wait sync.WaitGroup
		var mu sync.Mutex
		successes, insufficient := 0, 0
		unexpected := make([]error, 0)
		for i := 0; i < workers; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				_, err := repository.WithdrawFunds(context.Background(), out.FundsOperation{
					UserID: wallet.UserID, AmountPaise: 150, IdempotencyKey: "withdraw-race-" + uuid.NewString(),
				})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					successes++
				case errors.Is(err, domain.ErrInsufficientBalance):
					insufficient++
				default:
					unexpected = append(unexpected, err)
				}
			}()
		}
		wait.Wait()
		if len(unexpected) != 0 || successes != 6 || insufficient != 2 {
			t.Fatalf("withdrawal results: successes=%d insufficient=%d unexpected=%v", successes, insufficient, unexpected)
		}
		assertAdapterWallet(t, db, wallet.ID, 100, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionWithdraw, 6)
	})

	t.Run("concurrent duplicate deposit is idempotent", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 0)
		operation := out.FundsOperation{UserID: wallet.UserID, AmountPaise: 2500, IdempotencyKey: "deposit-race-" + uuid.NewString()}
		const workers = 8
		var wait sync.WaitGroup
		ids := make(chan uuid.UUID, workers)
		errorsOut := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				result, err := repository.AddFunds(context.Background(), operation)
				if err != nil {
					errorsOut <- err
					return
				}
				ids <- result.TransactionID
			}()
		}
		wait.Wait()
		close(ids)
		close(errorsOut)
		for err := range errorsOut {
			t.Errorf("concurrent duplicate deposit: %v", err)
		}
		var first uuid.UUID
		count := 0
		for id := range ids {
			if count == 0 {
				first = id
			} else if id != first {
				t.Errorf("duplicate retry transaction ID = %s, want %s", id, first)
			}
			count++
		}
		if count != workers {
			t.Fatalf("successful duplicate responses = %d, want %d", count, workers)
		}
		assertAdapterWallet(t, db, wallet.ID, 2500, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionDeposit, 1)
	})

	t.Run("reserve duplicate insufficient and competing reservations", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 40000)
		orderID := uuid.New()
		operation := out.FundsOperation{UserID: wallet.UserID, OrderID: orderID, AmountPaise: 25000, IdempotencyKey: "reserve-" + uuid.NewString()}
		first, err := repository.ReserveFunds(context.Background(), operation)
		if err != nil || first.AvailableBalance != 15000 || first.ReservedBalance != 25000 {
			t.Fatalf("reservation result = %#v, err = %v", first, err)
		}
		if _, err := repository.ReserveFunds(context.Background(), operation); err != nil {
			t.Fatalf("idempotent reservation retry: %v", err)
		}
		conflictingKey := operation
		conflictingKey.IdempotencyKey = "reserve-different-key-" + uuid.NewString()
		if _, err := repository.ReserveFunds(context.Background(), conflictingKey); !errors.Is(err, domain.ErrDuplicateOrderReservation) {
			t.Fatalf("second order reservation error = %v", err)
		}
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: uuid.New(), AmountPaise: 16000, IdempotencyKey: "reserve-insufficient-" + uuid.NewString(),
		}); !errors.Is(err, domain.ErrInsufficientBalance) {
			t.Fatalf("insufficient reservation error = %v", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 15000, 25000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionReserve, 1)
	})

	t.Run("reservation ledger failure rolls back wallet balances", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 40000)
		_, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: uuid.New(), AmountPaise: 12000,
			IdempotencyKey: strings.Repeat("r", 101),
		})
		if err == nil {
			t.Fatal("expected oversized ledger idempotency key to fail reservation insertion")
		}
		assertAdapterWallet(t, db, wallet.ID, 40000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionReserve, 0)
	})

	t.Run("concurrent reservations for the same order with different keys allow one", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 50000)
		orderID := uuid.New()
		const workers = 8
		start := make(chan struct{})
		results := make(chan error, workers)
		var wait sync.WaitGroup
		for i := 0; i < workers; i++ {
			key := "same-order-reserve-race-" + uuid.NewString()
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				_, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
					UserID: wallet.UserID, OrderID: orderID, AmountPaise: 10000, IdempotencyKey: key,
				})
				results <- err
			}()
		}
		close(start)
		wait.Wait()
		close(results)

		successes, duplicates := 0, 0
		for err := range results {
			switch {
			case err == nil:
				successes++
			case errors.Is(err, domain.ErrDuplicateOrderReservation):
				duplicates++
			default:
				t.Errorf("unexpected concurrent reservation result: %v", err)
			}
		}
		if successes != 1 || duplicates != workers-1 {
			t.Fatalf("reservation results: successes=%d duplicates=%d, want 1 and %d", successes, duplicates, workers-1)
		}
		assertAdapterWallet(t, db, wallet.ID, 40000, 10000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionReserve, 1)
	})

	t.Run("concurrent duplicate reservation is idempotent", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 50000)
		operation := out.FundsOperation{
			UserID: wallet.UserID, OrderID: uuid.New(), AmountPaise: 15000,
			IdempotencyKey: "reserve-same-key-race-" + uuid.NewString(),
		}
		const workers = 8
		var wait sync.WaitGroup
		results := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				_, err := repository.ReserveFunds(context.Background(), operation)
				results <- err
			}()
		}
		wait.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Errorf("concurrent reservation retry: %v", err)
			}
		}
		assertAdapterWallet(t, db, wallet.ID, 35000, 15000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionReserve, 1)
	})

	t.Run("concurrent reservations serialize on wallet row", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 60000)
		const workers = 8
		var wait sync.WaitGroup
		var mu sync.Mutex
		successes, insufficient := 0, 0
		unexpected := make([]error, 0)
		for i := 0; i < workers; i++ {
			orderID := uuid.New()
			wait.Add(1)
			go func() {
				defer wait.Done()
				_, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
					UserID: wallet.UserID, OrderID: orderID, AmountPaise: 15000,
					IdempotencyKey: "reserve-race-" + uuid.NewString(),
				})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					successes++
				case errors.Is(err, domain.ErrInsufficientBalance):
					insufficient++
				default:
					unexpected = append(unexpected, err)
				}
			}()
		}
		wait.Wait()
		if len(unexpected) != 0 || successes != 4 || insufficient != 4 {
			t.Fatalf("reservation results: successes=%d insufficient=%d unexpected=%v", successes, insufficient, unexpected)
		}
		assertAdapterWallet(t, db, wallet.ID, 0, 60000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionReserve, 4)
	})

	t.Run("release partial duplicate and remaining limit", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 50000)
		orderID := uuid.New()
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 40000, IdempotencyKey: "release-reserve-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("reserve before release: %v", err)
		}
		release := out.FundsOperation{UserID: wallet.UserID, OrderID: orderID, AmountPaise: 15000, IdempotencyKey: "release-" + uuid.NewString()}
		first, err := repository.ReleaseFunds(context.Background(), release)
		if err != nil || first.AvailableBalance != 25000 || first.ReservedBalance != 25000 {
			t.Fatalf("partial release result = %#v, err = %v", first, err)
		}
		if _, err := repository.ReleaseFunds(context.Background(), release); err != nil {
			t.Fatalf("idempotent release retry: %v", err)
		}
		second := release
		second.AmountPaise = 25000
		second.IdempotencyKey = "release-final-" + uuid.NewString()
		if _, err := repository.ReleaseFunds(context.Background(), second); err != nil {
			t.Fatalf("release remaining reservation: %v", err)
		}
		second.IdempotencyKey = "release-excess-" + uuid.NewString()
		if _, err := repository.ReleaseFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 1, IdempotencyKey: second.IdempotencyKey,
		}); !errors.Is(err, domain.ErrReleaseExceedsReservation) {
			t.Fatalf("excess release error = %v", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 50000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionRelease, 2)
	})

	t.Run("release with the wrong order ID is rejected", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 50000)
		reservedOrderID := uuid.New()
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: reservedOrderID, AmountPaise: 20000,
			IdempotencyKey: "wrong-order-reserve-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("reserve funds for original order: %v", err)
		}

		_, err := repository.ReleaseFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: uuid.New(), AmountPaise: 10000,
			IdempotencyKey: "wrong-order-release-" + uuid.NewString(),
		})
		if !errors.Is(err, domain.ErrReleaseExceedsReservation) {
			t.Fatalf("wrong-order release error = %v, want ErrReleaseExceedsReservation", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 30000, 20000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionRelease, 0)
	})

	t.Run("settlement remaining amount duplicate and one-per-order rule", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 50000)
		orderID := uuid.New()
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 30000, IdempotencyKey: "settle-reserve-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("reserve before settlement: %v", err)
		}
		if _, err := repository.ReleaseFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 10000, IdempotencyKey: "settle-release-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("release before settlement: %v", err)
		}
		if _, err := repository.SettleFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 25000, IdempotencyKey: "settle-over-remaining-" + uuid.NewString(),
		}); !errors.Is(err, domain.ErrInsufficientReservedFunds) {
			t.Fatalf("settlement beyond remaining reservation error = %v", err)
		}
		settle := out.FundsOperation{UserID: wallet.UserID, OrderID: orderID, AmountPaise: 20000, IdempotencyKey: "settle-" + uuid.NewString()}
		first, err := repository.SettleFunds(context.Background(), settle)
		if err != nil || first.Wallet.AvailableBalance != 30000 || first.Wallet.ReservedBalance != 0 {
			t.Fatalf("settlement result = %#v, err = %v", first, err)
		}
		retry, err := repository.SettleFunds(context.Background(), settle)
		if err != nil || retry.TransactionID != first.TransactionID {
			t.Fatalf("duplicate settlement result = %#v, err = %v", retry, err)
		}
		if _, err := repository.SettleFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 1, IdempotencyKey: "settle-second-key-" + uuid.NewString(),
		}); !errors.Is(err, domain.ErrDuplicateSettlement) {
			t.Fatalf("second settlement error = %v", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 30000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionSettle, 1)
	})

	t.Run("settlement without reservation is rejected", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 30000)
		_, err := repository.SettleFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: uuid.New(), AmountPaise: 5000,
			IdempotencyKey: "unreserved-settlement-" + uuid.NewString(),
		})
		if !errors.Is(err, domain.ErrInsufficientReservedFunds) {
			t.Fatalf("unreserved settlement error = %v, want ErrInsufficientReservedFunds", err)
		}
		assertAdapterWallet(t, db, wallet.ID, 30000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionSettle, 0)
	})

	t.Run("settlement rolls back balance when ledger insert fails", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 20000)
		orderID := uuid.New()
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 12000, IdempotencyKey: "settle-rollback-reserve-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("reserve before failing settlement: %v", err)
		}
		if _, err := repository.SettleFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 12000, IdempotencyKey: strings.Repeat("s", 101),
		}); err == nil {
			t.Fatal("expected the oversized settlement idempotency key to fail")
		}
		assertAdapterWallet(t, db, wallet.ID, 8000, 12000)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionSettle, 0)
	})

	t.Run("concurrent release and settlement preserve reserved balance", func(t *testing.T) {
		wallet := createAdapterTestWallet(t, db, repository, 100000)
		orderID := uuid.New()
		if _, err := repository.ReserveFunds(context.Background(), out.FundsOperation{
			UserID: wallet.UserID, OrderID: orderID, AmountPaise: 30000, IdempotencyKey: "mix-reserve-" + uuid.NewString(),
		}); err != nil {
			t.Fatalf("reserve before concurrent release/settlement: %v", err)
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			<-start
			_, err := repository.ReleaseFunds(context.Background(), out.FundsOperation{
				UserID: wallet.UserID, OrderID: orderID, AmountPaise: 15000, IdempotencyKey: "mix-release-" + uuid.NewString(),
			})
			results <- err
		}()
		go func() {
			defer wait.Done()
			<-start
			_, err := repository.SettleFunds(context.Background(), out.FundsOperation{
				UserID: wallet.UserID, OrderID: orderID, AmountPaise: 15000, IdempotencyKey: "mix-settle-" + uuid.NewString(),
			})
			results <- err
		}()
		close(start)
		wait.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Fatalf("concurrent release/settlement: %v", err)
			}
		}
		assertAdapterWallet(t, db, wallet.ID, 85000, 0)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionRelease, 1)
		assertLedgerCount(t, db, wallet.ID, domain.TransactionSettle, 1)
	})
}

func createAdapterTestWallet(t *testing.T, db *gorm.DB, repository *WalletRepository, initialBalance int64) domain.Wallet {
	t.Helper()
	wallet, err := repository.CreateWallet(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("create test wallet: %v", err)
	}
	if initialBalance != 0 {
		if err := db.Model(&WalletRecord{}).Where("id = ?", wallet.ID).
			Update("available_balance", initialBalance).Error; err != nil {
			t.Fatalf("seed test wallet: %v", err)
		}
		wallet.AvailableBalance = initialBalance
	}
	return wallet
}

func assertAdapterWallet(t *testing.T, db *gorm.DB, walletID uuid.UUID, available, reserved int64) {
	t.Helper()
	var wallet WalletRecord
	if err := db.First(&wallet, "id = ?", walletID).Error; err != nil {
		t.Fatalf("load persisted wallet: %v", err)
	}
	if wallet.AvailableBalance != available || wallet.ReservedBalance != reserved {
		t.Fatalf("persisted balances available=%d reserved=%d, want available=%d reserved=%d", wallet.AvailableBalance, wallet.ReservedBalance, available, reserved)
	}
}

func assertLedgerCount(t *testing.T, db *gorm.DB, walletID uuid.UUID, transactionType domain.TransactionType, want int64) {
	t.Helper()
	var count int64
	if err := db.Model(&WalletTransactionRecord{}).Where("wallet_id = ? AND type = ?", walletID, transactionType).Count(&count).Error; err != nil {
		t.Fatalf("count persisted ledger entries: %v", err)
	}
	if count != want {
		t.Fatalf("persisted %s ledger count = %d, want %d", transactionType, count, want)
	}
}

func assertAdapterWalletCount(t *testing.T, db *gorm.DB, userID uuid.UUID, want int64) {
	t.Helper()
	var count int64
	if err := db.Model(&WalletRecord{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		t.Fatalf("count wallets for user: %v", err)
	}
	if count != want {
		t.Fatalf("wallet count for user = %d, want %d", count, want)
	}
}

func assertHistoryAmounts(t *testing.T, transactions []domain.WalletTransaction, walletID uuid.UUID, firstAmount, lastAmount int64) {
	t.Helper()
	if len(transactions) == 0 {
		t.Fatal("transaction history is empty")
	}
	if transactions[0].WalletID != walletID || transactions[len(transactions)-1].WalletID != walletID {
		t.Fatalf("history wallet IDs do not match %s", walletID)
	}
	if transactions[0].Amount != firstAmount || transactions[len(transactions)-1].Amount != lastAmount {
		t.Fatalf("history endpoint amounts = %d and %d, want %d and %d", transactions[0].Amount, transactions[len(transactions)-1].Amount, firstAmount, lastAmount)
	}
	for i := 1; i < len(transactions); i++ {
		if !transactions[i-1].CreatedAt.After(transactions[i].CreatedAt) {
			t.Fatalf("history is not newest-first at positions %d and %d: %s, %s", i-1, i, transactions[i-1].CreatedAt, transactions[i].CreatedAt)
		}
	}
}
