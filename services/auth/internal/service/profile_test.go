package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"gorm.io/gorm"
)

type profileUserStore struct{ user *model.User }

func (s *profileUserStore) FindByEmail(_ context.Context, email string) (*model.User, error) {
	if s.user == nil || s.user.Email != email {
		return nil, gorm.ErrRecordNotFound
	}
	return s.user, nil
}
func (s *profileUserStore) FindByID(_ context.Context, id string) (*model.User, error) {
	if s.user.ID.String() != id {
		return nil, gorm.ErrRecordNotFound
	}
	return s.user, nil
}
func (s *profileUserStore) Create(_ context.Context, user *model.User) error {
	s.user = user
	return nil
}
func (s *profileUserStore) ActivateEmail(_ context.Context, id string) error {
	if s.user.ID.String() != id || s.user.Status != model.UserStatusPendingEmail {
		return gorm.ErrRecordNotFound
	}
	s.user.Status = model.UserStatusActive
	return nil
}
func (s *profileUserStore) FindGoogleUserBySubject(context.Context, string) (*model.User, error) {
	return nil, gorm.ErrRecordNotFound
}
func (s *profileUserStore) CreateGoogleUser(_ context.Context, user *model.User, _ string) error {
	s.user = user
	return nil
}
func (s *profileUserStore) UpdateProfile(_ context.Context, id, fullName string) (*model.User, error) {
	if s.user.ID.String() != id {
		return nil, gorm.ErrRecordNotFound
	}
	s.user.FullName = fullName
	return s.user, nil
}
func (s *profileUserStore) UpdatePassword(_ context.Context, id, hash string) error {
	if s.user.ID.String() != id {
		return gorm.ErrRecordNotFound
	}
	s.user.PasswordHash = &hash
	return nil
}

func newProfileTestService(t *testing.T, password string) (*AuthService, *profileUserStore) {
	t.Helper()
	var hash *string
	if password != "" {
		encoded, err := HashPassword(password)
		if err != nil {
			t.Fatal(err)
		}
		hash = &encoded
	}
	store := &profileUserStore{user: &model.User{
		ID: uuid.New(), Email: "user@example.com", FullName: "Original Name", Status: "active", PasswordHash: hash,
	}}
	return NewAuthService(store, nil, nil), store
}

func TestGetAndUpdateProfile(t *testing.T) {
	svc, store := newProfileTestService(t, "CurrentPassword123")
	profile, err := svc.GetProfile(context.Background(), store.user.ID.String())
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if profile.Email != "user@example.com" || profile.FullName != "Original Name" {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	updated, err := svc.UpdateProfile(context.Background(), store.user.ID.String(), "  New Name  ")
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if updated.FullName != "New Name" || updated.Email != "user@example.com" {
		t.Fatalf("unexpected updated profile: %+v", updated)
	}
	if _, err := svc.UpdateProfile(context.Background(), store.user.ID.String(), "  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank profile name error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.GetProfile(context.Background(), "not-a-uuid"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid user ID error = %v, want ErrInvalidInput", err)
	}
}

func TestChangePasswordVerifiesAndUpdatesHash(t *testing.T) {
	const oldPassword = "CurrentPassword123"
	const newPassword = "NewPassword456!"
	svc, store := newProfileTestService(t, oldPassword)
	if err := svc.ChangePassword(context.Background(), store.user.ID.String(), "wrong-password", newPassword); !errors.Is(err, ErrInvalidCurrentPassword) {
		t.Fatalf("wrong current password error = %v", err)
	}
	if err := svc.ChangePassword(context.Background(), store.user.ID.String(), oldPassword, newPassword); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if store.user.PasswordHash == nil || *store.user.PasswordHash == oldPassword {
		t.Fatal("new password was not stored as a hash")
	}
	valid, err := VerifyPassword(newPassword, *store.user.PasswordHash)
	if err != nil || !valid {
		t.Fatalf("new password verification valid=%v err=%v", valid, err)
	}
	valid, err = VerifyPassword(oldPassword, *store.user.PasswordHash)
	if err != nil || valid {
		t.Fatalf("old password should no longer verify; valid=%v err=%v", valid, err)
	}
}

func TestChangePasswordRejectsGoogleOnlyAccount(t *testing.T) {
	svc, store := newProfileTestService(t, "")
	err := svc.ChangePassword(context.Background(), store.user.ID.String(), "current-password", "NewPassword456!")
	if !errors.Is(err, ErrPasswordNotSet) {
		t.Fatalf("ChangePassword error = %v, want ErrPasswordNotSet", err)
	}
}
