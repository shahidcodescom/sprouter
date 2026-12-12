package config

import (
	"bufio"
	"net"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Host                 string
	Port                 string
	SiteBaseURL          string
	DBPath               string
	APIKeyEncryptionKey  string
	SecureCookie         bool
	TrustProxy           bool
	CORSAllowedOrigins   []string
	AuthRateLimitMax     int
	AuthRateLimitWindowS int
	SessionTTLHours      int
	RequestTimeoutSec    int
	ReadHeaderTimeoutSec int
	ShutdownTimeoutSec   int
	HealthTickFloorSec   int
}

// Load reads configuration from process environment variables and optional .env files.
// Precedence: OS environment > ENV_FILE (or .env.local > .env) > defaults.
// Any variables loaded from files are also exported to the process environment if
// not already set, so standard library helpers (such as HTTP_PROXY) observe them.
func Load() Config {
	paths := []string{".env", ".env.local"}
	if envFile := strings.TrimSpace(os.Getenv("ENV_FILE")); envFile != "" {
		paths = []string{envFile}
	}
	cfg, fileVars := loadFromFiles(paths...)
	for k, v := range fileVars {
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return cfg
}

// LoadFromFiles reads configuration using OS environment variables first, then
// the given env files in order (later files override earlier files, while OS
// environment variables always take precedence) without mutating process env.
func LoadFromFiles(paths ...string) Config {
	cfg, _ := loadFromFiles(paths...)
	return cfg
}

func loadFromFiles(paths ...string) (Config, map[string]string) {
	fileVars := make(map[string]string)
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		parsed, err := parseEnvFile(p)
		if err != nil {
			continue
		}
		for k, v := range parsed {
			fileVars[k] = v
		}
	}

	lookup := func(keys ...string) (string, bool) {
		for _, k := range keys {
			if v, ok := os.LookupEnv(k); ok {
				return v, true
			}
		}
		for _, k := range keys {
			if v, ok := fileVars[k]; ok {
				return v, true
			}
		}
		return "", false
	}

	strOrDefault := func(def string, keys ...string) string {
		if v, ok := lookup(keys...); ok {
			v = strings.TrimSpace(v)
			if v != "" {
				return v
			}
		}
		return def
	}

	intOrDefault := func(def, minVal int, keys ...string) int {
		if v, ok := lookup(keys...); ok {
			if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed >= minVal {
				return parsed
			}
		}
		return def
	}

	boolOrDefault := func(def bool, keys ...string) bool {
		if v, ok := lookup(keys...); ok {
			if parsed, valid := parseBool(v); valid {
				return parsed
			}
		}
		return def
	}

	host := strOrDefault("", "SERVER_HOST", "HOST")
	port := strings.TrimPrefix(strOrDefault("9091", "SERVER_PORT", "PORT"), ":")
	if port == "" {
		port = "9091"
	}

	siteBaseURL := normalizeURL(strOrDefault("", "SITE_BASE_URL", "BASE_URL", "PUBLIC_URL", "APP_URL"))
	dbPath := strOrDefault("sprouter.db", "DB_PATH")
	apiKeyEncryptionKey := strOrDefault("", "API_KEY_ENCRYPTION_KEY", "ENCRYPTION_KEY")
	secureCookie := boolOrDefault(false, "SECURE_COOKIE")
	trustProxy := boolOrDefault(true, "TRUST_PROXY")

	var corsOrigins []string
	if rawCORS, ok := lookup("CORS_ALLOWED_ORIGINS", "CORS_ORIGINS"); ok {
		corsOrigins = splitCSVOrigins(rawCORS)
	}

	return Config{
		Host:                 host,
		Port:                 port,
		SiteBaseURL:          siteBaseURL,
		DBPath:               dbPath,
		APIKeyEncryptionKey:  apiKeyEncryptionKey,
		SecureCookie:         secureCookie,
		TrustProxy:           trustProxy,
		CORSAllowedOrigins:   corsOrigins,
		AuthRateLimitMax:     intOrDefault(10, 1, "AUTH_RATE_LIMIT_MAX"),
		AuthRateLimitWindowS: intOrDefault(60, 1, "AUTH_RATE_LIMIT_WINDOW_SEC"),
		SessionTTLHours:      intOrDefault(168, 1, "SESSION_TTL_HOURS"),
		RequestTimeoutSec:    intOrDefault(60, 1, "REQUEST_TIMEOUT_SEC"),
		ReadHeaderTimeoutSec: intOrDefault(15, 1, "READ_HEADER_TIMEOUT_SEC"),
		ShutdownTimeoutSec:   intOrDefault(10, 1, "SHUTDOWN_TIMEOUT_SEC"),
		HealthTickFloorSec:   intOrDefault(5, 1, "HEALTH_TICK_FLOOR_SEC"),
	}, fileVars
}

// ListenAddr returns the host:port address suitable for http.Server.Addr.
func (c Config) ListenAddr() string {
	port := strings.TrimPrefix(strings.TrimSpace(c.Port), ":")
	if port == "" {
		port = "9091"
	}
	return net.JoinHostPort(strings.TrimSpace(c.Host), port)
}

// EffectiveBaseURL returns SiteBaseURL if configured, otherwise an HTTP URL
// built from Host and Port (defaulting to localhost).
func (c Config) EffectiveBaseURL() string {
	if u := normalizeURL(c.SiteBaseURL); u != "" {
		return u
	}
	host := strings.TrimSpace(c.Host)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	port := strings.TrimPrefix(strings.TrimSpace(c.Port), ":")
	if port == "" {
		port = "9091"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func normalizeURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func splitCSVOrigins(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		norm := normalizeURL(p)
		if norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

func parseBool(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func parseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	vars := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimSuffix(scanner.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if key == "" || strings.ContainsAny(key, " \t") {
			continue
		}
		val := strings.TrimSpace(line[idx+1:])
		vars[key] = parseEnvValue(val)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return vars, nil
}

func parseEnvValue(raw string) string {
	if len(raw) == 0 {
		return ""
	}
	quote := raw[0]
	if quote == '"' || quote == '\'' {
		var b strings.Builder
		escaped := false
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if quote == '"' && escaped {
				switch ch {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(ch)
				}
				escaped = false
				continue
			}
			if quote == '"' && ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				return b.String()
			}
			b.WriteByte(ch)
		}
		return b.String()
	}

	// Unquoted value: strip inline comment preceded by whitespace.
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimSpace(raw[:i])
		}
	}
	return strings.TrimSpace(raw)
}
