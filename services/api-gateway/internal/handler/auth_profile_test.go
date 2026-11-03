package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type profileAuthClientStub struct {
	authv1.AuthServiceClient
	profile           *authv1.GetProfileResponse
	changeSuccess     bool
	lastAuthorization string
}

func (s *profileAuthClientStub) GetProfile(ctx context.Context, _ *authv1.GetProfileRequest, _ ...grpc.CallOption) (*authv1.GetProfileResponse, error) {
	s.captureAuthorization(ctx)
	return s.profile, nil
}
func (s *profileAuthClientStub) UpdateProfile(ctx context.Context, req *authv1.UpdateProfileRequest, _ ...grpc.CallOption) (*authv1.GetProfileResponse, error) {
	s.captureAuthorization(ctx)
	profile := *s.profile
	profile.FullName = req.GetFullName()
	return &profile, nil
}
func (s *profileAuthClientStub) ChangePassword(ctx context.Context, _ *authv1.ChangePasswordRequest, _ ...grpc.CallOption) (*authv1.ChangePasswordResponse, error) {
	s.captureAuthorization(ctx)
	return &authv1.ChangePasswordResponse{Success: s.changeSuccess}, nil
}
func (s *profileAuthClientStub) captureAuthorization(ctx context.Context) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if values := md.Get("authorization"); len(values) > 0 {
		s.lastAuthorization = values[0]
	}
}

func TestProfileAndChangePasswordGatewayHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const userID = "a058a10e-9c98-4d15-8757-1b62f18d8fc9"
	client := &profileAuthClientStub{
		profile:       &authv1.GetProfileResponse{UserId: userID, Email: "user@example.com", FullName: "TradeCore User", Status: "active"},
		changeSuccess: true,
	}
	handler := NewAuthHandler(client, nil)

	tests := []struct {
		name   string
		method string
		body   string
		call   gin.HandlerFunc
		want   int
	}{
		{name: "get profile", method: http.MethodGet, call: handler.GetProfile, want: http.StatusOK},
		{name: "update profile", method: http.MethodPut, body: `{"full_name":"Updated User"}`, call: handler.UpdateProfile, want: http.StatusOK},
		{name: "change password", method: http.MethodPost, body: `{"current_password":"OldPassword123","new_password":"NewPassword123"}`, call: handler.ChangePassword, want: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, "/", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer test-signed-token")
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = request
			ctx.Set("user_id", userID)
			tt.call(ctx)
			if response.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, tt.want, response.Body.String())
			}
			if client.lastAuthorization != "Bearer test-signed-token" {
				t.Fatalf("forwarded authorization = %q", client.lastAuthorization)
			}
			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if tt.name == "get profile" && body["email"] != "user@example.com" {
				t.Fatalf("profile response missing email: %+v", body)
			}
		})
	}
}
