package http_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	deliveryHttp "github.com/Lama189/soundwave-platform/api-gateway/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/infrastructure/jwt"
	"github.com/google/uuid"
)

type mockTokenValidator struct {
	validateFn func(tokenStr string) (*jwt.UserClaims, error)
}

func (m *mockTokenValidator) ValidateAccessToken(tokenStr string) (*jwt.UserClaims, error) {
	return m.validateFn(tokenStr)
}

func TestAuthMiddleware(t *testing.T) {
	uid := uuid.New()
	validator := &mockTokenValidator{
		validateFn: func(tokenStr string) (*jwt.UserClaims, error) {
			switch tokenStr {
			case "expired":
				return nil, jwt.ErrTokenExpired
			case "valid":
				return &jwt.UserClaims{UserID: uid, Role: "artist"}, nil
			default:
				return nil, jwt.ErrInvalidToken
			}
		},
	}

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUID, ok := deliveryHttp.UserIDFromContext(r.Context())
		if ok && gotUID != uid {
			t.Errorf("unexpected user ID: %s", gotUID)
		}
		w.WriteHeader(http.StatusOK)
	})

	protected := deliveryHttp.AuthMiddleware(validator)(next)

	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without header, got %d", rec.Code)
	}

	reqBadFormat := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBadFormat.Header.Set("Authorization", "Basic abc")
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, reqBadFormat)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for bad format, got %d", rec.Code)
	}

	reqExpired := httptest.NewRequest(http.MethodGet, "/", nil)
	reqExpired.Header.Set("Authorization", "Bearer expired")
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, reqExpired)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for expired token, got %d", rec.Code)
	}

	reqValid := httptest.NewRequest(http.MethodGet, "/", nil)
	reqValid.Header.Set("Authorization", "Bearer valid")
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, reqValid)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 for valid token, got %d", rec.Code)
	}

	optional := deliveryHttp.OptionalAuthMiddleware(validator)(next)
	rec = httptest.NewRecorder()
	optional.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 for optional auth without header, got %d", rec.Code)
	}
}
