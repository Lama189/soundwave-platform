package jwt_test

import (
	"errors"
	"testing"
	"time"

	appjwt "github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/jwt"
	"github.com/Lama189/soundwave-platform/user-service/internal/service/user"
	"github.com/google/uuid"
)

func TestJWTManager(t *testing.T) {
	mgr := appjwt.NewJWTManager("super-secret-key", 15*time.Minute, 24*time.Hour)
	userID := uuid.New()
	payload := user.TokenPayload{UserID: userID, Role: "artist"}

	access, refresh, err := mgr.GenerateTokenPair(payload)
	if err != nil {
		t.Fatalf("GenerateTokenPair() error = %v", err)
	}

	gotAccess, err := mgr.VerifyToken(access, appjwt.TokenTypeAccess)
	if err != nil {
		t.Fatalf("VerifyToken(access) error = %v", err)
	}
	if gotAccess.UserID != userID || gotAccess.Role != "artist" {
		t.Errorf("unexpected payload: %+v", gotAccess)
	}

	gotRefresh, err := mgr.VerifyToken(refresh, appjwt.TokenTypeRefresh)
	if err != nil {
		t.Fatalf("VerifyToken(refresh) error = %v", err)
	}
	if gotRefresh.UserID != userID {
		t.Errorf("unexpected refresh userID: %s", gotRefresh.UserID)
	}

	if _, err := mgr.VerifyToken(access, appjwt.TokenTypeRefresh); !errors.Is(err, appjwt.ErrInvalidType) {
		t.Errorf("expected ErrInvalidType, got %v", err)
	}

	if _, err := mgr.VerifyToken("not-a-jwt", appjwt.TokenTypeAccess); !errors.Is(err, appjwt.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}

	expiredMgr := appjwt.NewJWTManager("super-secret-key", -1*time.Minute, -1*time.Minute)
	expiredAccess, _, err := expiredMgr.GenerateTokenPair(payload)
	if err != nil {
		t.Fatalf("GenerateTokenPair(expired) error = %v", err)
	}
	if _, err := mgr.VerifyToken(expiredAccess, appjwt.TokenTypeAccess); !errors.Is(err, appjwt.ErrTokenExpired) {
		t.Errorf("expected ErrTokenExpired, got %v", err)
	}
}
