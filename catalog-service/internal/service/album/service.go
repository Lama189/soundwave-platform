package album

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
	albums  AlbumRepository
	artists ArtistRepository
	logger  *slog.Logger
}

func NewService(albums AlbumRepository, artists ArtistRepository, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		albums:  albums,
		artists: artists,
		logger:  logger,
	}
}

func (s *Service) Create(ctx context.Context, currentUserID uuid.UUID, dto CreateAlbumDTO) (_ *AlbumOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "create", start, err)
	}()

	artist, err := s.artists.GetByID(ctx, dto.ArtistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found for album creation", slog.String("artist_id", dto.ArtistID.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get artist for album creation", slog.String("artist_id", dto.ArtistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get artist by id %s: %w", dto.ArtistID, err)
	}

	if artist.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized album creation attempt",
			slog.String("artist_id", dto.ArtistID.String()),
			slog.String("user_id", currentUserID.String()),
		)
		return nil, domain.ErrNotArtistOwner
	}

	newAlbum, err := domain.NewAlbum(
		dto.ArtistID,
		dto.Title,
		dto.Description,
		dto.CoverKey,
		dto.Price,
		dto.Currency,
	)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid album input", slog.String("artist_id", dto.ArtistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("create album: %w", err)
	}

	if err := s.albums.Create(ctx, newAlbum); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			s.logger.WarnContext(ctx, "album creation conflict", slog.String("artist_id", dto.ArtistID.String()))
			return nil, domain.ErrAlreadyExists
		}
		s.logger.ErrorContext(ctx, "failed to save album", slog.String("artist_id", dto.ArtistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save album: %w", err)
	}

	s.logger.InfoContext(ctx, "album created",
		slog.String("album_id", newAlbum.ID.String()),
		slog.String("artist_id", dto.ArtistID.String()),
	)

	return toOutputDTO(newAlbum), nil
}

func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (_ *AlbumOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "get_by_id", start, err)
	}()

	a, err := s.albums.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "album not found", slog.String("album_id", id.String()))
			return nil, domain.ErrAlbumNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get album by id", slog.String("album_id", id.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get album by id: %s: %w", id, err)
	}

	return toOutputDTO(a), nil
}

func (s *Service) GetByIDs(ctx context.Context, ids []uuid.UUID) (_ []*AlbumOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "get_by_ids", start, err)
	}()

	if len(ids) == 0 {
		return []*AlbumOutputDTO{}, nil
	}

	albums, err := s.albums.GetByIDs(ctx, ids)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get albums by ids", slog.Int("count", len(ids)), slog.Any("error", err))
		return nil, fmt.Errorf("get albums by ids: %w", err)
	}

	return toOutputDTOList(albums), nil
}

func (s *Service) GetByArtistID(ctx context.Context, artistID uuid.UUID, limit, offset int) (_ []*AlbumOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "get_by_artist_id", start, err)
	}()

	if _, err := s.artists.GetByID(ctx, artistID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "artist not found for albums list", slog.String("artist_id", artistID.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to check artist exists", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("check artist exists %s: %w", artistID, err)
	}

	albums, err := s.albums.GetByArtistID(ctx, artistID, limit, offset)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get albums by artist id", slog.String("artist_id", artistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get albums by artist id %s: %w", artistID, err)
	}

	return toOutputDTOList(albums), nil
}

func (s *Service) Update(ctx context.Context, currentUserID, albumID uuid.UUID, dto UpdateAlbumDTO) (_ *AlbumOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "update", start, err)
	}()

	album, err := s.albums.GetByID(ctx, albumID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "album not found for update", slog.String("album_id", albumID.String()))
			return nil, domain.ErrAlbumNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find album for update", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("find album for update: %w", err)
	}

	artist, err := s.artists.GetByID(ctx, album.ArtistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "album artist not found", slog.String("album_id", albumID.String()), slog.String("artist_id", album.ArtistID.String()))
			return nil, domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find album artist", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("find album artist: %w", err)
	}

	if artist.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized album update attempt", slog.String("album_id", albumID.String()), slog.String("user_id", currentUserID.String()))
		return nil, domain.ErrNotAlbumOwner
	}

	if err := album.Update(dto.Title, dto.Description, dto.CoverKey, dto.Price, dto.Currency); err != nil {
		s.logger.WarnContext(ctx, "invalid album update input", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("update album entity: %w", err)
	}

	if err := s.albums.Update(ctx, album); err != nil {
		s.logger.ErrorContext(ctx, "failed to save updated album", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save updated album: %w", err)
	}

	s.logger.InfoContext(ctx, "album updated",
		slog.String("album_id", albumID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return toOutputDTO(album), nil
}

func (s *Service) Delete(ctx context.Context, currentUserID, albumID uuid.UUID) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("album", "delete", start, err)
	}()

	album, err := s.albums.GetByID(ctx, albumID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "album not found for delete", slog.String("album_id", albumID.String()))
			return domain.ErrAlbumNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find album for delete", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return fmt.Errorf("find album for delete: %w", err)
	}

	artist, err := s.artists.GetByID(ctx, album.ArtistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "album artist not found for delete", slog.String("album_id", albumID.String()))
			return domain.ErrArtistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find album artist for delete", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return fmt.Errorf("find album artist: %w", err)
	}

	if artist.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized album delete attempt", slog.String("album_id", albumID.String()), slog.String("user_id", currentUserID.String()))
		return domain.ErrNotAlbumOwner
	}

	if err := s.albums.Delete(ctx, albumID); err != nil {
		s.logger.ErrorContext(ctx, "failed to delete album", slog.String("album_id", albumID.String()), slog.Any("error", err))
		return fmt.Errorf("delete album: %w", err)
	}

	s.logger.InfoContext(ctx, "album deleted",
		slog.String("album_id", albumID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return nil
}
