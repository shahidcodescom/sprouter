package cli

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
	"sprouter/internal/server"
)

func (c *CLI) cmdServe(args []string) int {
	flagSet := c.newFlagSet("serve", "Usage: sprouter serve [flags]")

	var (
		host              optString
		port              optString
		siteBaseURL       optString
		secureCookie      optBool
		trustProxy        optBool
		corsOrigins       optString
		authRateMax       optInt
		authRateWin       optDurationSec
		sessionTTLHours   optInt
		requestTimeout    optDurationSec
		readHeaderTimeout optDurationSec
		shutdownTimeout   optDurationSec
		healthTickFloor   optDurationSec
	)

	flagSet.Var(optStringFlag{&host}, "host", "HTTP bind host/IP (overrides SERVER_HOST)")
	flagSet.Var(optStringFlag{&port}, "port", "HTTP listen port (overrides SERVER_PORT)")
	flagSet.Var(optStringFlag{&siteBaseURL}, "site-base-url", "Public base URL (overrides SITE_BASE_URL)")
	flagSet.Var(optBoolFlag{&secureCookie}, "secure-cookie", "Set Secure flag on session cookie (overrides SECURE_COOKIE)")
	flagSet.Var(optBoolFlag{&trustProxy}, "trust-proxy", "Trust X-Forwarded-For / X-Real-IP (overrides TRUST_PROXY)")
	flagSet.Var(optStringFlag{&corsOrigins}, "cors-origins", "Comma-separated CORS allowed origins for /api/* (overrides CORS_ALLOWED_ORIGINS)")
	flagSet.Var(optIntFlag{&authRateMax}, "auth-rate-limit-max", "Max login/signup attempts per window (overrides AUTH_RATE_LIMIT_MAX)")
	flagSet.Var(optDurationSecFlag{&authRateWin}, "auth-rate-limit-window", "Auth rate-limit window (e.g. 60, 1m; overrides AUTH_RATE_LIMIT_WINDOW_SEC)")
	flagSet.Var(optIntFlag{&sessionTTLHours}, "session-ttl-hours", "Dashboard session lifetime in hours (overrides SESSION_TTL_HOURS)")
	flagSet.Var(optDurationSecFlag{&requestTimeout}, "request-timeout", "Default fallback timeout per attempt (e.g. 60, 1m; overrides REQUEST_TIMEOUT_SEC)")
	flagSet.Var(optDurationSecFlag{&readHeaderTimeout}, "read-header-timeout", "HTTP server ReadHeaderTimeout (e.g. 15, 15s; overrides READ_HEADER_TIMEOUT_SEC)")
	flagSet.Var(optDurationSecFlag{&shutdownTimeout}, "shutdown-timeout", "Graceful shutdown wait duration (e.g. 10, 10s; overrides SHUTDOWN_TIMEOUT_SEC)")
	flagSet.Var(optDurationSecFlag{&healthTickFloor}, "health-tick-floor", "Minimum health check interval floor (e.g. 5, 5s; overrides HEALTH_TICK_FLOOR_SEC)")

	if _, err := parseFlagsInterspersed(flagSet, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	cfg := c.loadConfig()
	if host.Set {
		cfg.Host = strings.TrimSpace(host.Val)
	}
	if port.Set {
		p := strings.TrimPrefix(strings.TrimSpace(port.Val), ":")
		if p != "" {
			cfg.Port = p
		}
	}
	if siteBaseURL.Set {
		cfg.SiteBaseURL = strings.TrimRight(strings.TrimSpace(siteBaseURL.Val), "/")
	}
	if secureCookie.Set {
		cfg.SecureCookie = secureCookie.Val
	}
	if trustProxy.Set {
		cfg.TrustProxy = trustProxy.Val
	}
	if corsOrigins.Set {
		parts := strings.Split(corsOrigins.Val, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			norm := strings.TrimRight(strings.TrimSpace(p), "/")
			if norm != "" {
				out = append(out, norm)
			}
		}
		cfg.CORSAllowedOrigins = out
	}
	if authRateMax.Set && authRateMax.Val >= 1 {
		cfg.AuthRateLimitMax = authRateMax.Val
	}
	if authRateWin.Set && authRateWin.Val >= 1 {
		cfg.AuthRateLimitWindowS = int(authRateWin.Val)
	}
	if sessionTTLHours.Set && sessionTTLHours.Val >= 1 {
		cfg.SessionTTLHours = sessionTTLHours.Val
	}
	if requestTimeout.Set && requestTimeout.Val >= 1 {
		cfg.RequestTimeoutSec = int(requestTimeout.Val)
	}
	if readHeaderTimeout.Set && readHeaderTimeout.Val >= 1 {
		cfg.ReadHeaderTimeoutSec = int(readHeaderTimeout.Val)
	}
	if shutdownTimeout.Set && shutdownTimeout.Val >= 1 {
		cfg.ShutdownTimeoutSec = int(shutdownTimeout.Val)
	}
	if healthTickFloor.Set && healthTickFloor.Val >= 1 {
		cfg.HealthTickFloorSec = int(healthTickFloor.Val)
	}

	database, err := db.Open(cfg.DBPath, cfg.APIKeyEncryptionKey)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer database.Close()
	if database.KeyFilePath != "" {
		log.Printf("Note: API_KEY_ENCRYPTION_KEY is not set; using key file %s for provider API key encryption", database.KeyFilePath)
	}

	_ = database.PurgeExpiredSessions()
	database.PrewarmCaches()

	settings, err := database.GetSettings()
	timeout := time.Duration(cfg.RequestTimeoutSec) * time.Second
	if err == nil && settings.RequestTimeoutSec > 0 {
		timeout = time.Duration(settings.RequestTimeoutSec) * time.Second
	}

	reg := providers.NewRegistry(timeout)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hw.Start(ctx)

	var webFS fs.FS
	if c.EmbeddedWeb != nil {
		sub, subErr := fs.Sub(c.EmbeddedWeb, "web/dist")
		if subErr != nil {
			log.Fatalf("embedded web FS error: %v", subErr)
		}
		webFS = sub
	}

	srv := server.New(cfg, database, eng, hw, reg, webFS)
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr(),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: time.Duration(cfg.ReadHeaderTimeoutSec) * time.Second,
	}

	go func() {
		log.Printf("Sprouter listening on %s (addr: %s, db: %s)", cfg.EffectiveBaseURL(), httpServer.Addr, cfg.DBPath)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("Shutting down gracefully...")
	shutCtx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.ShutdownTimeoutSec)*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
	hw.Stop()
	return 0
}
