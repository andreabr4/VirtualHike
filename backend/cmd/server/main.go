package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/config"
	"github.com/andreabr4/VirtualHike/backend/internal/handler"
	"github.com/andreabr4/VirtualHike/backend/internal/health"
	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/postgres"
	"github.com/andreabr4/VirtualHike/backend/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	cfg := config.Load()

	setupCtx, cancelSetup := context.WithTimeout(ctx, 15*time.Second)
	defer cancelSetup()

	db, err := postgres.Connect(setupCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("base de datos: %w", err)
	}
	defer db.Close()

	if err := postgres.Migrate(setupCtx, db); err != nil {
		return fmt.Errorf("migración: %w", err)
	}

	userStore := postgres.NewUserStore(db)
	routeStore := postgres.NewRouteStore(db)
	oauthCfg := auth.NewOAuthConfig(cfg)
	healthClient := health.NewClient(cfg.HealthAPIBaseURL, oauthCfg, userStore, nil)

	router := server.NewRouter(server.Dependencies{
		AuthHandler:     handler.NewAuthHandler(cfg, oauthCfg, userStore, userStore),
		HealthHandler:   handler.NewHealthHandler(healthClient),
		RouteHandler:    handler.NewRouteHandler(routeStore),
		ProgressHandler: handler.NewProgressHandler(routeStore, healthClient),
		RequireAuth:     middleware.RequireAuth(cfg.SessionSecret, userStore.GetUserByID),
	})

	httpServer := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("servidor: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("apagar servidor: %w", err)
	}

	return nil
}
