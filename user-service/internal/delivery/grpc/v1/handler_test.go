package v1_test

import (
	"context"
	"errors"
	"testing"
	"time"

	userpb "github.com/Lama189/soundwave-platform/gen/go/user/v1"
	v1 "github.com/Lama189/soundwave-platform/user-service/internal/delivery/grpc/v1"
	"github.com/Lama189/soundwave-platform/user-service/internal/domain"
	"github.com/Lama189/soundwave-platform/user-service/internal/service/user"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockUserService struct {
	createFn     func(ctx context.Context, dto user.CreateUserDTO) (*user.UserOutputDTO, error)
	loginFn      func(ctx context.Context, phone, password string) (*user.UserWithTokensOutputDTO, error)
	refreshFn    func(ctx context.Context, refreshToken string) (*user.TokensOutputDTO, error)
	getByIDFn    func(ctx context.Context, id uuid.UUID) (*user.UserOutputDTO, error)
	updateRoleFn func(ctx context.Context, userID uuid.UUID, role domain.Role) (*user.UserOutputDTO, error)
}

func (m *mockUserService) Create(ctx context.Context, dto user.CreateUserDTO) (*user.UserOutputDTO, error) {
	return m.createFn(ctx, dto)
}
func (m *mockUserService) Login(ctx context.Context, phone, password string) (*user.UserWithTokensOutputDTO, error) {
	return m.loginFn(ctx, phone, password)
}
func (m *mockUserService) Refresh(ctx context.Context, refreshToken string) (*user.TokensOutputDTO, error) {
	return m.refreshFn(ctx, refreshToken)
}
func (m *mockUserService) GetByID(ctx context.Context, id uuid.UUID) (*user.UserOutputDTO, error) {
	return m.getByIDFn(ctx, id)
}
func (m *mockUserService) UpdateRole(ctx context.Context, userID uuid.UUID, role domain.Role) (*user.UserOutputDTO, error) {
	return m.updateRoleFn(ctx, userID, role)
}

func TestUserGRPCServer_Register(t *testing.T) {
	uid := uuid.New()
	now := time.Now().UTC()

	srv := v1.NewUserGRPCServer(&mockUserService{
		createFn: func(_ context.Context, dto user.CreateUserDTO) (*user.UserOutputDTO, error) {
			if dto.Phone == "+998900000000" {
				return nil, domain.ErrConflict
			}
			return &user.UserOutputDTO{ID: uid, Phone: dto.Phone, Role: "user", CreatedAt: now}, nil
		},
	})

	if _, err := srv.Register(context.Background(), &userpb.RegisterRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument, got %v", status.Code(err))
	}

	if _, err := srv.Register(context.Background(), &userpb.RegisterRequest{
		Phone:    "+998900000000",
		Password: "secret",
	}); status.Code(err) != codes.AlreadyExists {
		t.Errorf("expected AlreadyExists, got %v", status.Code(err))
	}

	resp, err := srv.Register(context.Background(), &userpb.RegisterRequest{
		Phone:    "+998901234567",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if resp.GetUser().GetId() != uid.String() {
		t.Errorf("expected user ID %s, got %s", uid, resp.GetUser().GetId())
	}
}

func TestUserGRPCServer_LoginAndRefresh(t *testing.T) {
	uid := uuid.New()
	srv := v1.NewUserGRPCServer(&mockUserService{
		loginFn: func(_ context.Context, phone, password string) (*user.UserWithTokensOutputDTO, error) {
			if password != "ok" {
				return nil, user.ErrInvalidCredentials
			}
			return &user.UserWithTokensOutputDTO{
				User:   user.UserOutputDTO{ID: uid, Phone: phone, Role: "user", CreatedAt: time.Now()},
				Tokens: user.TokensOutputDTO{AccessToken: "acc", RefreshToken: "ref"},
			}, nil
		},
		refreshFn: func(_ context.Context, token string) (*user.TokensOutputDTO, error) {
			if token == "revoked" {
				return nil, user.ErrTokenRevoked
			}
			return &user.TokensOutputDTO{AccessToken: "acc2", RefreshToken: "ref2"}, nil
		},
	})

	if _, err := srv.Login(context.Background(), &userpb.LoginRequest{Phone: "+998901234567", Password: "bad"}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("expected Unauthenticated, got %v", status.Code(err))
	}

	loginResp, err := srv.Login(context.Background(), &userpb.LoginRequest{Phone: "+998901234567", Password: "ok"})
	if err != nil || loginResp.GetAccessToken() != "acc" {
		t.Fatalf("Login() failed: resp=%v err=%v", loginResp, err)
	}

	if _, err := srv.Refresh(context.Background(), &userpb.RefreshRequest{RefreshToken: "revoked"}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("expected Unauthenticated on revoked token, got %v", status.Code(err))
	}
}

func TestUserGRPCServer_GetAndUpdateRole(t *testing.T) {
	uid := uuid.New()
	srv := v1.NewUserGRPCServer(&mockUserService{
		getByIDFn: func(_ context.Context, id uuid.UUID) (*user.UserOutputDTO, error) {
			if id != uid {
				return nil, domain.ErrNotFound
			}
			return &user.UserOutputDTO{ID: uid, Phone: "+998901234567", Role: "user", CreatedAt: time.Now()}, nil
		},
		updateRoleFn: func(_ context.Context, userID uuid.UUID, role domain.Role) (*user.UserOutputDTO, error) {
			if !role.IsValid() {
				return nil, errors.Join(domain.ErrInvalidInput, errors.New("bad role"))
			}
			return &user.UserOutputDTO{ID: userID, Phone: "+998901234567", Role: string(role), CreatedAt: time.Now()}, nil
		},
	})

	if _, err := srv.GetUser(context.Background(), &userpb.GetUserRequest{Id: "bad-uuid"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument, got %v", status.Code(err))
	}
	if _, err := srv.GetUser(context.Background(), &userpb.GetUserRequest{Id: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Errorf("expected NotFound, got %v", status.Code(err))
	}

	got, err := srv.GetUser(context.Background(), &userpb.GetUserRequest{Id: uid.String()})
	if err != nil || got.GetUser().GetId() != uid.String() {
		t.Fatalf("GetUser() failed: %v", err)
	}

	updated, err := srv.UpdateUserRole(context.Background(), &userpb.UpdateUserRoleRequest{UserId: uid.String(), Role: "artist"})
	if err != nil || updated.GetUser().GetRole() != "artist" {
		t.Fatalf("UpdateUserRole() failed: %v", err)
	}
}
