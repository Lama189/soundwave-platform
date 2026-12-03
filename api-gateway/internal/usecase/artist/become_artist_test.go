package artist_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/api-gateway/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/usecase/artist"
	"github.com/google/uuid"
)

type mockCatalogArtistClient struct {
	createFn func(ctx context.Context, dto grpcclient.CreateArtistRequest) (*grpcclient.ArtistResponse, error)
	deleteFn func(ctx context.Context, artistID, userID uuid.UUID) error
}

func (m *mockCatalogArtistClient) Create(ctx context.Context, dto grpcclient.CreateArtistRequest) (*grpcclient.ArtistResponse, error) {
	return m.createFn(ctx, dto)
}

func (m *mockCatalogArtistClient) Delete(ctx context.Context, artistID, userID uuid.UUID) error {
	return m.deleteFn(ctx, artistID, userID)
}

type mockUserRoleClient struct {
	updateFn func(ctx context.Context, userID uuid.UUID, role string) (*grpcclient.UserResponse, error)
}

func (m *mockUserRoleClient) UpdateUserRole(ctx context.Context, userID uuid.UUID, role string) (*grpcclient.UserResponse, error) {
	return m.updateFn(ctx, userID, role)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestBecomeArtistUseCase(t *testing.T) {
	userID := uuid.New()
	artistID := uuid.New()

	uc := artist.NewBecomeArtistUseCase(
		&mockCatalogArtistClient{
			createFn: func(_ context.Context, dto grpcclient.CreateArtistRequest) (*grpcclient.ArtistResponse, error) {
				return &grpcclient.ArtistResponse{ID: artistID, UserID: dto.UserID, Name: dto.Name}, nil
			},
		},
		&mockUserRoleClient{
			updateFn: func(_ context.Context, uid uuid.UUID, role string) (*grpcclient.UserResponse, error) {
				return &grpcclient.UserResponse{ID: uid, Role: role}, nil
			},
		},
		discardLogger(),
	)

	res, err := uc.Execute(context.Background(), artist.BecomeArtistInput{UserID: userID, Name: "Lama", Bio: "Bio"})
	if err != nil || res.ID != artistID {
		t.Fatalf("Execute() failed: res=%+v err=%v", res, err)
	}

	var compensated bool
	ucFail := artist.NewBecomeArtistUseCase(
		&mockCatalogArtistClient{
			createFn: func(_ context.Context, dto grpcclient.CreateArtistRequest) (*grpcclient.ArtistResponse, error) {
				return &grpcclient.ArtistResponse{ID: artistID, UserID: dto.UserID, Name: dto.Name}, nil
			},
			deleteFn: func(_ context.Context, aid, uid uuid.UUID) error {
				if aid == artistID && uid == userID {
					compensated = true
				}
				return nil
			},
		},
		&mockUserRoleClient{
			updateFn: func(_ context.Context, _ uuid.UUID, _ string) (*grpcclient.UserResponse, error) {
				return nil, errors.New("user-service unavailable")
			},
		},
		discardLogger(),
	)

	if _, err := ucFail.Execute(context.Background(), artist.BecomeArtistInput{UserID: userID, Name: "Lama"}); err == nil {
		t.Fatal("expected error when role update fails")
	}
	if !compensated {
		t.Error("expected compensating Delete() to be called")
	}
}
