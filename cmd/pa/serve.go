package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/ianwijma/personal-artifact/internal/api"
	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/content"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/gallery"
	"github.com/ianwijma/personal-artifact/internal/server"
	"github.com/ianwijma/personal-artifact/internal/sweeper"
)

// runServe runs `pa serve`.
func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(cfg.DBPath) // runs migrations
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer database.Close()

	store, err := blob.Open(ctx, cfg.StorageURL)
	if err != nil {
		return fmt.Errorf("open storage: %w", err)
	}

	now := time.Now
	authSvc := auth.New(database, cfg)
	blobMu := &sync.RWMutex{}
	apiSrv := api.New(api.Deps{Config: cfg, DB: database, Blob: store, Logger: logger, Now: now, Auth: authSvc, BlobMu: blobMu})
	cs := content.New(content.Deps{Config: cfg, DB: database, Blob: store, Logger: logger, Now: now, Auth: authSvc})
	gal := gallery.New(gallery.Deps{Auth: authSvc, API: apiSrv.Handler(), Logger: logger})
	sw := sweeper.New(sweeper.Deps{Config: cfg, DB: database, Blob: store, Logger: logger, Now: now, BlobMu: blobMu})

	if !cfg.PageSandbox {
		logger.Warn("PA_PAGE_SANDBOX=false: pages run with full owner rights; only for pages you trust")
	}

	go sw.Run(ctx)

	srv := &http.Server{
		Addr: cfg.Listen,
		Handler: server.New(server.Deps{
			DB:        database,
			Blob:      store,
			Logger:    logger,
			API:       apiSrv.Handler(),
			Content:   cs.Handler(),
			Gallery:   gal.Handler(),
			Login:     authSvc.LoginHandler(),
			LoginPage: gal.LoginPage(),
			Logout:    gal.Logout(),
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Listen)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutCtx)
}
