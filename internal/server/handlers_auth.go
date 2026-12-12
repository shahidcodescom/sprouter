package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/db"
)

func (s *Server) currentUser(r *http.Request) *db.User {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil
	}
	u, err := s.DB.GetUserBySession(auth.HashToken(c.Value))
	if err != nil {
		return nil
	}
	return u
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := s.currentUser(r)
		if u == nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}

func (s *Server) checkAuthRateLimit(w http.ResponseWriter, r *http.Request, keySuffix string) bool {
	maxReq := s.Cfg.AuthRateLimitMax
	winSec := s.Cfg.AuthRateLimitWindowS
	if settings, err := s.DB.GetSettings(); err == nil {
		if settings.AuthRateLimitMax > 0 {
			maxReq = settings.AuthRateLimitMax
		}
		if settings.AuthRateLimitWindowSec > 0 {
			winSec = settings.AuthRateLimitWindowSec
		}
	}

	ip := auth.ClientIPWithTrust(r, s.Cfg.TrustProxy)
	key := "auth:" + ip
	if keySuffix != "" {
		key += ":" + keySuffix
	}
	res := s.Limiter.Allow(key, maxReq, time.Duration(winSec)*time.Second)
	auth.WriteRateLimitHeaders(w, res)
	if !res.Allowed {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":           fmt.Sprintf("Too many authentication attempts. Please retry in %d seconds.", res.RetryAfterSec),
			"retry_after_sec": res.RetryAfterSec,
		})
		return false
	}
	return true
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	userCount, _ := s.DB.CountUsers()
	if u == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"needs_setup":   userCount == 0,
			"user":          nil,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"needs_setup":   false,
		"user":          u,
	})
}

func (s *Server) handleSignup(w http.ResponseWriter, r *http.Request) {
	if !s.checkAuthRateLimit(w, r, "signup") {
		return
	}

	var req struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))

	if req.Name == "" || !strings.Contains(req.Email, "@") {
		writeError(w, http.StatusBadRequest, "valid name and email are required")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if _, err := s.DB.GetUserByEmail(req.Email); err == nil {
		writeError(w, http.StatusConflict, "an account with this email already exists")
		return
	}

	count, _ := s.DB.CountUsers()
	role := "member"
	if count == 0 {
		role = "admin"
	}

	user, err := s.DB.CreateUser(req.Name, req.Email, hash, role)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create account")
		return
	}

	rawTok, tokHash, err := auth.GenerateSecret("ses_", 32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	ttlHours := s.Cfg.SessionTTLHours
	if ttlHours <= 0 {
		ttlHours = 168
	}
	exp := time.Now().Add(time.Duration(ttlHours) * time.Hour)
	if err := s.DB.CreateSession(tokHash, user.ID, exp); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store session")
		return
	}
	auth.SetSessionCookie(w, rawTok, exp, s.Cfg.SecureCookie)
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))

	// Check both IP-wide login bucket and IP+email bucket
	if !s.checkAuthRateLimit(w, r, "login") {
		return
	}
	if req.Email != "" && !s.checkAuthRateLimit(w, r, "login:"+req.Email) {
		return
	}

	user, err := s.DB.GetUserByEmail(req.Email)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid email or password")
			return
		}
		writeError(w, http.StatusInternalServerError, "login failed")
		return
	}
	if !auth.CheckPassword(user.PasswordHash, req.Password) {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}

	rawTok, tokHash, err := auth.GenerateSecret("ses_", 32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	ttlHours := s.Cfg.SessionTTLHours
	if ttlHours <= 0 {
		ttlHours = 168
	}
	exp := time.Now().Add(time.Duration(ttlHours) * time.Hour)
	if err := s.DB.CreateSession(tokHash, user.ID, exp); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store session")
		return
	}
	auth.SetSessionCookie(w, rawTok, exp, s.Cfg.SecureCookie)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		_ = s.DB.DeleteSession(auth.HashToken(c.Value))
	}
	auth.ClearSessionCookie(w, s.Cfg.SecureCookie)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
