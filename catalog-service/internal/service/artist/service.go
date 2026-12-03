package artist

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/metrics"
	"github.com/google/uuid"
)

type Service struct {
	repo   ArtistRepository
	logger *slog.Logger
}

func NewService(repo ArtistRepository, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		repo:   repo,
		logger: logger,
	}
}

func (s *Service) Create(ctx context.Context, userID uuid.UUID, dto CreateArtistDTO) (_ *ArtistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("artist", "create", start, err)
	}()

	existing, err := s.repo.GetByUserID(ctx, userID)
	if err == nil && existing != nil {
		s.logger.WarnContext(ctx, "artist already exists for user", slog.String("user_id", userID.String()))
		return nil, domain.ErrArtistAlreadyExists
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.logger.ErrorContext(ctx, "failed to check existing artist", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("check existing artist for user %s: %w", userID, err)
	}

	newArtist, err := domain.NewArtist(userID, dto.Name, dto.Bio)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid artist input", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("create artist: %w", err)
	}

	if err := s.repo.Create(ctx, newArtist); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			s.logger.WarnContext(ctx, "artist creation conflict", slog.String("user_id", userID.String()))
			return nil, domain.ErrArtistAlreadyExists
		}
		s.logger.ErrorContext(ctx, "failed to save artist", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save artist: %w", err)
	}

	s.logger.InfoContext(ctx, "artist created",
		slog.String("artist_id", newArtist.ID.String()),
		slog.String("user_id", userID.String()),
	)

	return toOutputDTO(newArtist), nil
}

func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (_ *ArtistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("artist", "get_by_id", start, err)
	}()

	a, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found", slog.String("artist_id", id.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get artist by id", slog.String("artist_id", id.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get artist by id %s: %w", id, err)
	}

	return toOutputDTO(a), nil
}

func (s *Service) GetByUserID(ctx context.Context, userID uuid.UUID) (_ *ArtistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("artist", "get_by_user_id", start, err)
	}()

	a, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found by user id", slog.String("user_id", userID.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get artist by user id", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get artist by user id %s: %w", userID, err)
	}

	return toOutputDTO(a), nil
}

func (s *Service) Update(ctx context.Context, currentUserID, artistID uuid.UUID, dto UpdateArtistDTO) (_ *ArtistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("artist", "update", start, err)
	}()

	a, err := s.repo.GetByID(ctx, artistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found for update", slog.String("artist_id", artistID.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find artist for update", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("find artist for update: %w", err)
	}

	if a.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized artist update attempt",
			slog.String("artist_id", artistID.String()),
			slog.String("user_id", currentUserID.String()),
		)
		return nil, domain.ErrNotArtistOwner
	}

	if err := a.Update(dto.Name, dto.Bio); err != nil {
		s.logger.WarnContext(ctx, "invalid artist update input", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("update artist entity: %w", err)
	}

	if err := s.repo.Update(ctx, a); err != nil {
		s.logger.ErrorContext(ctx, "failed to save updated artist", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save updated artist: %w", err)
	}

	s.logger.InfoContext(ctx, "artist updated",
		slog.String("artist_id", artistID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return toOutputDTO(a), nil
}

func (s *Service) Delete(ctx context.Context, currentUserID, artistID uuid.UUID) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("artist", "delete", start, err)
	}()

	a, err := s.repo.GetByID(ctx, artistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found for delete", slog.String("artist_id", artistID.String()))
			return domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find artist for delete", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return fmt.Errorf("find artist for delete: %w", err)
	}

	if a.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized artist delete attempt",
			slog.String("artist_id", artistID.String()),
			slog.String("user_id", currentUserID.String()),
		)
		return domain.ErrNotArtistOwner
	}

	if err := s.repo.Delete(ctx, artistID); err != nil {
		s.logger.ErrorContext(ctx, "failed to delete artist", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return fmt.Errorf("delete artist: %w", err)
	}

	s.logger.InfoContext(ctx, "artist deleted",
		slog.String("artist_id", artistID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return nil
}
