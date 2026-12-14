package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/adminui"
	"github.com/d-2000/confighunter/internal/api"
	"github.com/d-2000/confighunter/internal/auth"
	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/configmanager"
	"github.com/d-2000/confighunter/internal/discovery"
	"github.com/d-2000/confighunter/internal/logging"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/internal/telegramreport"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	log := logging.New(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := storage.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns, cfg.DatabaseConnectTTL)
	if err != nil {
		log.Error("database unavailable", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	reporter, err := telegramreport.New(db, os.Getenv("TELEGRAM_BOT_TOKEN"), os.Getenv("TELEGRAM_REPORT_CHAT_ID"), log)
	if err != nil {
		log.Error("initialize Telegram daily reporter", "error", err)
		os.Exit(1)
	}
	go reporter.Run(ctx)

	mux := http.NewServeMux()
	mux.Handle("/", adminui.Handler())
	(api.HealthHandler{DB: db, Version: cfg.AppVersion}).Register(mux)
	telegramHandler := api.TelegramHandler{DB: db, Secret: os.Getenv("TELEGRAM_WEBHOOK_SECRET")}
	telegramHandler.RegisterPublic(mux)
	probeHandler := api.ProbeHandler{DB: db}
	probeHandler.RegisterAgent(mux)

	keyID := os.Getenv("CONFIG_ENCRYPTION_ACTIVE_KEY_ID")
	keyringPath := os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE")
	if keyID != "" || keyringPath != "" {
		if keyID == "" || keyringPath == "" {
			log.Error("both CONFIG_ENCRYPTION_ACTIVE_KEY_ID and CONFIG_ENCRYPTION_KEYS_FILE are required")
			os.Exit(1)
		}
		envelope, err := pipeline.LoadKeyringFile(keyID, keyringPath)
		if err != nil {
			log.Error("load authentication keyring", "error", err)
			os.Exit(1)
		}
		authService, err := auth.NewService(db, envelope, "ConfigHunter")
		if err != nil {
			log.Error("initialize authentication", "error", err)
			os.Exit(1)
		}
		(api.AuthHandler{Service: authService, SecureCookie: cfg.AppEnv == "production"}).Register(mux)

		configManager, err := configmanager.New(db, envelope)
		if err != nil {
			log.Error("initialize config manager", "error", err)
			os.Exit(1)
		}
		sourceManager, err := discovery.NewAdminSourceManager(db,
			discovery.NewGitHubProvider(),
			discovery.NewWebProvider(),
		)
		if err != nil {
			log.Error("initialize source manager", "error", err)
			os.Exit(1)
		}
		adminMux := http.NewServeMux()
		configHandler := api.ConfigHandler{Manager: configManager, Exports: configManager}
		configHandler.Register(adminMux)
		(api.JobHandler{DB: db}).Register(adminMux)
		(api.SourceHandler{Manager: sourceManager}).Register(adminMux)
		telegramHandler.Configs = configManager
		telegramHandler.RegisterAdmin(adminMux)
		(api.BenchmarkHandler{DB: db}).Register(adminMux)
		(api.ProbeTaskHandler{DB: db, Envelope: envelope}).Register(adminMux)
		(api.IsolatedBenchmarkHandler{DB: db, Enabled: os.Getenv("ISOLATED_BENCHMARK_ENQUEUE_ENABLED") == "true" && os.Getenv("RUNNER_CONTROL_ENABLED") == "true"}).Register(adminMux)
		(api.ScoringHandler{DB: db}).Register(adminMux)
		(api.InsightsHandler{DB: db}).Register(adminMux)
		(api.TelegramReportSettingsHandler{DB: db, DeliveryConfigured: strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")) != "" && strings.TrimSpace(os.Getenv("TELEGRAM_REPORT_CHAT_ID")) != ""}).Register(adminMux)
		probeHandler.RegisterAdmin(adminMux)
		mux.Handle("/admin/", (api.AdminMiddleware{
			Service: authService, SecureOrigin: cfg.AppEnv == "production",
			TrustedHTTPPeers: cfg.AdminHTTPTrustedPeers,
		}).Wrap(adminMux))
	} else if cfg.AppEnv == "production" {
		log.Error("production server requires CONFIG_ENCRYPTION_ACTIVE_KEY_ID and CONFIG_ENCRYPTION_KEYS_FILE")
		os.Exit(1)
	}
	server := &http.Server{
		Addr: cfg.HTTPAddr, Handler: requestLog(log, mux),
		ReadTimeout: cfg.HTTPReadTimeout, WriteTimeout: cfg.HTTPWriteTimeout,
		IdleTimeout: cfg.HTTPIdleTimeout,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("http server starting", "addr", cfg.HTTPAddr, "version", cfg.AppVersion)
		errCh <- server.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server failed", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Error("graceful shutdown failed", "error", err)
		}
		log.Info("http server stopped")
	}
}

func requestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Info("http request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start).String())
	})
}
