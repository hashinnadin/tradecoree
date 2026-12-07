package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
)

type repositoryStub struct {
	limit, offset int
	called        bool
}

func (r *repositoryStub) ReserveShares(context.Context, uuid.UUID, uuid.UUID, string, int64, string) (*model.ShareReservation, error) {
	r.called = true
	return &model.ShareReservation{}, nil
}
func (r *repositoryStub) ReleaseShares(context.Context, uuid.UUID, uuid.UUID, string) (*model.ShareReservation, error) {
	r.called = true
	return &model.ShareReservation{}, nil
}
func (r *repositoryStub) GetHolding(context.Context, uuid.UUID, string) (*model.Holding, error) {
	r.called = true
	return &model.Holding{}, nil
}
func (r *repositoryStub) GetHoldings(_ context.Context, _ uuid.UUID, limit, offset int) ([]model.Holding, error) {
	r.called, r.limit, r.offset = true, limit, offset
	return nil, nil
}

func TestPortfolioServiceValidatesReservationRequestBeforeRepository(t *testing.T) {
	repo := &repositoryStub{}
	svc := NewPortfolioService(repo)
	_, err := svc.ReserveShares(context.Background(), uuid.New(), &portfoliov1.ReserveSharesRequest{
		OrderId: "not-a-uuid", Symbol: "RELIANCE", Quantity: 1, IdempotencyKey: "key",
	})
	if err == nil || repo.called {
		t.Fatalf("error=%v repository_called=%t, want validation error before repository", err, repo.called)
	}
}

func TestPortfolioServicePaginationDefaultsAndCapsLimit(t *testing.T) {
	repo := &repositoryStub{}
	svc := NewPortfolioService(repo)
	_, limit, offset, err := svc.GetHoldings(context.Background(), uuid.New(), 0, 0)
	if err != nil || limit != defaultPageSize || offset != 0 || repo.limit != defaultPageSize {
		t.Fatalf("default pagination limit=%d offset=%d repo_limit=%d err=%v", limit, offset, repo.limit, err)
	}
	_, limit, _, err = svc.GetHoldings(context.Background(), uuid.New(), maximumPageSize+1, 9)
	if err != nil || limit != maximumPageSize || repo.limit != maximumPageSize || repo.offset != 9 {
		t.Fatalf("capped pagination limit=%d repo_limit=%d offset=%d err=%v", limit, repo.limit, repo.offset, err)
	}
}
