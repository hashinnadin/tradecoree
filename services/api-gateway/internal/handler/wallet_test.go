package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
)

type walletClientStub struct {
	walletv1.WalletServiceClient
	deposit  *walletv1.AddFundsResponse
	withdraw *walletv1.WithdrawFundsResponse
}

func (s walletClientStub) AddFunds(context.Context, *walletv1.AddFundsRequest, ...grpc.CallOption) (*walletv1.AddFundsResponse, error) {
	return s.deposit, nil
}

func (s walletClientStub) WithdrawFunds(context.Context, *walletv1.WithdrawFundsRequest, ...grpc.CallOption) (*walletv1.WithdrawFundsResponse, error) {
	return s.withdraw, nil
}

func TestGatewayReturnsWalletTransactionIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const expectedDepositID = "deposit-transaction-id"
	const expectedWithdrawID = "withdraw-transaction-id"
	client := walletClientStub{
		deposit:  &walletv1.AddFundsResponse{TransactionId: expectedDepositID, AvailableBalance: "12.34", ReservedBalance: "0.00"},
		withdraw: &walletv1.WithdrawFundsResponse{TransactionId: expectedWithdrawID, AvailableBalance: "0.00", ReservedBalance: "0.00"},
	}
	handler := NewWalletHandler(client)

	tests := []struct {
		name   string
		body   string
		call   gin.HandlerFunc
		wantID string
	}{
		{name: "deposit", body: `{"amount":"12.34","idempotency_key":"deposit-key"}`, call: handler.AddFunds, wantID: expectedDepositID},
		{name: "withdraw", body: `{"amount":"12.34","idempotency_key":"withdraw-key"}`, call: handler.WithdrawFunds, wantID: expectedWithdrawID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = request
			ctx.Set("user_id", "authenticated-user-id")
			tt.call(ctx)
			if response.Code != http.StatusOK {
				t.Fatalf("HTTP status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got := body["transaction_id"]; got != tt.wantID {
				t.Fatalf("transaction_id = %v, want %q", got, tt.wantID)
			}
		})
	}
}
