package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/adminui"
	"github.com/d-2000/confighunter/internal/api"
	"github.com/d-2000/confighunter/internal/auth"
	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/configmanager"
	"github.com/d-2000/confighunter/internal/discovery"
	"github.com/d-2000/confighunter/internal/ingress"
	"github.com/d-2000/confighunter/internal/logging"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/internal/telegramreport"
	"github.com/jackc/pgx/v5/pgxpool"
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

	var ingressController *ingress.Client
	var publicIngressController ingress.Controller
	var ingressLease atomic.Bool
	if endpoint := strings.TrimSpace(os.Getenv("INGRESS_CONTROL_ENDPOINT")); endpoint != "" {
		ingressController, err = ingress.NewClient(endpoint)
		if err != nil {
			log.Error("configure public ingress controller", "error", err)
			os.Exit(1)
		}
		startupCtx, startupCancel := context.WithTimeout(ctx, 5*time.Second)
		if err := reconcilePublicIngressStartup(startupCtx, ingressController, db); err != nil {
			log.Warn("public ingress startup reconciliation failed; heartbeat remains disabled", "error", err)
		}
		startupCancel()
		publicIngressController = ingressController
		go maintainIngress(ctx, ingressController, db, &ingressLease, log)
	}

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
		(api.PublicAccessSettingsHandler{DB: db, Controller: publicIngressController, PublicHost: os.Getenv("PUBLIC_ACCESS_HOST"), HTTPSPort: os.Getenv("PUBLIC_ACCESS_HTTPS_PORT"), CertificatePath: os.Getenv("PUBLIC_ACCESS_CERT_PATH"), KeyPath: os.Getenv("PUBLIC_ACCESS_KEY_PATH"), Lease: &ingressLease}).Register(adminMux)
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
		Addr: cfg.HTTPAddr, Handler: requestLog(log, api.TrustedProxyClientIP(cfg.IngressProxyPeers, mux)),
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

func reconcilePublicIngressStartup(ctx context.Context, controller *ingress.Client, db *pgxpool.Pool) error {
	disableErr := controller.Disable(ctx)
	var requested bool
	if err := db.QueryRow(ctx, "SELECT public_access_enabled FROM app_settings WHERE singleton=TRUE").Scan(&requested); err != nil {
		return errors.Join(disableErr, err)
	}
	if !requested {
		return disableErr
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return errors.Join(disableErr, err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "UPDATE app_settings SET public_access_enabled=FALSE, updated_at=now() WHERE singleton=TRUE"); err != nil {
		return errors.Join(disableErr, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_logs(actor, action, metadata) VALUES ('system', 'public_access.startup_closed', '{\"reason\":\"server_startup\"}'::jsonb)"); err != nil {
		return errors.Join(disableErr, err)
	}
	return errors.Join(disableErr, tx.Commit(ctx))
}

func maintainIngress(ctx context.Context, controller *ingress.Client, db *pgxpool.Pool, lease *atomic.Bool, log *slog.Logger) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			lease.Store(false)
			disableCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := controller.Disable(disableCtx); err != nil {
				log.Warn("close public ingress during shutdown", "error", err)
			}
			cancel()
			return
		case <-ticker.C:
			var enabled bool
			if err := db.QueryRow(ctx, "SELECT public_access_enabled FROM app_settings WHERE singleton=TRUE").Scan(&enabled); err != nil {
				lease.Store(false)
				log.Warn("read public ingress setting for heartbeat", "error", err)
				continue
			}
			if !enabled || !lease.Load() {
				continue
			}
			heartbeatCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if err := controller.Heartbeat(heartbeatCtx); err != nil {
				lease.Store(false)
				log.Warn("public ingress heartbeat failed", "error", err)
			}
			cancel()
		}
	}
}
