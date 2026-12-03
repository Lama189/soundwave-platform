package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Lama189/soundwave-platform/user-service/internal/domain"
	"github.com/Lama189/soundwave-platform/user-service/internal/metrics"
	"github.com/google/uuid"
)

type Service struct {
	repo   UserRepository
	cache  UserCacheRepository
	hasher PasswordHasher
	jwt    TokenManager
	logger *slog.Logger
}

func NewService(
	repo UserRepository,
	cache UserCacheRepository,
	hasher PasswordHasher,
	jwt TokenManager,
	logger *slog.Logger,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}

	return &Service{
		repo:   repo,
		cache:  cache,
		hasher: hasher,
		jwt:    jwt,
		logger: logger,
	}
}

func (s *Service) Create(ctx context.Context, dto CreateUserDTO) (_ *UserOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveUserOperation("create", start, err)
	}()

	passwordHash, err := s.hasher.Hash(dto.Password)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to hash password", slog.Any("error", err))
		return nil, fmt.Errorf("hash password: %w", err)
	}

	newUser, err := domain.NewUser(dto.Phone, passwordHash)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid user input on create", slog.Any("error", err))
		return nil, fmt.Errorf("create user: %w", err)
	}

	if err := s.repo.Create(ctx, newUser); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			s.logger.WarnContext(ctx, "user creation conflict", slog.Any("error", err))
		} else {
			s.logger.ErrorContext(ctx, "failed to save user", slog.Any("error", err))
		}
		return nil, fmt.Errorf("save user: %w", err)
	}

	s.logger.InfoContext(ctx, "user created",
		slog.String("user_id", newUser.ID.String()),
		slog.String("role", string(newUser.Role)),
	)

	return toOutputDTO(newUser), nil
}

func (s *Service) Login(ctx context.Context, phone, password string) (_ *UserWithTokensOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveUserOperation("login", start, err)
	}()

	u, err := s.repo.GetByPhone(ctx, phone)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "login failed: user not found")
			return nil, ErrInvalidCredentials
		}

		s.logger.ErrorContext(ctx, "failed to get user by phone", slog.Any("error", err))
		return nil, fmt.Errorf("get user by phone: %w", err)
	}

	if !s.hasher.Compare(password, u.PasswordHash) {
		s.logger.WarnContext(ctx, "login failed: invalid password",
			slog.String("user_id", u.ID.String()),
		)
		return nil, ErrInvalidCredentials
	}

	payload := TokenPayload{
		UserID: u.ID,
		Role:   string(u.Role),
	}

	accessToken, refreshToken, err := s.jwt.GenerateTokenPair(payload)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to generate token pair",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("generate tokens: %w", err)
	}

	if err := s.cache.SetRefreshToken(ctx, u.ID, refreshToken); err != nil {
		metrics.RecordCacheOperation("set_refresh_token", "error")
		s.logger.ErrorContext(ctx, "failed to save session to cache",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("save session to cache: %w", err)
	}
	metrics.RecordCacheOperation("set_refresh_token", "ok")

	s.logger.InfoContext(ctx, "user logged in",
		slog.String("user_id", u.ID.String()),
	)

	return toUserWithTokensOutputDTO(u, accessToken, refreshToken), nil
}

