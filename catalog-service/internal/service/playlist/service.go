package playlist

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
	playlists PlaylistRepository
	tracks    TrackRepository
	access    AccessChecker
	logger    *slog.Logger
}

func NewService(playlists PlaylistRepository, tracks TrackRepository, access AccessChecker, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		playlists: playlists,
		tracks:    tracks,
		access:    access,
		logger:    logger,
	}
}

func (s *Service) Create(ctx context.Context, userID uuid.UUID, dto CreatePlaylistDTO) (_ *PlaylistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "create", start, err)
	}()

	newPlaylist, err := domain.NewPlaylist(userID, dto.Title, dto.Description, dto.IsPrivate)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid playlist input", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("create playlist: %w", err)
	}

	if err := s.playlists.Create(ctx, newPlaylist); err != nil {
		s.logger.ErrorContext(ctx, "failed to save playlist", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save playlist: %w", err)
	}

	s.logger.InfoContext(ctx, "playlist created",
		slog.String("playlist_id", newPlaylist.ID.String()),
		slog.String("user_id", userID.String()),
	)

	return toOutputDTO(newPlaylist), nil
}

func (s *Service) GetByID(ctx context.Context, currentUserID *uuid.UUID, playlistID uuid.UUID) (_ *PlaylistWithTracksDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "get_by_id", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found", slog.String("playlist_id", playlistID.String()))
			return nil, domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to get playlist by id", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get playlist by id %s: %w", playlistID, err)
	}

	if p.IsPrivate {
		if currentUserID == nil || *currentUserID != p.UserID {
			s.logger.WarnContext(ctx, "unauthorized private playlist access", slog.String("playlist_id", playlistID.String()))
			return nil, domain.ErrPrivatePlaylistAccess
		}
	}

	playlistTracks, err := s.playlists.GetTracks(ctx, playlistID)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get playlist tracks", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get playlist tracks for %s: %w", playlistID, err)
	}

	if len(playlistTracks) == 0 {
		return &PlaylistWithTracksDTO{
			Playlist: *toOutputDTO(p),
			Tracks:   []PlaylistTrackItemDTO{},
		}, nil
	}

	trackIDs := make([]uuid.UUID, 0, len(playlistTracks))
	for _, pt := range playlistTracks {
		trackIDs = append(trackIDs, pt.TrackID)
	}

	tracks, err := s.tracks.GetByIDs(ctx, trackIDs)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get tracks for playlist", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get tracks by ids: %w", err)
	}

	trackMap := make(map[uuid.UUID]*domain.Track, len(tracks))
	for _, t := range tracks {
		trackMap[t.ID] = t
	}

	items := make([]PlaylistTrackItemDTO, 0, len(playlistTracks))
	for _, pt := range playlistTracks {
		t, ok := trackMap[pt.TrackID]
		if !ok {
			continue
		}
		items = append(items, PlaylistTrackItemDTO{
			TrackID:  pt.TrackID,
			Position: pt.Position,
			AddedAt:  pt.AddedAt,
			Title:    t.Title,
			ArtistID: t.ArtistID,
			Duration: t.Duration,
			CoverKey: t.CoverKey,
			Status:   string(t.Status),
		})
	}

	return &PlaylistWithTracksDTO{
		Playlist: *toOutputDTO(p),
		Tracks:   items,
	}, nil
}

func (s *Service) GetMyPlaylists(ctx context.Context, userID uuid.UUID, limit, offset int) (_ []*PlaylistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "get_my_playlists", start, err)
	}()

	playlists, err := s.playlists.GetByUserID(ctx, userID, limit, offset)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get playlists for user", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get playlists for user %s: %w", userID, err)
	}

	return toOutputDTOList(playlists), nil
}

func (s *Service) AddTrack(ctx context.Context, currentUserID, playlistID, trackID uuid.UUID, position int) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "add_track", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found for add track", slog.String("playlist_id", playlistID.String()))
			return domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find playlist for add track", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return fmt.Errorf("find playlist %s: %w", playlistID, err)
	}

	if p.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized playlist add track attempt", slog.String("playlist_id", playlistID.String()), slog.String("user_id", currentUserID.String()))
		return domain.ErrNotPlaylistOwner
	}

	t, err := s.tracks.GetByID(ctx, trackID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "track not found for playlist", slog.String("track_id", trackID.String()))
			return domain.ErrTrackNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find track for playlist", slog.String("track_id", trackID.String()), slog.Any("error", err))
		return fmt.Errorf("find track %s: %w", trackID, err)
	}

	if t.Status != domain.TrackStatusReady {
		s.logger.WarnContext(ctx, "track not ready for playlist", slog.String("track_id", trackID.String()))
		return domain.ErrTrackNotReady
	}

	if s.access != nil {
		hasAccess, err := s.access.HasTrackAccess(ctx, &currentUserID, trackID)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to check track access for playlist", slog.String("track_id", trackID.String()), slog.Any("error", err))
			return fmt.Errorf("check track access for playlist: %w", err)
		}
		if !hasAccess {
			s.logger.WarnContext(ctx, "track not purchased for playlist", slog.String("track_id", trackID.String()), slog.String("user_id", currentUserID.String()))
			return domain.ErrTrackNotPurchased
		}
	}

	if err := s.playlists.AddTrack(ctx, playlistID, trackID, position); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			s.logger.WarnContext(ctx, "track already in playlist", slog.String("playlist_id", playlistID.String()), slog.String("track_id", trackID.String()))
			return domain.ErrTrackAlreadyInPlaylist
		}
		s.logger.ErrorContext(ctx, "failed to add track to playlist", slog.String("playlist_id", playlistID.String()), slog.String("track_id", trackID.String()), slog.Any("error", err))
		return fmt.Errorf("add track to playlist: %w", err)
	}

	s.logger.InfoContext(ctx, "track added to playlist",
		slog.String("playlist_id", playlistID.String()),
		slog.String("track_id", trackID.String()),
	)

	return nil
}

