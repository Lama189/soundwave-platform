package history

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/metrics"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/track"
	"github.com/google/uuid"
)

type Service struct {
	history ListeningHistoryRepository
	tracks  TrackRepository
	logger  *slog.Logger
}

func NewService(history ListeningHistoryRepository, tracks TrackRepository, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		history: history,
		tracks:  tracks,
		logger:  logger,
	}
}

func (s *Service) RecordPlayback(ctx context.Context, userID, trackID uuid.UUID, completed bool) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("history", "record_playback", start, err)
	}()

	record, err := domain.NewListeningHistory(userID, trackID, completed)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid listening history input",
			slog.String("user_id", userID.String()),
			slog.String("track_id", trackID.String()),
			slog.Any("error", err),
		)
		return fmt.Errorf("create listening history: %w", err)
	}

	if err := s.history.Record(ctx, record); err != nil {
		s.logger.ErrorContext(ctx, "failed to record listening history",
			slog.String("user_id", userID.String()),
			slog.String("track_id", trackID.String()),
			slog.Any("error", err),
		)
		return fmt.Errorf("record history: %w", err)
	}

	s.logger.DebugContext(ctx, "playback recorded",
		slog.String("user_id", userID.String()),
		slog.String("track_id", trackID.String()),
		slog.Bool("completed", completed),
	)

	return nil
}

func (s *Service) GetHistory(ctx context.Context, userID uuid.UUID, limit, offset int) (_ []*HistoryItemDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("history", "get_history", start, err)
	}()

	historyRecords, err := s.history.GetByUserID(ctx, userID, limit, offset)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get listening history", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get history for user %s: %w", userID, err)
	}

	if len(historyRecords) == 0 {
		return []*HistoryItemDTO{}, nil
	}

	trackIDs := make([]uuid.UUID, 0, len(historyRecords))
	for _, h := range historyRecords {
		trackIDs = append(trackIDs, h.TrackID)
	}

	tracks, err := s.tracks.GetByIDs(ctx, trackIDs)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get tracks for history", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get tracks for history: %w", err)
	}

	trackMap := make(map[uuid.UUID]*domain.Track, len(tracks))
	for _, t := range tracks {
		trackMap[t.ID] = t
	}

	items := make([]*HistoryItemDTO, 0, len(historyRecords))
	for _, h := range historyRecords {
		t, ok := trackMap[h.TrackID]
		if !ok {
			continue
		}
		items = append(items, &HistoryItemDTO{
			ID:         h.ID,
			UserID:     h.UserID,
			TrackID:    h.TrackID,
			ListenedAt: h.ListenedAt,
			Completed:  h.Completed,
			TrackTitle: t.Title,
			ArtistID:   t.ArtistID,
			Duration:   t.Duration,
			CoverKey:   t.CoverKey,
		})
	}

	return items, nil
}

func (s *Service) GetRecentlyPlayed(ctx context.Context, userID uuid.UUID, limit int) (_ []*track.TrackOutputDTO, err error) {
	start := time.Now()
	defer func() {
		metrics.ObserveCatalogOperation("history", "get_recently_played", start, err)
	}()

	trackIDs, err := s.history.GetRecentlyPlayedTrackIDs(ctx, userID, limit)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get recently played track ids", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get recently played track ids: %w", err)
	}

	if len(trackIDs) == 0 {
		return []*track.TrackOutputDTO{}, nil
	}

	tracks, err := s.tracks.GetByIDs(ctx, trackIDs)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get tracks by ids", slog.String("user_id", userID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("get tracks by ids: %w", err)
	}

	trackMap := make(map[uuid.UUID]*domain.Track, len(tracks))
	for _, t := range tracks {
		trackMap[t.ID] = t
	}

	result := make([]*track.TrackOutputDTO, 0, len(trackIDs))
	for _, id := range trackIDs {
		if t, ok := trackMap[id]; ok {
			result = append(result, &track.TrackOutputDTO{
				ID:         t.ID,
				ArtistID:   t.ArtistID,
				AlbumID:    t.AlbumID,
				Title:      t.Title,
				Duration:   t.Duration,
				CoverKey:   t.CoverKey,
				FileKey:    t.FileKey,
				PreviewKey: t.PreviewKey,
				Status:     string(t.Status),
				CreatedAt:  t.CreatedAt,
				UpdatedAt:  t.UpdatedAt,
			})
		}
	}

	return result, nil
}
