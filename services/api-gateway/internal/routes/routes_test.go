package routes

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	authhandler "github.com/hashinnadin/TradeCore/services/api-gateway/internal/handler"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/middleware"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestProfileRoutesAreRegisteredBehindAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var auth *authhandler.AuthHandler
	var wallet *authhandler.WalletHandler
	trading := authhandler.NewTradingHandler(nil, 0)
	SetupRoutes(router, auth, wallet, trading, func(c *gin.Context) {
		c.AbortWithStatus(http.StatusUnauthorized)
	})

	tests := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/profile"},
		{http.MethodPut, "/api/v1/auth/profile"},
		{http.MethodPost, "/api/v1/auth/change-password"},
		{http.MethodPost, "/api/orders"},
		{http.MethodGet, "/api/orders/123"},
		{http.MethodGet, "/api/orders"},
		{http.MethodPatch, "/api/orders/123"},
		{http.MethodDelete, "/api/orders/123"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, tt.path, nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want protected route status %d", response.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestEmailVerificationRoutesArePublic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	SetupRoutes(router, nil, nil, authhandler.NewTradingHandler(nil, 0), func(c *gin.Context) {
		c.AbortWithStatus(http.StatusUnauthorized)
	})

	for _, path := range []string{
		"/api/v1/auth/verify-email",
		"/api/v1/auth/resend-email-otp",
	} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want public handler validation status 400", response.Code)
			}
		})
	}
}

type routeBlacklist struct{}

func (routeBlacklist) Contains(context.Context, string) (bool, error)   { return false, nil }
func (routeBlacklist) Add(context.Context, string, time.Duration) error { return nil }

type routeTradingClient struct {
	tradingv1.TradingServiceClient
	userID string
}

func (c *routeTradingClient) GetOrder(ctx context.Context, _ *tradingv1.GetOrderRequest, _ ...grpc.CallOption) (*tradingv1.OrderResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	values := md.Get("user-id")
	if len(values) == 1 {
		c.userID = values[0]
	}
	return &tradingv1.OrderResponse{OrderId: uuid.NewString()}, nil
}

func TestOrderRoutesUseVerifiedJWTIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&privateKey.PublicKey)})
	publicKeyFile := t.TempDir() + "/jwt-public.pem"
	if err := os.WriteFile(publicKeyFile, publicPEM, 0600); err != nil {
		t.Fatal(err)
	}
	tokens, err := middleware.NewAccessTokens(publicKeyFile, routeBlacklist{})
	if err != nil {
		t.Fatal(err)
	}
	tradingClient := &routeTradingClient{}
	trading := authhandler.NewTradingHandler(tradingClient, time.Second)
	router := gin.New()
	SetupRoutes(router, nil, nil, trading, middleware.JWTAuthMiddleware(tokens))

	invalidSubjectToken := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject: "not-a-uuid", Issuer: "tradecore-auth", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	})
	token, err := invalidSubjectToken.SignedString(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, authorization string
	}{
		{name: "missing token"},
		{name: "invalid token", authorization: "Bearer invalid"},
		{name: "invalid JWT subject", authorization: "Bearer " + token},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/orders", nil)
			if test.authorization != "" {
				request.Header.Set("Authorization", test.authorization)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d want=401 response=%s", response.Code, response.Body.String())
			}
		})
	}

	userID := uuid.New()
	validToken := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject: userID.String(), Issuer: "tradecore-auth", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	})
	validTokenString, err := validToken.SignedString(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/orders/"+uuid.NewString(), nil)
	request.Header.Set("Authorization", "Bearer "+validTokenString)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || tradingClient.userID != userID.String() {
		t.Fatalf("authenticated order request status=%d propagated user=%q want=%s response=%s", response.Code, tradingClient.userID, userID, response.Body.String())
	}
}

type routeWalletClient struct {
	walletv1.WalletServiceClient
}

func (routeWalletClient) GetBalance(context.Context, *walletv1.GetBalanceRequest, ...grpc.CallOption) (*walletv1.GetBalanceResponse, error) {
	return &walletv1.GetBalanceResponse{WalletId: "wallet-id", Currency: "INR", AvailableBalance: "100.00", ReservedBalance: "0.00"}, nil
}

func (routeWalletClient) AddFunds(context.Context, *walletv1.AddFundsRequest, ...grpc.CallOption) (*walletv1.AddFundsResponse, error) {
	return &walletv1.AddFundsResponse{TransactionId: "deposit-id", AvailableBalance: "110.00"}, nil
}

func (routeWalletClient) WithdrawFunds(context.Context, *walletv1.WithdrawFundsRequest, ...grpc.CallOption) (*walletv1.WithdrawFundsResponse, error) {
	return &walletv1.WithdrawFundsResponse{TransactionId: "withdraw-id", AvailableBalance: "90.00"}, nil
}

func TestWalletRoutesRemovePublicReservationAndPreserveBalanceDepositWithdraw(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	wallet := authhandler.NewWalletHandler(routeWalletClient{})
	SetupRoutes(router, nil, wallet, authhandler.NewTradingHandler(nil, 0), func(c *gin.Context) {
		c.Set("user_id", uuid.NewString())
		c.Next()
	})

	for _, path := range []string{"/api/v1/wallet/reserve", "/api/v1/wallet/release"} {
		t.Run("removed "+path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"order_id":"id","amount":"1.00","idempotency_key":"key"}`))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNotFound, response.Body.String())
			}
		})
	}

	tests := []struct {
		name, method, path, body string
	}{
		{name: "balance", method: http.MethodGet, path: "/api/v1/wallet/balance"},
		{name: "deposit", method: http.MethodPost, path: "/api/v1/wallet/deposit", body: `{"amount":"10.00","idempotency_key":"deposit-key"}`},
		{name: "withdrawal", method: http.MethodPost, path: "/api/v1/wallet/withdraw", body: `{"amount":"10.00","idempotency_key":"withdraw-key"}`},
	}
	for _, tt := range tests {
		t.Run("preserved "+tt.name, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			if tt.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
			}
		})
	}
}
