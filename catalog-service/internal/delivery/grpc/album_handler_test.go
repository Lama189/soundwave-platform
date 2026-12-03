package v1_test

import (
	"context"
	"testing"
	"time"

	v1 "github.com/Lama189/soundwave-platform/catalog-service/internal/delivery/grpc"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/album"
	catalogpb "github.com/Lama189/soundwave-platform/gen/go/catalog/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockAlbumService struct {
	createFn        func(ctx context.Context, currentUserID uuid.UUID, dto album.CreateAlbumDTO) (*album.AlbumOutputDTO, error)
	getByIDFn       func(ctx context.Context, id uuid.UUID) (*album.AlbumOutputDTO, error)
	getByArtistIDFn func(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]*album.AlbumOutputDTO, error)
	getByIDsFn      func(ctx context.Context, ids []uuid.UUID) ([]*album.AlbumOutputDTO, error)
	updateFn        func(ctx context.Context, currentUserID, albumID uuid.UUID, dto album.UpdateAlbumDTO) (*album.AlbumOutputDTO, error)
	deleteFn        func(ctx context.Context, currentUserID, albumID uuid.UUID) error
}

func (m *mockAlbumService) Create(ctx context.Context, currentUserID uuid.UUID, dto album.CreateAlbumDTO) (*album.AlbumOutputDTO, error) {
	return m.createFn(ctx, currentUserID, dto)
}
func (m *mockAlbumService) GetByID(ctx context.Context, id uuid.UUID) (*album.AlbumOutputDTO, error) {
	return m.getByIDFn(ctx, id)
}
func (m *mockAlbumService) GetByArtistID(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]*album.AlbumOutputDTO, error) {
	return m.getByArtistIDFn(ctx, artistID, limit, offset)
}
func (m *mockAlbumService) GetByIDs(ctx context.Context, ids []uuid.UUID) ([]*album.AlbumOutputDTO, error) {
	return m.getByIDsFn(ctx, ids)
}
func (m *mockAlbumService) Update(ctx context.Context, currentUserID, albumID uuid.UUID, dto album.UpdateAlbumDTO) (*album.AlbumOutputDTO, error) {
	return m.updateFn(ctx, currentUserID, albumID, dto)
}
func (m *mockAlbumService) Delete(ctx context.Context, currentUserID, albumID uuid.UUID) error {
	return m.deleteFn(ctx, currentUserID, albumID)
}

func TestAlbumGRPCServer(t *testing.T) {
	userID := uuid.New()
	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now().UTC()

	sample := &album.AlbumOutputDTO{
		ID: albumID, ArtistID: artistID, Title: "LP", Price: 500, Currency: "USD", CreatedAt: now, UpdatedAt: now,
	}

	srv := v1.NewAlbumGRPCServer(&mockAlbumService{
		createFn: func(_ context.Context, _ uuid.UUID, _ album.CreateAlbumDTO) (*album.AlbumOutputDTO, error) {
			return sample, nil
		},
		getByIDFn: func(_ context.Context, id uuid.UUID) (*album.AlbumOutputDTO, error) {
			if id != albumID {
				return nil, domain.ErrAlbumNotFound
			}
			return sample, nil
		},
		getByArtistIDFn: func(_ context.Context, _ uuid.UUID, _, _ int) ([]*album.AlbumOutputDTO, error) {
			return []*album.AlbumOutputDTO{sample}, nil
		},
		getByIDsFn: func(_ context.Context, _ []uuid.UUID) ([]*album.AlbumOutputDTO, error) {
			return []*album.AlbumOutputDTO{sample}, nil
		},
		updateFn: func(_ context.Context, _, _ uuid.UUID, _ album.UpdateAlbumDTO) (*album.AlbumOutputDTO, error) {
			return sample, nil
		},
		deleteFn: func(_ context.Context, _, _ uuid.UUID) error {
			return nil
		},
	})

	if _, err := srv.CreateAlbum(context.Background(), &catalogpb.CreateAlbumRequest{UserId: "bad"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument, got %v", status.Code(err))
	}

	created, err := srv.CreateAlbum(context.Background(), &catalogpb.CreateAlbumRequest{
		UserId: userID.String(), ArtistId: artistID.String(), Title: "LP", Price: 500, Currency: "USD",
	})
	if err != nil || created.GetAlbum().GetId() != albumID.String() {
		t.Fatalf("CreateAlbum() failed: %v", err)
	}

	if _, err := srv.GetAlbum(context.Background(), &catalogpb.GetAlbumRequest{AlbumId: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Errorf("expected NotFound, got %v", status.Code(err))
	}

	byArtist, err := srv.GetAlbumsByArtistId(context.Background(), &catalogpb.GetAlbumsByArtistIdRequest{ArtistId: artistID.String(), Limit: 10})
	if err != nil || len(byArtist.GetAlbums()) != 1 {
		t.Fatalf("GetAlbumsByArtistId() failed: %v", err)
	}

	byIDs, err := srv.GetAlbums(context.Background(), &catalogpb.GetAlbumsRequest{AlbumIds: []string{albumID.String()}})
	if err != nil || len(byIDs.GetAlbums()) != 1 {
		t.Fatalf("GetAlbums() failed: %v", err)
	}

	if _, err := srv.UpdateAlbum(context.Background(), &catalogpb.UpdateAlbumRequest{
		UserId: userID.String(), AlbumId: albumID.String(), Title: "LP2", Price: 700, Currency: "USD",
	}); err != nil {
		t.Fatalf("UpdateAlbum() failed: %v", err)
	}

	if _, err := srv.DeleteAlbum(context.Background(), &catalogpb.DeleteAlbumRequest{
		UserId: userID.String(), AlbumId: albumID.String(),
	}); err != nil {
		t.Fatalf("DeleteAlbum() failed: %v", err)
	}
}
