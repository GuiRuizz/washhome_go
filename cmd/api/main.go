package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/database"
	"github.com/washhome/api/internal/router"
	"github.com/washhome/api/internal/services"
	"github.com/washhome/api/internal/storage"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()})))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	db, err := database.Open(cfg)
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}

	if !cfg.StripeEnabled() {
		slog.Warn("Stripe is not configured; card and Pix payments will be unavailable")
	}
	if !cfg.GoogleEnabled() {
		slog.Warn("Google login is not configured; set GOOGLE_CLIENT_IDS to enable it")
	}

	if !cfg.EmailEnabled() {
		slog.Warn("E-mail is not configured; password recovery codes will not be sent. Set RESEND_API_KEY and EMAIL_FROM")
	}

	store, err := storage.New(context.Background(), cfg)
	if err != nil {
		slog.Error("failed to open file storage", "error", err)
		os.Exit(1)
	}
	slog.Info("file storage ready", "backend", store.Name())

	engine := router.New(db, cfg, store)

	// Expire unanswered orders and retry stuck refunds (see OrderService.ExpireOverdue).
	jobs, stopJobs := context.WithCancel(context.Background())
	defer stopJobs()
	catalog := services.NewCatalogService(db)
	go services.NewOrderService(db, services.NewPaymentService(db, cfg, catalog), catalog).RunDeadlines(jobs, 30*time.Second)
	// Wednesday Pix payouts, resends of failed ones (see WalletService.RunPayouts).
	go services.NewWalletService(db, services.ManualPix{}).RunPayoutsEvery(jobs, 5*time.Minute)
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("washhome api listening", "port", cfg.Port, "env", cfg.Env, "db", cfg.DBDriver)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server error", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		slog.Error("graceful shutdown failed", "error", err)
	}
	slog.Info("server stopped")
}

func logLevel() slog.Level {
	switch os.Getenv("LOG_LEVEL") {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
