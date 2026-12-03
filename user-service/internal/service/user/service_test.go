package user_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Lama189/soundwave-platform/user-service/internal/domain"
	"github.com/Lama189/soundwave-platform/user-service/internal/service/user"
	"github.com/google/uuid"
)

type mockUserRepo struct {
	usersByID    map[uuid.UUID]*domain.User
	usersByPhone map[string]*domain.User
	createErr    error
	updateErr    error
}

func newMockUserRepo() *mockUserRepo {
	return &mockUserRepo{
		usersByID:    make(map[uuid.UUID]*domain.User),
		usersByPhone: make(map[string]*domain.User),
	}
}

func (m *mockUserRepo) Create(_ context.Context, u *domain.User) error {
	if m.createErr != nil {
		return m.createErr
	}
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	m.usersByID[u.ID] = u
	m.usersByPhone[u.Phone] = u
	return nil
}

func (m *mockUserRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.User, error) {
	u, ok := m.usersByID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return u, nil
}

func (m *mockUserRepo) GetByPhone(_ context.Context, phone string) (*domain.User, error) {
	u, ok := m.usersByPhone[phone]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return u, nil
}

func (m *mockUserRepo) Update(_ context.Context, u *domain.User) error {
	if m.updateErr != nil {
		return m.updateErr
	}
	m.usersByID[u.ID] = u
	m.usersByPhone[u.Phone] = u
	return nil
}

func (m *mockUserRepo) Delete(_ context.Context, id uuid.UUID) error {
	delete(m.usersByID, id)
	return nil
}

type mockHasher struct {
	hashErr error
}

func (m *mockHasher) Hash(password string) (string, error) {
	if m.hashErr != nil {
		return "", m.hashErr
	}
	return "hashed:" + password, nil
}

func (m *mockHasher) Compare(password, hash string) bool {
	return hash == "hashed:"+password
}

type mockTokenManager struct {
	verifyPayload *user.TokenPayload
	verifyErr     error
}

func (m *mockTokenManager) GenerateTokenPair(payload user.TokenPayload) (string, string, error) {
	return "access:" + payload.UserID.String(), "refresh:" + payload.UserID.String(), nil
}

func (m *mockTokenManager) VerifyToken(_ string, _ string) (*user.TokenPayload, error) {
	if m.verifyErr != nil {
		return nil, m.verifyErr
	}
	return m.verifyPayload, nil
}

type mockCache struct {
	users         map[uuid.UUID]*domain.User
	refreshTokens map[uuid.UUID]string
	setErr        error
	deletedIDs    []uuid.UUID
}

func newMockCache() *mockCache {
	return &mockCache{
		users:         make(map[uuid.UUID]*domain.User),
		refreshTokens: make(map[uuid.UUID]string),
	}
}

func (m *mockCache) Set(_ context.Context, u *domain.User) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.users[u.ID] = u
	return nil
}

func (m *mockCache) Get(_ context.Context, id uuid.UUID) (*domain.User, error) {
	u, ok := m.users[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return u, nil
}

func (m *mockCache) Delete(_ context.Context, id uuid.UUID) error {
	delete(m.users, id)
	m.deletedIDs = append(m.deletedIDs, id)
	return nil
}

func (m *mockCache) SetRefreshToken(_ context.Context, userID uuid.UUID, token string) error {
	m.refreshTokens[userID] = token
	return nil
}

func (m *mockCache) GetRefreshToken(_ context.Context, userID uuid.UUID) (string, error) {
	t, ok := m.refreshTokens[userID]
	if !ok {
		return "", domain.ErrNotFound
	}
	return t, nil
}

func (m *mockCache) DeleteRefreshToken(_ context.Context, userID uuid.UUID) error {
	delete(m.refreshTokens, userID)
	return nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestService_CreateAndLogin(t *testing.T) {
	repo := newMockUserRepo()
	cache := newMockCache()
	svc := user.NewService(repo, cache, &mockHasher{}, &mockTokenManager{}, discardLogger())

	created, err := svc.Create(context.Background(), user.CreateUserDTO{
		Phone:    "+998901234567",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.Phone != "+998901234567" || created.Role != "user" {
		t.Fatalf("unexpected user DTO: %+v", created)
	}

	loggedIn, err := svc.Login(context.Background(), "+998901234567", "secret")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loggedIn.Tokens.AccessToken == "" || loggedIn.Tokens.RefreshToken == "" {
		t.Fatal("expected non-empty token pair")
	}
	if cache.refreshTokens[created.ID] != loggedIn.Tokens.RefreshToken {
		t.Error("expected refresh token to be cached")
	}

	if _, err := svc.Login(context.Background(), "+998901234567", "wrong"); !errors.Is(err, user.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
	if _, err := svc.Login(context.Background(), "+998999999999", "secret"); !errors.Is(err, user.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials for unknown phone, got %v", err)
	}
}

func TestService_Refresh(t *testing.T) {
	repo := newMockUserRepo()
	cache := newMockCache()
	uid := uuid.New()
	u := domain.RestoreUser(uid, "+998901234567", "hashed:secret", domain.RoleUser, time.Now(), time.Now())
	repo.usersByID[uid] = u
	cache.refreshTokens[uid] = "valid-refresh"

	tm := &mockTokenManager{verifyPayload: &user.TokenPayload{UserID: uid, Role: "user"}}
	svc := user.NewService(repo, cache, &mockHasher{}, tm, discardLogger())

	tokens, err := svc.Refresh(context.Background(), "valid-refresh")
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatal("expected refreshed tokens")
	}

	if _, err := svc.Refresh(context.Background(), "stale-refresh"); !errors.Is(err, user.ErrTokenRevoked) {
		t.Errorf("expected ErrTokenRevoked, got %v", err)
	}
}

func TestService_GetByID_And_UpdateRole(t *testing.T) {
	repo := newMockUserRepo()
	cache := newMockCache()
	uid := uuid.New()
	u := domain.RestoreUser(uid, "+998901234567", "hashed:secret", domain.RoleUser, time.Now(), time.Now())
	repo.usersByID[uid] = u

	svc := user.NewService(repo, cache, &mockHasher{}, &mockTokenManager{}, discardLogger())

	got, err := svc.GetByID(context.Background(), uid)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if got.ID != uid {
		t.Errorf("expected ID %s, got %s", uid, got.ID)
	}
	if _, cached := cache.users[uid]; !cached {
		t.Error("expected user to be populated in cache")
	}

	delete(repo.usersByID, uid)
	fromCache, err := svc.GetByID(context.Background(), uid)
	if err != nil {
		t.Fatalf("GetByID(cached) error = %v", err)
	}
	if fromCache.ID != uid {
		t.Errorf("expected cached ID %s, got %s", uid, fromCache.ID)
	}

	repo.usersByID[uid] = u
	updated, err := svc.UpdateRole(context.Background(), uid, domain.RoleArtist)
	if err != nil {
		t.Fatalf("UpdateRole() error = %v", err)
	}
	if updated.Role != string(domain.RoleArtist) {
		t.Errorf("expected role artist, got %s", updated.Role)
	}
	if len(cache.deletedIDs) != 1 || cache.deletedIDs[0] != uid {
		t.Error("expected user cache to be invalidated after role update")
	}
}
