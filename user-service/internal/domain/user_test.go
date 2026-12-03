package domain_test

import (
	"errors"
	"testing"

	"github.com/Lama189/soundwave-platform/user-service/internal/domain"
)

func TestNewUser(t *testing.T) {
	tests := []struct {
		name     string
		phone    string
		hash     string
		wantErr  bool
		wantRole domain.Role
	}{
		{
			name:     "valid user",
			phone:    " +998901234567 ",
			hash:     "hashed_secret",
			wantErr:  false,
			wantRole: domain.RoleUser,
		},
		{
			name:    "empty phone",
			phone:   "",
			hash:    "hashed_secret",
			wantErr: true,
		},
		{
			name:    "invalid length",
			phone:   "+99890123",
			hash:    "hashed_secret",
			wantErr: true,
		},
		{
			name:    "invalid prefix",
			phone:   "+799912345678",
			hash:    "hashed_secret",
			wantErr: true,
		},
		{
			name:    "empty password hash",
			phone:   "+998901234567",
			hash:    "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := domain.NewUser(tt.phone, tt.hash)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NewUser() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if !errors.Is(err, domain.ErrInvalidInput) {
					t.Errorf("expected ErrInvalidInput, got %v", err)
				}
				return
			}
			if u.Phone != "+998901234567" {
				t.Errorf("expected trimmed phone +998901234567, got %s", u.Phone)
			}
			if u.Role != tt.wantRole {
				t.Errorf("expected role %s, got %s", tt.wantRole, u.Role)
			}
		})
	}
}

func TestUser_UpdateRole(t *testing.T) {
	u, err := domain.NewUser("+998901234567", "hashed_secret")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if err := u.UpdateRole(domain.RoleArtist); err != nil {
		t.Fatalf("unexpected error updating to artist: %v", err)
	}
	if u.Role != domain.RoleArtist {
		t.Errorf("expected role artist, got %s", u.Role)
	}

	if err := u.UpdateRole(domain.Role("superadmin")); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for invalid role, got %v", err)
	}
}
