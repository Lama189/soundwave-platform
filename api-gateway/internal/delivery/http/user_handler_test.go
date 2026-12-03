package http_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	deliveryHttp "github.com/Lama189/soundwave-platform/api-gateway/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/api-gateway/pkg/contextutil"
	"github.com/google/uuid"
)

type mockUserClient struct {
	registerFn func(ctx context.Context, req grpcclient.RegisterRequest) (*grpcclient.UserResponse, error)
	loginFn    func(ctx context.Context, req grpcclient.LoginRequest) (*grpcclient.AuthResponse, error)
	refreshFn  func(ctx context.Context, req grpcclient.RefreshRequest) (*grpcclient.RefreshResponse, error)
	getMeFn    func(ctx context.Context, userID uuid.UUID) (*grpcclient.UserResponse, error)
}

func (m *mockUserClient) Register(ctx context.Context, req grpcclient.RegisterRequest) (*grpcclient.UserResponse, error) {
	return m.registerFn(ctx, req)
}
func (m *mockUserClient) Login(ctx context.Context, req grpcclient.LoginRequest) (*grpcclient.AuthResponse, error) {
	return m.loginFn(ctx, req)
}
func (m *mockUserClient) Refresh(ctx context.Context, req grpcclient.RefreshRequest) (*grpcclient.RefreshResponse, error) {
	return m.refreshFn(ctx, req)
}
func (m *mockUserClient) GetMe(ctx context.Context, userID uuid.UUID) (*grpcclient.UserResponse, error) {
	return m.getMeFn(ctx, userID)
}

func TestUserHandler(t *testing.T) {
	uid := uuid.New()
	now := time.Now().UTC()

	h := deliveryHttp.NewUserHandler(&mockUserClient{
		registerFn: func(_ context.Context, req grpcclient.RegisterRequest) (*grpcclient.UserResponse, error) {
			return &grpcclient.UserResponse{ID: uid, Phone: req.Phone, Role: "user", CreatedAt: now}, nil
		},
		loginFn: func(_ context.Context, req grpcclient.LoginRequest) (*grpcclient.AuthResponse, error) {
			return &grpcclient.AuthResponse{
				User:         grpcclient.UserResponse{ID: uid, Phone: req.Phone, Role: "user", CreatedAt: now},
				AccessToken:  "acc",
				RefreshToken: "ref",
			}, nil
		},
		refreshFn: func(_ context.Context, _ grpcclient.RefreshRequest) (*grpcclient.RefreshResponse, error) {
			return &grpcclient.RefreshResponse{AccessToken: "acc2", RefreshToken: "ref2"}, nil
		},
		getMeFn: func(_ context.Context, userID uuid.UUID) (*grpcclient.UserResponse, error) {
			return &grpcclient.UserResponse{ID: userID, Phone: "+998901234567", Role: "user", CreatedAt: now}, nil
		},
	})

	regRec := httptest.NewRecorder()
	h.Register(regRec, httptest.NewRequest(http.MethodPost, "/register", bytes.NewBufferString(`{"phone":"+998901234567","password":"secret"}`)))
	if regRec.Code != http.StatusCreated {
		t.Errorf("expected 201 on Register, got %d", regRec.Code)
	}

	loginRec := httptest.NewRecorder()
	h.Login(loginRec, httptest.NewRequest(http.MethodPost, "/login", bytes.NewBufferString(`{"phone":"+998901234567","password":"secret"}`)))
	if loginRec.Code != http.StatusOK {
		t.Errorf("expected 200 on Login, got %d", loginRec.Code)
	}

	refreshRec := httptest.NewRecorder()
	h.Refresh(refreshRec, httptest.NewRequest(http.MethodPost, "/refresh", bytes.NewBufferString(`{"refresh_token":"ref"}`)))
	if refreshRec.Code != http.StatusOK {
		t.Errorf("expected 200 on Refresh, got %d", refreshRec.Code)
	}

	meRec := httptest.NewRecorder()
	h.GetMe(meRec, httptest.NewRequest(http.MethodGet, "/users/me", nil))
	if meRec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 on GetMe without user context, got %d", meRec.Code)
	}

	meReq := httptest.NewRequest(http.MethodGet, "/users/me", nil)
	meReq = meReq.WithContext(contextutil.WithUserID(meReq.Context(), uid))
	meRec = httptest.NewRecorder()
	h.GetMe(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Errorf("expected 200 on GetMe, got %d", meRec.Code)
	}
}