func (s *Service) Refresh(ctx context.Context, refreshToken string) (_ *TokensOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveUserOperation("refresh", start, err)
	}()

	payload, err := s.jwt.VerifyToken(refreshToken, "refresh")
	if err != nil {
		s.logger.WarnContext(ctx, "refresh failed: invalid token", slog.Any("error", err))
		return nil, fmt.Errorf("verify refresh token: %w", err)
	}

	savedToken, err := s.cache.GetRefreshToken(ctx, payload.UserID)
	if err != nil {
		metrics.RecordCacheOperation("get_refresh_token", "error")
		s.logger.WarnContext(ctx, "refresh failed: token not found in cache",
			slog.String("user_id", payload.UserID.String()),
			slog.Any("error", err),
		)
		return nil, ErrTokenRevoked
	}
	if savedToken != refreshToken {
		metrics.RecordCacheOperation("get_refresh_token", "miss")
		s.logger.WarnContext(ctx, "refresh failed: token mismatch",
			slog.String("user_id", payload.UserID.String()),
		)
		return nil, ErrTokenRevoked
	}
	metrics.RecordCacheOperation("get_refresh_token", "hit")

	u, err := s.repo.GetByID(ctx, payload.UserID)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to find user for token refresh",
			slog.String("user_id", payload.UserID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("find user for token refresh: %w", err)
	}

	newPayload := TokenPayload{
		UserID: u.ID,
		Role:   string(u.Role),
	}

	newAccessToken, newRefreshToken, err := s.jwt.GenerateTokenPair(newPayload)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to generate token pair on refresh",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("generate tokens: %w", err)
	}

	if err := s.cache.SetRefreshToken(ctx, u.ID, newRefreshToken); err != nil {
		metrics.RecordCacheOperation("set_refresh_token", "error")
		s.logger.ErrorContext(ctx, "failed to save refreshed session to cache",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("save session to cache: %w", err)
	}
	metrics.RecordCacheOperation("set_refresh_token", "ok")

	s.logger.InfoContext(ctx, "tokens refreshed",
		slog.String("user_id", u.ID.String()),
	)

	return toTokensOutputDTO(newAccessToken, newRefreshToken), nil
}

func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (_ *UserOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveUserOperation("get_by_id", start, err)
	}()

	cachedUser, cacheErr := s.cache.Get(ctx, id)
	if cacheErr == nil && cachedUser != nil {
		metrics.RecordCacheOperation("get_user", "hit")
		s.logger.DebugContext(ctx, "user cache hit", slog.String("user_id", id.String()))
		return toOutputDTO(cachedUser), nil
	}
	if cacheErr != nil {
		metrics.RecordCacheOperation("get_user", "error")
		s.logger.WarnContext(ctx, "failed to read user from cache",
			slog.String("user_id", id.String()),
			slog.Any("error", cacheErr),
		)
	} else {
		metrics.RecordCacheOperation("get_user", "miss")
		s.logger.DebugContext(ctx, "user cache miss", slog.String("user_id", id.String()))
	}

	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "user not found", slog.String("user_id", id.String()))
		} else {
			s.logger.ErrorContext(ctx, "failed to get user",
				slog.String("user_id", id.String()),
				slog.Any("error", err),
			)
		}
		return nil, fmt.Errorf("get user: %w", err)
	}

	if setErr := s.cache.Set(ctx, u); setErr != nil {
		metrics.RecordCacheOperation("set_user", "error")
		s.logger.WarnContext(ctx, "failed to cache user",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", setErr),
		)
	} else {
		metrics.RecordCacheOperation("set_user", "ok")
	}

	return toOutputDTO(u), nil
}

func (s *Service) UpdateRole(ctx context.Context, userID uuid.UUID, role domain.Role) (_ *UserOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveUserOperation("update_role", start, err)
	}()

	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "update role failed: user not found",
				slog.String("user_id", userID.String()),
			)
			return nil, domain.ErrNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get user for role update",
			slog.String("user_id", userID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("get user by id: %w", err)
	}

	if err := u.UpdateRole(role); err != nil {
		s.logger.WarnContext(ctx, "invalid role update",
			slog.String("user_id", userID.String()),
			slog.String("role", string(role)),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("update user role: %w", err)
	}

	if err := s.repo.Update(ctx, u); err != nil {
		s.logger.ErrorContext(ctx, "failed to save updated user role",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", err),
		)
		return nil, fmt.Errorf("save updated user: %w", err)
	}

	if delErr := s.cache.Delete(ctx, u.ID); delErr != nil {
		metrics.RecordCacheOperation("delete_user", "error")
		s.logger.WarnContext(ctx, "failed to invalidate user cache",
			slog.String("user_id", u.ID.String()),
			slog.Any("error", delErr),
		)
	} else {
		metrics.RecordCacheOperation("delete_user", "ok")
	}

	s.logger.InfoContext(ctx, "user role updated",
		slog.String("user_id", u.ID.String()),
		slog.String("role", string(u.Role)),
	)

	return toOutputDTO(u), nil
}
