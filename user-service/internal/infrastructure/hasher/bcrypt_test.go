package hasher_test

import (
	"testing"

	"github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/hasher"
	"golang.org/x/crypto/bcrypt"
)

func TestBcryptHasher(t *testing.T) {
	h := hasher.NewBcryptHahser(bcrypt.MinCost)

	hash, err := h.Hash("my-secret-password")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	if hash == "" || hash == "my-secret-password" {
		t.Fatalf("expected non-empty bcrypt hash, got %q", hash)
	}

	if !h.Compare("my-secret-password", hash) {
		t.Error("expected Compare() to return true for matching password")
	}
	if h.Compare("wrong-password", hash) {
		t.Error("expected Compare() to return false for mismatched password")
	}
}