func (s *Service) RemoveTrack(ctx context.Context, currentUserID, playlistID, trackID uuid.UUID) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "remove_track", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found for remove track", slog.String("playlist_id", playlistID.String()))
			return domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find playlist for remove track", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return fmt.Errorf("find playlist %s: %w", playlistID, err)
	}

	if p.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized playlist remove track attempt", slog.String("playlist_id", playlistID.String()), slog.String("user_id", currentUserID.String()))
		return domain.ErrNotPlaylistOwner
	}

	if err := s.playlists.RemoveTrack(ctx, playlistID, trackID); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrTrackNotInPlaylist) {
			s.logger.WarnContext(ctx, "track not in playlist", slog.String("playlist_id", playlistID.String()), slog.String("track_id", trackID.String()))
			return domain.ErrTrackNotInPlaylist
		}
		s.logger.ErrorContext(ctx, "failed to remove track from playlist", slog.String("playlist_id", playlistID.String()), slog.String("track_id", trackID.String()), slog.Any("error", err))
		return fmt.Errorf("remove track from playlist: %w", err)
	}

	s.logger.InfoContext(ctx, "track removed from playlist",
		slog.String("playlist_id", playlistID.String()),
		slog.String("track_id", trackID.String()),
	)

	return nil
}

func (s *Service) ChangeTrackPosition(ctx context.Context, currentUserID, playlistID, trackID uuid.UUID, newPosition int) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "change_track_position", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found for change position", slog.String("playlist_id", playlistID.String()))
			return domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find playlist for change position", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return fmt.Errorf("find playlist %s: %w", playlistID, err)
	}

	if p.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized playlist change position attempt", slog.String("playlist_id", playlistID.String()), slog.String("user_id", currentUserID.String()))
		return domain.ErrNotPlaylistOwner
	}

	if err := s.playlists.ChangeTrackPosition(ctx, playlistID, trackID, newPosition); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrTrackNotInPlaylist) {
			return domain.ErrTrackNotInPlaylist
		}
		s.logger.ErrorContext(ctx, "failed to change track position", slog.String("playlist_id", playlistID.String()), slog.String("track_id", trackID.String()), slog.Any("error", err))
		return fmt.Errorf("change track position in playlist: %w", err)
	}

	return nil
}

func (s *Service) Update(ctx context.Context, currentUserID, playlistID uuid.UUID, dto UpdatePlaylistDTO) (_ *PlaylistOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "update", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found for update", slog.String("playlist_id", playlistID.String()))
			return nil, domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find playlist for update", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("find playlist for update %s: %w", playlistID, err)
	}

	if p.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized playlist update attempt", slog.String("playlist_id", playlistID.String()), slog.String("user_id", currentUserID.String()))
		return nil, domain.ErrNotPlaylistOwner
	}

	if err := p.Update(dto.Title, dto.Description, dto.IsPrivate); err != nil {
		s.logger.WarnContext(ctx, "invalid playlist update input", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("update playlist entity: %w", err)
	}

	if err := s.playlists.Update(ctx, p); err != nil {
		s.logger.ErrorContext(ctx, "failed to save updated playlist", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save updated playlist: %w", err)
	}

	s.logger.InfoContext(ctx, "playlist updated",
		slog.String("playlist_id", playlistID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return toOutputDTO(p), nil
}

func (s *Service) Delete(ctx context.Context, currentUserID, playlistID uuid.UUID) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("playlist", "delete", start, err)
	}()

	p, err := s.playlists.GetByID(ctx, playlistID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.logger.WarnContext(ctx, "playlist not found for delete", slog.String("playlist_id", playlistID.String()))
			return domain.ErrPlaylistNotFound
		}
		s.logger.ErrorContext(ctx, "failed to find playlist for delete", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return fmt.Errorf("find playlist for delete %s: %w", playlistID, err)
	}

	if p.UserID != currentUserID {
		s.logger.WarnContext(ctx, "unauthorized playlist delete attempt", slog.String("playlist_id", playlistID.String()), slog.String("user_id", currentUserID.String()))
		return domain.ErrNotPlaylistOwner
	}

	if err := s.playlists.Delete(ctx, playlistID); err != nil {
		s.logger.ErrorContext(ctx, "failed to delete playlist", slog.String("playlist_id", playlistID.String()), slog.Any("error", err))
		return fmt.Errorf("delete playlist: %w", err)
	}

	s.logger.InfoContext(ctx, "playlist deleted",
		slog.String("playlist_id", playlistID.String()),
		slog.String("user_id", currentUserID.String()),
	)

	return nil
}
