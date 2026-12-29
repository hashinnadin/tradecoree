package usecase

import (
	"context"
	"testing"

	"github.com/google/uuid"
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

func TestPortfolioUseCaseValidatesReservationRequestBeforeRepository(t *testing.T) {
	repo := &repositoryStub{}
	useCase := NewPortfolioUseCase(repo)
	_, err := useCase.ReserveShares(context.Background(), ReserveSharesRequest{
		UserID: uuid.New(), OrderID: "not-a-uuid", Symbol: "RELIANCE", Quantity: 1, IdempotencyKey: "key",
	})
	if err == nil || repo.called {
		t.Fatalf("error=%v repository_called=%t, want validation error before repository", err, repo.called)
	}
}

func TestPortfolioUseCasePaginationDefaultsAndCapsLimit(t *testing.T) {
	repo := &repositoryStub{}
	useCase := NewPortfolioUseCase(repo)
	result, err := useCase.GetHoldings(context.Background(), GetHoldingsRequest{UserID: uuid.New()})
	if err != nil || result.Limit != defaultPageSize || result.Offset != 0 || repo.limit != defaultPageSize {
		t.Fatalf("default pagination result=%+v repo_limit=%d err=%v", result, repo.limit, err)
	}
	result, err = useCase.GetHoldings(context.Background(), GetHoldingsRequest{UserID: uuid.New(), Limit: maximumPageSize + 1, Offset: 9})
	if err != nil || result.Limit != maximumPageSize || repo.limit != maximumPageSize || repo.offset != 9 {
		t.Fatalf("capped pagination result=%+v repo_limit=%d offset=%d err=%v", result, repo.limit, repo.offset, err)
	}
}
