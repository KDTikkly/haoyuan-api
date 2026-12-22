package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/config"
	"portfolio/internal/handler"
	"portfolio/internal/middleware"
	"portfolio/internal/seed"
	"portfolio/internal/service"
	"portfolio/internal/store"
)

func main() {
	startedAt := time.Now()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	sqliteStore, err := store.OpenSQLite(cfg.DBPath)
	if err != nil {
		log.Fatalf("open sqlite (%s): %v", cfg.DBPath, err)
	}
	defer func() {
		if closeErr := sqliteStore.Close(); closeErr != nil {
			log.Printf("warn: close sqlite: %v", closeErr)
		}
	}()

	seedData, err := seed.LoadDefault()
	if err != nil {
		log.Fatalf("load seed data: %v", err)
	}
	if err := sqliteStore.SeedIfEmpty(context.Background(), seedData); err != nil {
		log.Fatalf("seed sqlite: %v", err)
	}

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	globalLimiter := middleware.NewRateLimiter(rootCtx, 120, time.Minute, 5*time.Minute)
	defer globalLimiter.Stop()
	chatLimiter := middleware.NewRateLimiter(rootCtx, 5, time.Minute, 5*time.Minute)
	defer chatLimiter.Stop()
	visionLimiter := middleware.NewRateLimiter(rootCtx, 10, time.Minute, 5*time.Minute)
	defer visionLimiter.Stop()
	adminLoginLimiter := middleware.NewRateLimiter(rootCtx, 5, 15*time.Minute, 5*time.Minute)
	defer adminLoginLimiter.Stop()
	googleLoginLimiter := middleware.NewRateLimiter(rootCtx, 10, 15*time.Minute, 5*time.Minute)
	defer googleLoginLimiter.Stop()

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	r.Use(middleware.CORS(cfg.AllowedOrigins, cfg.AllowedOriginRegex))
	r.Use(globalLimiter.Middleware())

	r.GET("/healthz", func(c *gin.Context) {
		pingCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()

		dbStatus := "ok"
		statusCode := http.StatusOK
		if err := sqliteStore.Ping(pingCtx); err != nil {
			dbStatus = "error"
			statusCode = http.StatusServiceUnavailable
			middleware.Error(c, statusCode, "DB_UNAVAILABLE", "database ping failed")
			return
		}

		middleware.OK(c, gin.H{
			"status":         "ok",
			"version":        cfg.Version,
			"uptime_seconds": int64(time.Since(startedAt).Seconds()),
			"db":             dbStatus,
		})
	})

	steamSvc := service.NewSteamService(cfg.SteamAPIKey, cfg.SteamID)
	aiSvc := service.NewAIService(service.AIServiceConfig{
		GeminiAPIKey:    cfg.GeminiAPIKey,
		DeepSeekAPIKey:  cfg.DeepSeekAPIKey,
		GeminiBaseURL:   cfg.GeminiBaseURL,
		DeepSeekBaseURL: cfg.DeepSeekBaseURL,
		ChatTimeout:     cfg.AIChatTimeout,
	})
	googleVerifier := service.NewGoogleIDTokenVerifier(cfg.GoogleClientID)
	paymentSvc := service.NewPaymentService(service.PaymentServiceConfig{
		EVMAddress:          cfg.Web3EVMAddress,
		SOLAddress:          cfg.Web3SOLAddress,
		BTCAddress:          cfg.Web3BTCAddress,
		StripeSecretKey:     cfg.StripeSecretKey,
		StripeWebhookSecret: cfg.StripeWebhookSecret,
		SiteBaseURL:         cfg.SiteBaseURL,
		SigningSecret:       cfg.JWTSecret,
	})

	v1 := r.Group("/api/v1")
	{
		handler.NewProjectsHandler(sqliteStore).RegisterRoutes(v1)
		handler.NewGamingHandler(sqliteStore).RegisterRoutes(v1)
		handler.NewSteamHandler(steamSvc).RegisterRoutes(v1)
		handler.NewAIHandler(aiSvc, chatLimiter, visionLimiter).RegisterRoutes(v1)
		handler.NewGeoHandler().RegisterRoutes(v1)
		handler.NewAdminHandler(sqliteStore, cfg.AdminUsername, cfg.AdminPasswordHash, cfg.JWTSecret, adminLoginLimiter).
			WithGoogleAuth(cfg.GoogleClientID, cfg.AdminGoogleEmails, googleVerifier, googleLoginLimiter).
			RegisterRoutes(v1)
		handler.NewExperienceHandler(sqliteStore, cfg.JWTSecret).RegisterRoutes(v1)
		handler.NewPaymentHandler(sqliteStore, paymentSvc, cfg.JWTSecret).RegisterRoutes(v1)
		handler.NewSettingsHandler(sqliteStore, cfg.JWTSecret).RegisterRoutes(v1)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0, // Disabled to support long-lived SSE streaming endpoints
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("haoyuan-api (%s) listening on :%s (db=%s)", cfg.Version, cfg.Port, cfg.DBPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-rootCtx.Done()
	log.Println("shutdown signal received, draining connections...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	log.Println("server stopped cleanly")
}
