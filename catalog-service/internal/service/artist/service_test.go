package artist_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/artist"
	"github.com/google/uuid"
)

type mockArtistRepo struct {
	byID     map[uuid.UUID]*domain.Artist
	byUserID map[uuid.UUID]*domain.Artist
}

func newMockArtistRepo() *mockArtistRepo {
	return &mockArtistRepo{
		byID:     make(map[uuid.UUID]*domain.Artist),
		byUserID: make(map[uuid.UUID]*domain.Artist),
	}
}

func (m *mockArtistRepo) Create(_ context.Context, a *domain.Artist) error {
	m.byID[a.ID] = a
	m.byUserID[a.UserID] = a
	return nil
}

func (m *mockArtistRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Artist, error) {
	a, ok := m.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a, nil
}

func (m *mockArtistRepo) GetByUserID(_ context.Context, userID uuid.UUID) (*domain.Artist, error) {
	a, ok := m.byUserID[userID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a, nil
}

func (m *mockArtistRepo) Update(_ context.Context, a *domain.Artist) error {
	m.byID[a.ID] = a
	m.byUserID[a.UserID] = a
	return nil
}

func (m *mockArtistRepo) Delete(_ context.Context, id uuid.UUID) error {
	if a, ok := m.byID[id]; ok {
		delete(m.byUserID, a.UserID)
		delete(m.byID, id)
	}
	return nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestArtistService_CRUD(t *testing.T) {
	repo := newMockArtistRepo()
	svc := artist.NewService(repo, discardLogger())
	userID := uuid.New()

	created, err := svc.Create(context.Background(), userID, artist.CreateArtistDTO{
		Name: "Lama",
		Bio:  "Electronic producer",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.Name != "Lama" {
		t.Errorf("expected name Lama, got %s", created.Name)
	}

	if _, err := svc.Create(context.Background(), userID, artist.CreateArtistDTO{Name: "Dup"}); !errors.Is(err, domain.ErrArtistAlreadyExists) {
		t.Errorf("expected ErrArtistAlreadyExists, got %v", err)
	}

	got, err := svc.GetByID(context.Background(), created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("GetByID() failed: %v", err)
	}

	gotByUser, err := svc.GetByUserID(context.Background(), userID)
	if err != nil || gotByUser.ID != created.ID {
		t.Fatalf("GetByUserID() failed: %v", err)
	}

	otherUser := uuid.New()
	if _, err := svc.Update(context.Background(), otherUser, created.ID, artist.UpdateArtistDTO{Name: "Hack"}); !errors.Is(err, domain.ErrNotArtistOwner) {
		t.Errorf("expected ErrNotArtistOwner, got %v", err)
	}

	updated, err := svc.Update(context.Background(), userID, created.ID, artist.UpdateArtistDTO{Name: "Lama Updated", Bio: "New bio"})
	if err != nil || updated.Name != "Lama Updated" {
		t.Fatalf("Update() failed: %v", err)
	}

	if err := svc.Delete(context.Background(), otherUser, created.ID); !errors.Is(err, domain.ErrNotArtistOwner) {
		t.Errorf("expected ErrNotArtistOwner on delete, got %v", err)
	}

	if err := svc.Delete(context.Background(), userID, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	if _, err := svc.GetByID(context.Background(), created.ID); !errors.Is(err, domain.ErrArtistNotFound) {
		t.Errorf("expected ErrArtistNotFound after delete, got %v", err)
	}
}
