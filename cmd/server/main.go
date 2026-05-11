package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"todo-api/internal/config"
	"todo-api/internal/db"
	"todo-api/internal/handler"
	"todo-api/internal/middleware"
	"todo-api/internal/repository"
	"todo-api/internal/service"
)

const version = "1.0.0"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config load failed", "error", err)
		os.Exit(1)
	}

	// --- Database ---
	database, err := db.Connect(
		cfg.Database.DSN(),
		cfg.Database.MaxOpenConns,
		cfg.Database.MaxIdleConns,
		cfg.Database.ConnMaxLifetime,
	)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	if err := db.Migrate(database); err != nil {
		logger.Error("migration failed", "error", err)
		os.Exit(1)
	}
	logger.Info("database connected and migrated")

	// --- Repositories ---
	userRepo := repository.NewUserRepository(database)
	tokenRepo := repository.NewTokenRepository(database)
	todoRepo := repository.NewTodoRepository(database)

	// --- Services ---
	authSvc := service.NewAuthService(
		userRepo, tokenRepo,
		cfg.JWT.Secret,
		cfg.JWT.AccessTokenTTL,
		cfg.JWT.RefreshTokenTTL,
	)
	todoSvc := service.NewTodoService(todoRepo)

	// --- Handlers ---
	authH := handler.NewAuthHandler(authSvc)
	todoH := handler.NewTodoHandler(todoSvc)
	healthH := handler.NewHealthHandler(database, version)

	// --- Middleware ---
	rateLimiter := middleware.NewRateLimiter(100, time.Minute) // 100 req/min per IP
	authMiddleware := middleware.Authenticate(authSvc)

	chain := func(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
		for i := len(mw) - 1; i >= 0; i-- {
			h = mw[i](h)
		}
		return h
	}

	// --- Router (Go 1.22 enhanced ServeMux with method+path patterns) ---
	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /health", healthH.Health)
	mux.HandleFunc("GET /readyz", healthH.Ready)

	// Auth — public
	mux.HandleFunc("POST /api/v1/auth/register", authH.Register)
	mux.HandleFunc("POST /api/v1/auth/login", authH.Login)
	mux.HandleFunc("POST /api/v1/auth/refresh", authH.Refresh)
	mux.HandleFunc("POST /api/v1/auth/logout", authH.Logout)

	// Auth — protected
	mux.Handle("POST /api/v1/auth/logout-all",
		authMiddleware(http.HandlerFunc(authH.LogoutAll)))
	mux.Handle("GET /api/v1/auth/me",
		authMiddleware(http.HandlerFunc(authH.Me)))

	// Todos — all protected
	mux.Handle("POST /api/v1/todos",
		authMiddleware(http.HandlerFunc(todoH.Create)))
	mux.Handle("GET /api/v1/todos",
		authMiddleware(http.HandlerFunc(todoH.List)))
	mux.Handle("GET /api/v1/todos/{id}",
		authMiddleware(http.HandlerFunc(todoH.GetByID)))
	mux.Handle("PATCH /api/v1/todos/{id}",
		authMiddleware(http.HandlerFunc(todoH.Update)))
	mux.Handle("DELETE /api/v1/todos/{id}",
		authMiddleware(http.HandlerFunc(todoH.Delete)))

	// 404 catch-all
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"route not found"}`, http.StatusNotFound)
	})

	// Wrap entire mux with global middleware
	root := chain(mux,
		middleware.Recovery(logger),
		middleware.Logger(logger),
		rateLimiter.Middleware(),
		middleware.CORS([]string{"*"}),
	)

	// --- Server ---
	addr := fmt.Sprintf("%s:%s", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      root,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	// --- Background: purge expired refresh tokens every hour ---
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			if err := tokenRepo.DeleteExpired(context.Background()); err != nil {
				logger.Error("purge expired tokens", "error", err)
			}
		}
	}()

	// --- Graceful shutdown ---
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		logger.Info("server starting", "addr", addr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-quit
	logger.Info("shutting down gracefully…")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("shutdown error", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}
