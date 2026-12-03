package history_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/history"
	"github.com/google/uuid"
)

type mockHistoryRepo struct {
	records []*domain.ListeningHistory
}

func (m *mockHistoryRepo) Record(_ context.Context, h *domain.ListeningHistory) error {
	m.records = append(m.records, h)
	return nil
}

func (m *mockHistoryRepo) GetByUserID(_ context.Context, userID uuid.UUID, _, _ int) ([]*domain.ListeningHistory, error) {
	var res []*domain.ListeningHistory
	for _, r := range m.records {
		if r.UserID == userID {
			res = append(res, r)
		}
	}
	return res, nil
}

func (m *mockHistoryRepo) GetRecentlyPlayedTrackIDs(_ context.Context, userID uuid.UUID, _ int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, r := range m.records {
		if r.UserID == userID {
			ids = append(ids, r.TrackID)
		}
	}
	return ids, nil
}

type mockTrackRepo struct {
	tracks map[uuid.UUID]*domain.Track
}

func (m *mockTrackRepo) GetByIDs(_ context.Context, ids []uuid.UUID) ([]*domain.Track, error) {
	var res []*domain.Track
	for _, id := range ids {
		if t, ok := m.tracks[id]; ok {
			res = append(res, t)
		}
	}
	return res, nil
}

func TestHistoryService(t *testing.T) {
	userID := uuid.New()
	artistID := uuid.New()
	trk, err := domain.NewTrack(artistID, "Midnight", 0, domain.CurrencyUSD)
	if err != nil {
		t.Fatalf("NewTrack() error = %v", err)
	}
	trk.Duration = 180 * time.Second

	histRepo := &mockHistoryRepo{}
	trackRepo := &mockTrackRepo{tracks: map[uuid.UUID]*domain.Track{trk.ID: trk}}
	svc := history.NewService(histRepo, trackRepo, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err := svc.RecordPlayback(context.Background(), userID, trk.ID, true); err != nil {
		t.Fatalf("RecordPlayback() error = %v", err)
	}

	items, err := svc.GetHistory(context.Background(), userID, 10, 0)
	if err != nil || len(items) != 1 || items[0].TrackTitle != "Midnight" {
		t.Fatalf("GetHistory() unexpected: items=%+v err=%v", items, err)
	}

	recent, err := svc.GetRecentlyPlayed(context.Background(), userID, 10)
	if err != nil || len(recent) != 1 || recent[0].ID != trk.ID {
		t.Fatalf("GetRecentlyPlayed() unexpected: recent=%+v err=%v", recent, err)
	}
}
