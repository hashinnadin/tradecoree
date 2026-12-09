package main

import (
	"context"
	"errors"
	"testing"

	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
)

type fakeStartupRecovery struct {
	called bool
	err    error
	steps  *[]string
}

func (f *fakeStartupRecovery) Run(context.Context) (service.RecoverySummary, error) {
	f.called = true
	*f.steps = append(*f.steps, "recovery")
	return service.RecoverySummary{ScannedOrders: 3}, f.err
}

type fakeExpiryStarter struct {
	started bool
	result  bool
	steps   *[]string
	name    string
}

func (f *fakeExpiryStarter) Start(context.Context) bool {
	f.started = true
	name := f.name
	if name == "" {
		name = "expiry"
	}
	*f.steps = append(*f.steps, name)
	return f.result
}

func TestRunRecoveryBeforeExpiryStartupOrdering(t *testing.T) {
	steps := make([]string, 0, 2)
	recovery := &fakeStartupRecovery{steps: &steps}
	expiry := &fakeExpiryStarter{result: true, steps: &steps}
	reported := false
	summary, err := runRecoveryBeforeExpiry(context.Background(), recovery, expiry, func(got service.RecoverySummary) {
		reported = true
		if got.ScannedOrders != 3 {
			t.Errorf("reported scanned count = %d, want 3", got.ScannedOrders)
		}
	})
	if err != nil || summary.ScannedOrders != 3 || !reported {
		t.Fatalf("startup returned summary=%+v err=%v reported=%t", summary, err, reported)
	}
	if len(steps) != 2 || steps[0] != "recovery" || steps[1] != "expiry" {
		t.Fatalf("startup steps = %v, want recovery before expiry", steps)
	}
}

func TestRunRecoveryFailurePreventsExpiryStartup(t *testing.T) {
	steps := make([]string, 0, 2)
	recoveryErr := errors.New("database scan failed")
	recovery := &fakeStartupRecovery{steps: &steps, err: recoveryErr}
	expiry := &fakeExpiryStarter{result: true, steps: &steps}
	reported := false
	_, err := runRecoveryBeforeExpiry(context.Background(), recovery, expiry, func(service.RecoverySummary) { reported = true })
	if !errors.Is(err, recoveryErr) || expiry.started || !reported {
		t.Fatalf("startup err=%v expiry.started=%t reported=%t", err, expiry.started, reported)
	}
	if len(steps) != 1 || steps[0] != "recovery" {
		t.Fatalf("failure startup steps = %v, want only recovery", steps)
	}
}

func TestRunRecoveryRejectsDuplicateExpiryWorker(t *testing.T) {
	steps := make([]string, 0, 2)
	recovery := &fakeStartupRecovery{steps: &steps}
	expiry := &fakeExpiryStarter{result: false, steps: &steps}
	_, err := runRecoveryBeforeExpiry(context.Background(), recovery, expiry, nil)
	if !errors.Is(err, errExpiryWorkerAlreadyStarted) {
		t.Fatalf("startup error = %v, want duplicate-worker error", err)
	}
}

func TestRunRecoveryBeforeWorkersStartsExpiryThenWallet(t *testing.T) {
	steps := make([]string, 0, 3)
	recovery := &fakeStartupRecovery{steps: &steps}
	expiry := &fakeExpiryStarter{result: true, steps: &steps}
	wallet := &fakeExpiryStarter{result: true, steps: &steps, name: "wallet"}
	if _, err := runRecoveryBeforeWorkers(context.Background(), recovery, expiry, wallet, nil); err != nil {
		t.Fatalf("runRecoveryBeforeWorkers() error = %v", err)
	}
	want := []string{"recovery", "expiry", "wallet"}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("startup steps = %v, want %v", steps, want)
		}
	}
}

func TestRunRecoveryBeforeAllWorkersStartsPortfolioAfterRecovery(t *testing.T) {
	steps := make([]string, 0, 4)
	recovery := &fakeStartupRecovery{steps: &steps}
	expiry := &fakeExpiryStarter{result: true, steps: &steps}
	wallet := &fakeExpiryStarter{result: true, steps: &steps, name: "wallet"}
	portfolio := &fakeExpiryStarter{result: true, steps: &steps, name: "portfolio"}
	if _, err := runRecoveryBeforeAllWorkers(context.Background(), recovery, expiry, wallet, portfolio, nil); err != nil {
		t.Fatalf("startup error = %v", err)
	}
	want := []string{"recovery", "expiry", "wallet", "portfolio"}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("startup steps = %v, want %v", steps, want)
		}
	}
}

func TestRunRecoveryFailurePreventsBothWorkers(t *testing.T) {
	steps := make([]string, 0, 3)
	recovery := &fakeStartupRecovery{steps: &steps, err: errors.New("recovery unavailable")}
	expiry := &fakeExpiryStarter{result: true, steps: &steps}
	wallet := &fakeExpiryStarter{result: true, steps: &steps, name: "wallet"}
	if _, err := runRecoveryBeforeWorkers(context.Background(), recovery, expiry, wallet, nil); err == nil {
		t.Fatal("expected recovery failure")
	}
	if expiry.started || wallet.started || len(steps) != 1 || steps[0] != "recovery" {
		t.Fatalf("workers started after failed recovery; steps=%v", steps)
	}
}
