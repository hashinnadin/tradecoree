package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	authhandler "github.com/hashinnadin/TradeCore/services/api-gateway/internal/handler"
)

func TestProfileRoutesAreRegisteredBehindAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var auth *authhandler.AuthHandler
	var wallet *authhandler.WalletHandler
	SetupRoutes(router, auth, wallet, func(c *gin.Context) {
		c.AbortWithStatus(http.StatusUnauthorized)
	})

	tests := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/profile"},
		{http.MethodPut, "/api/v1/auth/profile"},
		{http.MethodPost, "/api/v1/auth/change-password"},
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
