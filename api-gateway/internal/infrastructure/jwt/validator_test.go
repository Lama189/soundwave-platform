package jwt_test

import (
	"errors"
	"testing"
	"time"

	appjwt "github.com/Lama189/soundwave-platform/api-gateway/internal/infrastructure/jwt"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func signTestToken(t *testing.T, secret string, userID uuid.UUID, role, tokenType string, exp time.Time) string {
	t.Helper()
	claims := appjwt.UserClaims{
		UserID: userID,
		Role:   role,
		Type:   tokenType,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := tok.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("SignedString() error = %v", err)
	}
	return s
}

func TestJWTValidator(t *testing.T) {
	validator := appjwt.NewValidator("secret-key")
	uid := uuid.New()

	valid := signTestToken(t, "secret-key", uid, "artist", appjwt.TokenTypeAccess, time.Now().Add(15*time.Minute))
	claims, err := validator.ValidateAccessToken(valid)
	if err != nil {
		t.Fatalf("ValidateAccessToken() error = %v", err)
	}
	if claims.UserID != uid || claims.Role != "artist" {
		t.Errorf("unexpected claims: %+v", claims)
	}

	refresh := signTestToken(t, "secret-key", uid, "user", "refresh", time.Now().Add(15*time.Minute))
	if _, err := validator.ValidateAccessToken(refresh); !errors.Is(err, appjwt.ErrInvalidTokenType) {
		t.Errorf("expected ErrInvalidTokenType, got %v", err)
	}

	expired := signTestToken(t, "secret-key", uid, "user", appjwt.TokenTypeAccess, time.Now().Add(-5*time.Minute))
	if _, err := validator.ValidateAccessToken(expired); !errors.Is(err, appjwt.ErrTokenExpired) {
		t.Errorf("expected ErrTokenExpired, got %v", err)
	}

	badSig := signTestToken(t, "other-secret", uid, "user", appjwt.TokenTypeAccess, time.Now().Add(15*time.Minute))
	if _, err := validator.ValidateAccessToken(badSig); !errors.Is(err, appjwt.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
}
