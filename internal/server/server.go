package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/cache"
	"sprouter/internal/config"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

type Server struct {
	Cfg           config.Config
	DB            *db.DB
	Engine        *router.Engine
	Health        *router.HealthWorker
	Registry      *providers.Registry
	Limiter       *auth.SlidingWindowLimiter
	KeyRPMLimiter *auth.SlidingWindowLimiter
	KeyTPMLimiter *auth.TokenWindowLimiter
	ModelsCache   *cache.LRU[string, []providers.ModelInfo]
	ResponseCache *cache.LRU[string, cachedChatResponse]
	WebFS         fs.FS
	mux           *http.ServeMux
}

func New(cfg config.Config, database *db.DB, engine *router.Engine, health *router.HealthWorker, reg *providers.Registry, webFS fs.FS) *Server {
	s := &Server{
		Cfg:           cfg,
		DB:            database,
		Engine:        engine,
		Health:        health,
		Registry:      reg,
		Limiter:       auth.NewSlidingWindowLimiter(),
		KeyRPMLimiter: auth.NewSlidingWindowLimiter(),
		KeyTPMLimiter: auth.NewTokenWindowLimiter(),
		ModelsCache:   cache.NewLRU[string, []providers.ModelInfo](128, 4<<20, 5*time.Minute),
		ResponseCache: cache.NewLRU[string, cachedChatResponse](1024, 64<<20, 5*time.Minute),
		WebFS:         webFS,
		mux:           http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.corsMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	// Health probe and Prometheus metrics for container/orchestrator
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	// Auth endpoints
	s.mux.HandleFunc("GET /api/auth/me", s.handleMe)
	s.mux.HandleFunc("POST /api/auth/signup", s.handleSignup)
	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	// Authenticated admin dashboard APIs
	s.mux.Handle("GET /api/dashboard", s.requireAuth(http.HandlerFunc(s.handleDashboard)))
	s.mux.Handle("GET /api/providers/presets", s.requireAuth(http.HandlerFunc(s.handleProviderPresets)))
	s.mux.Handle("GET /api/capabilities", s.requireAuth(http.HandlerFunc(s.handleCapabilityPresets)))
	s.mux.Handle("GET /api/providers", s.requireAuth(http.HandlerFunc(s.handleListProviders)))
	s.mux.Handle("POST /api/providers", s.requireAuth(http.HandlerFunc(s.handleCreateProvider)))
	s.mux.Handle("PUT /api/providers/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateProvider)))
	s.mux.Handle("DELETE /api/providers/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteProvider)))
	s.mux.Handle("GET /api/providers/{id}/models", s.requireAuth(http.HandlerFunc(s.handleProviderModels)))

	s.mux.Handle("GET /api/routes", s.requireAuth(http.HandlerFunc(s.handleListRoutes)))
	s.mux.Handle("POST /api/routes", s.requireAuth(http.HandlerFunc(s.handleCreateRoute)))
	s.mux.Handle("PUT /api/routes/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateRoute)))
	s.mux.Handle("DELETE /api/routes/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteRoute)))
	s.mux.Handle("POST /api/routes/reorder", s.requireAuth(http.HandlerFunc(s.handleReorderRoutes)))
	s.mux.Handle("POST /api/routes/{id}/probe", s.requireAuth(http.HandlerFunc(s.handleProbeRoute)))
	s.mux.Handle("POST /api/routes/{id}/pin", s.requireAuth(http.HandlerFunc(s.handlePinRoute)))
	s.mux.Handle("POST /api/routes/{id}/dismiss-alert", s.requireAuth(http.HandlerFunc(s.handleDismissAlert)))
	s.mux.Handle("POST /api/routes/{id}/ignore", s.requireAuth(http.HandlerFunc(s.handleIgnoreRoute)))
	s.mux.Handle("POST /api/routes/probe-failed", s.requireAuth(http.HandlerFunc(s.handleProbeFailed)))
	s.mux.Handle("POST /api/routes/speed-check", s.requireAuth(http.HandlerFunc(s.handleRunSpeedCheck)))

	s.mux.Handle("GET /api/profiles", s.requireAuth(http.HandlerFunc(s.handleListProfiles)))
	s.mux.Handle("POST /api/profiles", s.requireAuth(http.HandlerFunc(s.handleCreateProfile)))
	s.mux.Handle("PUT /api/profiles/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateProfile)))
	s.mux.Handle("DELETE /api/profiles/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteProfile)))

	s.mux.Handle("GET /api/keys", s.requireAuth(http.HandlerFunc(s.handleListKeys)))
	s.mux.Handle("POST /api/keys", s.requireAuth(http.HandlerFunc(s.handleCreateKey)))
	s.mux.Handle("PUT /api/keys/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateKey)))
	s.mux.Handle("PATCH /api/keys/{id}", s.requireAuth(http.HandlerFunc(s.handleToggleKey)))
	s.mux.Handle("DELETE /api/keys/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteKey)))

	s.mux.Handle("GET /api/logs", s.requireAuth(http.HandlerFunc(s.handleListLogs)))
	s.mux.Handle("POST /api/logs/clear", s.requireAuth(http.HandlerFunc(s.handleClearLogs)))
	s.mux.Handle("GET /api/costs", s.requireAuth(http.HandlerFunc(s.handleCostsSummary)))
	s.mux.Handle("GET /api/pricing/presets", s.requireAuth(http.HandlerFunc(s.handlePricingPresets)))
	s.mux.Handle("GET /api/health-events", s.requireAuth(http.HandlerFunc(s.handleListHealthEvents)))
	s.mux.Handle("GET /api/speed-checks", s.requireAuth(http.HandlerFunc(s.handleListSpeedChecks)))
	s.mux.Handle("GET /api/settings", s.requireAuth(http.HandlerFunc(s.handleGetSettings)))
	s.mux.Handle("PUT /api/settings", s.requireAuth(http.HandlerFunc(s.handleUpdateSettings)))
	s.mux.Handle("POST /api/settings/test-webhook", s.requireAuth(http.HandlerFunc(s.handleTestWebhook)))
	s.mux.Handle("GET /api/cache/stats", s.requireAuth(http.HandlerFunc(s.handleCacheStats)))
	s.mux.Handle("POST /api/cache/clear", s.requireAuth(http.HandlerFunc(s.handleClearCaches)))
	s.mux.Handle("POST /api/playground/chat", s.requireAuth(http.HandlerFunc(s.handlePlaygroundChat)))

	// OpenAI-compatible and Anthropic-compatible public router endpoints
	s.mux.HandleFunc("GET /v1/models", s.handleOpenAIModels)
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleOpenAIChatCompletions)
	s.mux.HandleFunc("POST /v1/messages", s.handleAnthropicMessages)
	s.mux.HandleFunc("POST /v1/messages/count_tokens", s.handleAnthropicCountTokens)

	// Embedded React SPA
	if s.WebFS != nil {
		s.mux.Handle("/", s.spaHandler())
	}
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.WebFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		clean := strings.TrimPrefix(r.URL.Path, "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.WebFS.Open(clean); err == nil {
			_ = f.Close()
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if clean == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for client-side navigation
		indexBytes, err := fs.ReadFile(s.WebFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}

func (s *Server) isOriginAllowed(origin string) bool {
	for _, allowed := range s.Cfg.CORSAllowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, Anthropic-Version, Anthropic-Beta, X-Router-Capability, X-Router-Capabilities, X-Router-Use-Case, X-Router-Language, X-Router-Languages, X-Router-Cache, X-Router-Cache-TTL")
			w.Header().Set("Access-Control-Expose-Headers", "X-Router-Provider, X-Router-Model, X-Router-Attempts, X-Router-Capabilities, X-Router-Languages, X-Router-Cache, X-Router-Cost-USD")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if len(s.Cfg.CORSAllowedOrigins) > 0 && strings.HasPrefix(r.URL.Path, "/api/") {
			origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			if origin != "" && s.isOriginAllowed(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 50<<20))
	return dec.Decode(dst)
}
