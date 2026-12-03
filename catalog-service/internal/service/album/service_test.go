package album_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/album"
	"github.com/google/uuid"
)

type mockAlbumRepo struct {
	byID map[uuid.UUID]*domain.Album
}

func newMockAlbumRepo() *mockAlbumRepo {
	return &mockAlbumRepo{byID: make(map[uuid.UUID]*domain.Album)}
}

func (m *mockAlbumRepo) Create(_ context.Context, a *domain.Album) error {
	m.byID[a.ID] = a
	return nil
}

func (m *mockAlbumRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Album, error) {
	a, ok := m.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a, nil
}

func (m *mockAlbumRepo) GetByArtistID(_ context.Context, artistID uuid.UUID, _, _ int) ([]*domain.Album, error) {
	var res []*domain.Album
	for _, a := range m.byID {
		if a.ArtistID == artistID {
			res = append(res, a)
		}
	}
	return res, nil
}

func (m *mockAlbumRepo) GetByIDs(_ context.Context, ids []uuid.UUID) ([]*domain.Album, error) {
	var res []*domain.Album
	for _, id := range ids {
		if a, ok := m.byID[id]; ok {
			res = append(res, a)
		}
	}
	return res, nil
}

func (m *mockAlbumRepo) Update(_ context.Context, a *domain.Album) error {
	m.byID[a.ID] = a
	return nil
}

func (m *mockAlbumRepo) Delete(_ context.Context, id uuid.UUID) error {
	delete(m.byID, id)
	return nil
}

type mockArtistRepo struct {
	byID map[uuid.UUID]*domain.Artist
}

func (m *mockArtistRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Artist, error) {
	a, ok := m.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestAlbumService_CRUD(t *testing.T) {
	albumRepo := newMockAlbumRepo()
	userID := uuid.New()
	artistEntity, err := domain.NewArtist(userID, "Artist", "Bio")
	if err != nil {
		t.Fatalf("NewArtist() error = %v", err)
	}
	artistEntity.ID = uuid.New()
	artistRepo := &mockArtistRepo{
		byID: map[uuid.UUID]*domain.Artist{artistEntity.ID: artistEntity},
	}

	svc := album.NewService(albumRepo, artistRepo, discardLogger())

	created, err := svc.Create(context.Background(), userID, album.CreateAlbumDTO{
		ArtistID:    artistEntity.ID,
		Title:       "Debut",
		Description: "First album",
		CoverKey:    "covers/1.jpg",
		Price:       999,
		Currency:    domain.CurrencyUSD,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if _, err := svc.Create(context.Background(), uuid.New(), album.CreateAlbumDTO{
		ArtistID: artistEntity.ID,
		Title:    "Unauthorized",
		Currency: domain.CurrencyUSD,
	}); !errors.Is(err, domain.ErrNotArtistOwner) {
		t.Errorf("expected ErrNotArtistOwner, got %v", err)
	}

	byID, err := svc.GetByID(context.Background(), created.ID)
	if err != nil || byID.Title != "Debut" {
		t.Fatalf("GetByID() failed: %v", err)
	}

	byIDs, err := svc.GetByIDs(context.Background(), []uuid.UUID{created.ID})
	if err != nil || len(byIDs) != 1 {
		t.Fatalf("GetByIDs() failed: len=%d err=%v", len(byIDs), err)
	}

	byArtist, err := svc.GetByArtistID(context.Background(), artistEntity.ID, 10, 0)
	if err != nil || len(byArtist) != 1 {
		t.Fatalf("GetByArtistID() failed: len=%d err=%v", len(byArtist), err)
	}

	updated, err := svc.Update(context.Background(), userID, created.ID, album.UpdateAlbumDTO{
		Title:       "Debut Deluxe",
		Description: "Extended",
		CoverKey:    "covers/2.jpg",
		Price:       1299,
		Currency:    domain.CurrencyUSD,
	})
	if err != nil || updated.Title != "Debut Deluxe" {
		t.Fatalf("Update() failed: %v", err)
	}

	if err := svc.Delete(context.Background(), uuid.New(), created.ID); !errors.Is(err, domain.ErrNotAlbumOwner) {
		t.Errorf("expected ErrNotAlbumOwner, got %v", err)
	}

	if err := svc.Delete(context.Background(), userID, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
}
