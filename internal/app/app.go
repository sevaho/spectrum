package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sevaho/spectrum/internal/archive"
	"github.com/sevaho/spectrum/internal/handlers"
	"github.com/sevaho/spectrum/internal/jobs"
)

// NewApp routes <slug>.<ReplayDomain> (and the iframe hosts below it) to the replay of that
// saved site; everything else is the board, the compare view and the API. <slug>.localhost
// always replays too: the check after a save drives Chromium against it inside this process.
func NewApp(queue *jobs.Queue) http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /healthz", handlers.HandleHealth())
	mux.Handle("GET /{$}", handlers.HandleBoardPage())
	mux.Handle("GET /compare", handlers.HandleComparePage())
	mux.Handle("GET /board", handlers.HandleGetBoard())
	mux.Handle("PUT /board", handlers.HandleUpdateBoard())
	mux.Handle("GET /sites/", handlers.HandleSiteFiles())
	mux.Handle("GET /s/{slug}", handlers.HandleOpenSite())
	mux.Handle("GET /api/sites", handlers.HandleListSites())
	mux.Handle("GET /api/search", handlers.HandleSearchSites())
	mux.Handle("POST /api/save", handlers.HandleSaveSite(queue))
	mux.Handle("GET /api/jobs", handlers.HandleListJobs(queue))

	replay := handlers.HandleReplay()
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := strings.Cut(r.Host, ":")
		if strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, "."+archive.ReplayDomain) {
			replay(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	queue.App = app
	return app
}

func Run(ctx context.Context, port int, queue *jobs.Queue) error {
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: NewApp(queue)}
	go func() {
		slog.Info("Listening on http://localhost" + srv.Addr + "  — press Ctrl+C to stop")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Server failed", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()

	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("Shutdown error", "err", err)
		return err
	}
	slog.Info("Server stopped")
	return nil
}
