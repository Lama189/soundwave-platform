package v1_test

import (
	"context"
	"testing"
	"time"

	v1 "github.com/Lama189/soundwave-platform/catalog-service/internal/delivery/grpc"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/domain"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/artist"
	catalogpb "github.com/Lama189/soundwave-platform/gen/go/catalog/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockArtistService struct {
	createFn      func(ctx context.Context, userID uuid.UUID, dto artist.CreateArtistDTO) (*artist.ArtistOutputDTO, error)
	getByIDFn     func(ctx context.Context, id uuid.UUID) (*artist.ArtistOutputDTO, error)
	getByUserIDFn func(ctx context.Context, userID uuid.UUID) (*artist.ArtistOutputDTO, error)
	updateFn      func(ctx context.Context, currentUserID, artistID uuid.UUID, dto artist.UpdateArtistDTO) (*artist.ArtistOutputDTO, error)
	deleteFn      func(ctx context.Context, currentUserID, artistID uuid.UUID) error
}

func (m *mockArtistService) Create(ctx context.Context, userID uuid.UUID, dto artist.CreateArtistDTO) (*artist.ArtistOutputDTO, error) {
	return m.createFn(ctx, userID, dto)
}
func (m *mockArtistService) GetByID(ctx context.Context, id uuid.UUID) (*artist.ArtistOutputDTO, error) {
	return m.getByIDFn(ctx, id)
}
func (m *mockArtistService) GetByUserID(ctx context.Context, userID uuid.UUID) (*artist.ArtistOutputDTO, error) {
	return m.getByUserIDFn(ctx, userID)
}
func (m *mockArtistService) Update(ctx context.Context, currentUserID, artistID uuid.UUID, dto artist.UpdateArtistDTO) (*artist.ArtistOutputDTO, error) {
	return m.updateFn(ctx, currentUserID, artistID, dto)
}
func (m *mockArtistService) Delete(ctx context.Context, currentUserID, artistID uuid.UUID) error {
	return m.deleteFn(ctx, currentUserID, artistID)
}

func TestArtistGRPCServer(t *testing.T) {
	userID := uuid.New()
	artistID := uuid.New()
	now := time.Now().UTC()

	srv := v1.NewArtistGRPCServer(&mockArtistService{
		createFn: func(_ context.Context, uid uuid.UUID, dto artist.CreateArtistDTO) (*artist.ArtistOutputDTO, error) {
			return &artist.ArtistOutputDTO{ID: artistID, UserID: uid, Name: dto.Name, Bio: dto.Bio, CreatedAt: now, UpdatedAt: now}, nil
		},
		getByIDFn: func(_ context.Context, id uuid.UUID) (*artist.ArtistOutputDTO, error) {
			if id != artistID {
				return nil, domain.ErrArtistNotFound
			}
			return &artist.ArtistOutputDTO{ID: artistID, UserID: userID, Name: "Lama", CreatedAt: now, UpdatedAt: now}, nil
		},
		getByUserIDFn: func(_ context.Context, uid uuid.UUID) (*artist.ArtistOutputDTO, error) {
			return &artist.ArtistOutputDTO{ID: artistID, UserID: uid, Name: "Lama", CreatedAt: now, UpdatedAt: now}, nil
		},
		updateFn: func(_ context.Context, _, id uuid.UUID, dto artist.UpdateArtistDTO) (*artist.ArtistOutputDTO, error) {
			return &artist.ArtistOutputDTO{ID: id, UserID: userID, Name: dto.Name, CreatedAt: now, UpdatedAt: now}, nil
		},
		deleteFn: func(_ context.Context, _, _ uuid.UUID) error {
			return nil
		},
	})

	if _, err := srv.CreateArtist(context.Background(), &catalogpb.CreateArtistRequest{UserId: "bad"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument, got %v", status.Code(err))
	}

	created, err := srv.CreateArtist(context.Background(), &catalogpb.CreateArtistRequest{UserId: userID.String(), Name: "Lama"})
	if err != nil || created.GetArtist().GetId() != artistID.String() {
		t.Fatalf("CreateArtist() failed: %v", err)
	}

	if _, err := srv.GetArtist(context.Background(), &catalogpb.GetArtistRequest{Id: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Errorf("expected NotFound, got %v", status.Code(err))
	}

	if _, err := srv.GetArtistByUserId(context.Background(), &catalogpb.GetArtistByUserIdRequest{UserId: userID.String()}); err != nil {
		t.Fatalf("GetArtistByUserId() failed: %v", err)
	}

	if _, err := srv.UpdateArtist(context.Background(), &catalogpb.UpdateArtistRequest{
		UserId: userID.String(), Id: artistID.String(), Name: "Updated",
	}); err != nil {
		t.Fatalf("UpdateArtist() failed: %v", err)
	}

	if _, err := srv.DeleteArtist(context.Background(), &catalogpb.DeleteArtistRequest{
		UserId: userID.String(), Id: artistID.String(),
	}); err != nil {
		t.Fatalf("DeleteArtist() failed: %v", err)
	}
}
