package http

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Lama189/soundwave-platform/api-gateway/internal/infrastructure/jwt"
	applogger "github.com/Lama189/soundwave-platform/api-gateway/internal/infrastructure/logger"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/metrics"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func NewRouter(
	userHandler *UserHandler,
	artistHandler *ArtistHandler,
	trackHandler *TrackHandler,
	albumHandler *AlbumHandler,
	playlistHandler *PlaylistHandler,
	orderHandler *OrderHandler,
	tokenValidator jwt.TokenValidator,
	log *slog.Logger,
) *chi.Mux {
	if log == nil {
		log = slog.Default()
	}

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(requestIDContextMiddleware)
	r.Use(middleware.RealIP)
	r.Use(observabilityMiddleware(log))
	r.Use(middleware.Recoverer)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		SendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/auth", func(r chi.Router) {
			r.Post("/register", userHandler.Register)
			r.Post("/login", userHandler.Login)
			r.Post("/refresh", userHandler.Refresh)
		})

		r.Group(func(r chi.Router) {
			r.Use(AuthMiddleware(tokenValidator))
			r.Get("/users/me", userHandler.GetMe)
		})

		r.Route("/artists", func(r chi.Router) {
			r.Get("/{id}", artistHandler.GetByID)
			r.Get("/{id}/albums", albumHandler.GetByArtistID)

			r.Group(func(r chi.Router) {
				r.Use(AuthMiddleware(tokenValidator))
				r.Post("/become", artistHandler.BecomeArtist)
				r.Get("/me", artistHandler.GetMe)
			})
		})

		r.Route("/albums", func(r chi.Router) {
			r.Get("/{id}", albumHandler.GetByID)

			r.Group(func(r chi.Router) {
				r.Use(AuthMiddleware(tokenValidator))
				r.Post("/", albumHandler.CreateAlbum)
				r.Put("/{id}", albumHandler.UpdateAlbum)
				r.Delete("/{id}", albumHandler.DeleteAlbum)
			})
		})

		r.Route("/playlists", func(r chi.Router) {
			r.Group(func(r chi.Router) {
				r.Use(AuthMiddleware(tokenValidator))
				r.Post("/", playlistHandler.CreatePlaylist)
				r.Get("/me", playlistHandler.GetMyPlaylists)
				r.Put("/{id}", playlistHandler.UpdatePlaylist)
				r.Delete("/{id}", playlistHandler.DeletePlaylist)
				r.Post("/{id}/tracks", playlistHandler.AddTrack)
				r.Delete("/{id}/tracks/{track_id}", playlistHandler.RemoveTrack)
				r.Patch("/{id}/tracks/{track_id}/position", playlistHandler.ChangeTrackPosition)
			})

			r.With(OptionalAuthMiddleware(tokenValidator)).Get("/{id}", playlistHandler.GetByID)
		})

		r.Route("/tracks", func(r chi.Router) {
			r.Get("/{id}", trackHandler.GetByID)
			r.With(OptionalAuthMiddleware(tokenValidator)).Get("/{id}/stream", trackHandler.GetTrackStream)

			r.Group(func(r chi.Router) {
				r.Use(AuthMiddleware(tokenValidator))
				r.Post("/upload", trackHandler.UploadTrack)
				r.Post("/{id}/confirm", trackHandler.ConfirmUpload)
				r.Post("/{id}/like", trackHandler.LikeTrack)
				r.Delete("/{id}/like", trackHandler.UnlikeTrack)
			})

			r.Post("/{id}/complete", trackHandler.CompleteProcessing)
			r.Post("/{id}/fail", trackHandler.FailProcessing)
		})

		r.Route("/orders", func(r chi.Router) {
			r.Use(AuthMiddleware(tokenValidator))
			r.Post("/", orderHandler.CreateOrder)
		})
	})

	return r
}

func requestIDContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqID := middleware.GetReqID(r.Context()); reqID != "" {
			r = r.WithContext(applogger.WithRequestID(r.Context(), reqID))
		}
		next.ServeHTTP(w, r)
	})
}

func observabilityMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			metrics.HTTPRequestsInProgress.Inc()
			defer metrics.HTTPRequestsInProgress.Dec()

			next.ServeHTTP(ww, r)

			path := r.URL.Path
			if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
				path = rctx.RoutePattern()
			}

			statusCode := ww.Status()
			if statusCode == 0 {
				statusCode = http.StatusOK
			}

			duration := time.Since(start)
			metrics.HTTPRequestsTotal.WithLabelValues(r.Method, path, strconv.Itoa(statusCode)).Inc()
			metrics.HTTPRequestDurationSeconds.WithLabelValues(r.Method, path).Observe(duration.Seconds())

			level := slog.LevelInfo
			if statusCode >= http.StatusInternalServerError {
				level = slog.LevelError
			} else if statusCode >= http.StatusBadRequest {
				level = slog.LevelWarn
			}

			log.LogAttrs(r.Context(), level, "http request completed",
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.Int("status_code", statusCode),
				slog.Int64("duration_ms", duration.Milliseconds()),
			)
		})
	}
}
