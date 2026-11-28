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
)

type emailOTPAuthClientStub struct {
	authv1.AuthServiceClient
	registered *authv1.RegisterResponse
	verified   bool
	accepted   bool
}

func (s *emailOTPAuthClientStub) Register(context.Context, *authv1.RegisterRequest, ...grpc.CallOption) (*authv1.RegisterResponse, error) {
	return s.registered, nil
}

func (s *emailOTPAuthClientStub) VerifyEmail(_ context.Context, req *authv1.VerifyEmailRequest, _ ...grpc.CallOption) (*authv1.VerifyEmailResponse, error) {
	if len(req.GetOtp()) != 6 {
		return nil, context.Canceled
	}
	return &authv1.VerifyEmailResponse{Success: s.verified}, nil
}

func (s *emailOTPAuthClientStub) ResendEmailOTP(context.Context, *authv1.ResendEmailOTPRequest, ...grpc.CallOption) (*authv1.ResendEmailOTPResponse, error) {
	return &authv1.ResendEmailOTPResponse{Accepted: s.accepted}, nil
}

func TestEmailOTPHandlersDoNotExposeCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := &emailOTPAuthClientStub{
		registered: &authv1.RegisterResponse{
			UserId:                    "7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e",
			Email:                     "person@example.com",
			EmailVerificationRequired: true,
			VerificationEmailSent:     true,
		},
		verified: true,
		accepted: true,
	}
	handler := NewAuthHandler(client, nil)
	tests := []struct {
		name string
		body string
		call gin.HandlerFunc
		want int
	}{
		{
			name: "registration",
			body: `{"email":"person@example.com","password":"StrongPassword123","full_name":"Person"}`,
			call: handler.Register,
			want: http.StatusCreated,
		},
		{
			name: "verification",
			body: `{"user_id":"7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e","otp":"004271"}`,
			call: handler.VerifyEmail,
			want: http.StatusOK,
		},
		{
			name: "resend",
			body: `{"user_id":"7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e"}`,
			call: handler.ResendEmailOTP,
			want: http.StatusAccepted,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = request
			tt.call(ctx)
			if recorder.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.want, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "004271") {
				t.Fatal("OTP was exposed in the API response")
			}
			var body map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if tt.name == "registration" && body["verification_email_sent"] != true {
				t.Fatalf("registration delivery status missing: %+v", body)
			}
		})
	}
}
