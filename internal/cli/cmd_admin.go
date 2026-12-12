package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

// --- config ---

func (c *CLI) cmdConfig(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	sub := "show"
	var subArgs []string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
		subArgs = rest[1:]
	} else {
		subArgs = rest
	}
	if helpReq {
		subArgs = append(subArgs, "--help")
	}

	switch sub {
	case "show", "get":
		fs := c.newFlagSet("config show", "Usage: sprouter config [show] [--show-secrets]")
		var showSecrets bool
		fs.BoolVar(&showSecrets, "show-secrets", false, "Print full API_KEY_ENCRYPTION_KEY instead of masked value")
		if _, err := parseFlagsInterspersed(fs, subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		cfg := c.loadConfig()
		encDisplay := "<auto-file>"
		if cfg.APIKeyEncryptionKey != "" {
			if showSecrets {
				encDisplay = cfg.APIKeyEncryptionKey
			} else {
				encDisplay = db.MaskSecret(cfg.APIKeyEncryptionKey)
			}
		}
		data := map[string]any{
			"host":                       cfg.Host,
			"port":                       cfg.Port,
			"listen_addr":                cfg.ListenAddr(),
			"site_base_url":              cfg.SiteBaseURL,
			"effective_base_url":         cfg.EffectiveBaseURL(),
			"db_path":                    cfg.DBPath,
			"api_key_encryption_key_set": cfg.APIKeyEncryptionKey != "",
			"api_key_encryption_key":     encDisplay,
			"secure_cookie":              cfg.SecureCookie,
			"trust_proxy":                cfg.TrustProxy,
			"cors_allowed_origins":       cfg.CORSAllowedOrigins,
			"auth_rate_limit_max":        cfg.AuthRateLimitMax,
			"auth_rate_limit_window_sec": cfg.AuthRateLimitWindowS,
			"session_ttl_hours":          cfg.SessionTTLHours,
			"request_timeout_sec":        cfg.RequestTimeoutSec,
			"read_header_timeout_sec":    cfg.ReadHeaderTimeoutSec,
			"shutdown_timeout_sec":       cfg.ShutdownTimeoutSec,
			"health_tick_floor_sec":      cfg.HealthTickFloorSec,
		}
		if c.Global.JSON {
			_ = c.printJSON(data)
			return 0
		}
		rows := [][]string{
			{"Host", cfg.Host},
			{"Port", cfg.Port},
			{"Listen Addr", cfg.ListenAddr()},
			{"Site Base URL", cfg.SiteBaseURL},
			{"Effective Base URL", cfg.EffectiveBaseURL()},
			{"DB Path", cfg.DBPath},
			{"Encryption Key", encDisplay},
			{"Secure Cookie", strconv.FormatBool(cfg.SecureCookie)},
			{"Trust Proxy", strconv.FormatBool(cfg.TrustProxy)},
			{"CORS Origins", strings.Join(cfg.CORSAllowedOrigins, ",")},
			{"Auth Rate Limit Max", strconv.Itoa(cfg.AuthRateLimitMax)},
			{"Auth Rate Limit Window", formatDurSec(int64(cfg.AuthRateLimitWindowS))},
			{"Session TTL Hours", strconv.Itoa(cfg.SessionTTLHours)},
			{"Request Timeout", formatDurSec(int64(cfg.RequestTimeoutSec))},
			{"Read Header Timeout", formatDurSec(int64(cfg.ReadHeaderTimeoutSec))},
			{"Shutdown Timeout", formatDurSec(int64(cfg.ShutdownTimeoutSec))},
			{"Health Tick Floor", formatDurSec(int64(cfg.HealthTickFloorSec))},
		}
		c.printTable([]string{"SETTING", "VALUE"}, rows)
		return 0
	default:
		return c.errf("unknown config subcommand %q (supported: show)", sub)
	}
}

// --- status ---

func (c *CLI) cmdStatus(args []string) int {
	fs := c.newFlagSet("status", "Usage: sprouter status [--events] [--speed-checks]")
	var showEvents bool
	var showSpeed bool
	fs.BoolVar(&showEvents, "events", false, "Include recent health/failover events")
	fs.BoolVar(&showSpeed, "speed-checks", false, "Include recent speed check history")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	database, cfg, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	settings, err := database.GetSettings()
	if err != nil {
		return c.errf("load settings: %v", err)
	}
	stats, err := database.GetDashboardStats(settings.AlertThresholdSec)
	if err != nil {
		return c.errf("load stats: %v", err)
	}
	routes, err := database.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		return c.errf("load routes: %v", err)
	}
	provList, err := database.ListProviders()
	if err != nil {
		return c.errf("load providers: %v", err)
	}
	events, _ := database.ListHealthEvents(20)
	speedChecks, _ := database.ListSpeedChecks(20)

	reg := providers.NewRegistry(time.Duration(settings.RequestTimeoutSec) * time.Second)
	eng := router.NewEngine(database, reg)
	var activeRoute *db.Route
	if cands, _, candErr := eng.SelectCandidates(); candErr == nil && len(cands) > 0 {
		first := cands[0]
		activeRoute = &first
	}

	alerts := make([]db.Route, 0)
	for _, rt := range routes {
		if rt.IsAlerting {
			alerts = append(alerts, rt)
		}
	}

	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"stats":         stats,
			"settings":      settings,
			"active_route":  activeRoute,
			"alerts":        alerts,
			"routes":        routes,
			"providers":     provList,
			"health_events": events,
			"speed_checks":  speedChecks,
			"runtime_config": map[string]any{
				"db_path":            cfg.DBPath,
				"effective_base_url": cfg.EffectiveBaseURL(),
			},
		})
		return 0
	}

	modeDesc := settings.RoutingMode
	if settings.RoutingMode == "pinned" && settings.PinnedRouteID != nil {
		modeDesc = fmt.Sprintf("pinned (route #%d)", *settings.PinnedRouteID)
	}
	activeDesc := "none"
	if activeRoute != nil {
		activeDesc = fmt.Sprintf("#%d %s / %s", activeRoute.ID, activeRoute.ProviderName, activeRoute.ModelName)
	}

	fmt.Fprintf(c.Stdout, "Sprouter Status (db: %s)\n", cfg.DBPath)
	fmt.Fprintf(c.Stdout, "  Routing Mode:  %s | Auto-Routing: %v | Streaming: %v | Resp Cache: %v\n",
		modeDesc, settings.AutoRoutingEnabled, settings.StreamingEnabled, settings.ResponseCacheEnabled)
	fmt.Fprintf(c.Stdout, "  Active Target: %s\n", activeDesc)
	fmt.Fprintf(c.Stdout, "  Requests:      %d total (%d ok, %d failed, %d failovers, %.1f%% success, %dms avg)\n",
		stats.TotalRequests, stats.SuccessfulReqs, stats.FailedReqs, stats.FailoversTriggered, stats.SuccessRate, stats.AvgLatencyMs)
	fmt.Fprintf(c.Stdout, "  Spend/Tokens:  $%.4f total ($%.4f %s, $%.4f saved via cache) · %d in / %d out tokens\n",
		stats.TotalCostUSD, stats.PeriodCostUSD, settings.GlobalBudgetPeriod, stats.SavedCostUSD, stats.TotalPromptTokens, stats.TotalCompletionTokens)
	fmt.Fprintf(c.Stdout, "  Routes:        %d healthy, %d failing, %d disabled, %d active alerts (%d providers)\n",
		stats.HealthyRoutes, stats.FailingRoutes, stats.DisabledRoutes, stats.ActiveAlerts, len(provList))

	if len(alerts) > 0 {
		fmt.Fprintln(c.Stdout, "\nActive Alerts:")
		for _, a := range alerts {
			fmt.Fprintf(c.Stdout, "  ! Route #%d (%s / %s) down %ds: %s\n",
				a.ID, a.ProviderName, a.ModelName, a.DownSeconds, truncateStr(a.LastError, 100))
		}
	}

	if len(routes) > 0 {
		fmt.Fprintln(c.Stdout, "\nRoutes:")
		c.printRoutesTable(routes)
	}

	if showEvents && len(events) > 0 {
		fmt.Fprintln(c.Stdout, "\nRecent Health Events:")
		c.printHealthEventsTable(events)
	}
	if showSpeed && len(speedChecks) > 0 {
		fmt.Fprintln(c.Stdout, "\nRecent Speed Checks:")
		c.printSpeedChecksTable(speedChecks)
	}
	return 0
}

// --- health / ping ---

func (c *CLI) cmdHealth(args []string) int {
	fs := c.newFlagSet("health", "Usage: sprouter health [--url <base-url>] [--strict]")
	var urlStr string
	var strict bool
	var timeoutSec optDurationSec
	fs.StringVar(&urlStr, "url", os.Getenv("SPROUTER_URL"), "Check remote Sprouter /healthz endpoint instead of local DB")
	fs.BoolVar(&strict, "strict", false, "Exit non-zero if any enabled route is failing or no healthy routes exist")
	fs.Var(optDurationSecFlag{&timeoutSec}, "timeout", "HTTP timeout for remote check (default 5s)")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if strings.TrimSpace(urlStr) != "" {
		endpoint := strings.TrimRight(strings.TrimSpace(urlStr), "/") + "/healthz"
		to := 5 * time.Second
		if timeoutSec.Set && timeoutSec.Val > 0 {
			to = time.Duration(timeoutSec.Val) * time.Second
		}
		client := &http.Client{Timeout: to}
		t0 := time.Now()
		resp, err := client.Get(endpoint)
		lat := time.Since(t0).Milliseconds()
		if err != nil {
			return c.errf("health check failed (%s): %v", endpoint, err)
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if resp.StatusCode != http.StatusOK {
			return c.errf("unhealthy HTTP %d from %s", resp.StatusCode, endpoint)
		}
		if c.Global.JSON {
			_ = c.printJSON(map[string]any{
				"ok":         true,
				"url":        endpoint,
				"status":     resp.StatusCode,
				"latency_ms": lat,
				"body":       body,
			})
			return 0
		}
		if !c.Global.Quiet {
			fmt.Fprintf(c.Stdout, "ok (%s, %dms)\n", endpoint, lat)
		}
		return 0
	}

	database, cfg, err := c.openDB()
	if err != nil {
		return c.errf("database unhealthy: %v", err)
	}
	defer database.Close()

	settings, err := database.GetSettings()
	if err != nil {
		return c.errf("settings read failed: %v", err)
	}
	stats, err := database.GetDashboardStats(settings.AlertThresholdSec)
	if err != nil {
		return c.errf("stats query failed: %v", err)
	}
	healthy := !strict || (stats.HealthyRoutes > 0 && stats.FailingRoutes == 0)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"ok":              healthy,
			"db_path":         cfg.DBPath,
			"healthy_routes":  stats.HealthyRoutes,
			"failing_routes":  stats.FailingRoutes,
			"disabled_routes": stats.DisabledRoutes,
			"active_alerts":   stats.ActiveAlerts,
		})
		if !healthy {
			return 1
		}
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "db=%s healthy=%d failing=%d disabled=%d alerts=%d\n",
			cfg.DBPath, stats.HealthyRoutes, stats.FailingRoutes, stats.DisabledRoutes, stats.ActiveAlerts)
	}
	if !healthy {
		return 1
	}
	return 0
}

// --- capabilities ---

func (c *CLI) cmdCapabilities(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	sub := "list"
	var subArgs []string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
		subArgs = rest[1:]
	} else {
		subArgs = rest
	}
	if helpReq {
		subArgs = append(subArgs, "--help")
	}

	switch sub {
	case "list", "ls":
		fs := c.newFlagSet("capabilities list", "Usage: sprouter capabilities [list] [--category capability|language]")
		var category string
		fs.StringVar(&category, "category", "", "Filter by category: capability or language")
		if _, err := parseFlagsInterspersed(fs, subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		catFilter := strings.ToLower(strings.TrimSpace(category))
		presets := db.CapabilityPresets()
		filtered := make([]db.CapabilityPreset, 0, len(presets))
		for _, p := range presets {
			if catFilter != "" && !strings.EqualFold(p.Category, catFilter) {
				continue
			}
			filtered = append(filtered, p)
		}
		if c.Global.JSON {
			_ = c.printJSON(map[string]any{"capabilities": filtered})
			return 0
		}
		rows := make([][]string, 0, len(filtered))
		for _, p := range filtered {
			rows = append(rows, []string{p.ID, p.Category, p.Label, p.Description})
		}
		c.printTable([]string{"ID", "CATEGORY", "LABEL", "DESCRIPTION"}, rows)
		return 0
	default:
		return c.errf("unknown capabilities subcommand %q (supported: list)", sub)
	}
}

// --- user ---

func (c *CLI) cmdUser(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(rest) == 0 || helpReq {
		c.printUserUsage()
		if helpReq {
			return 0
		}
		return 2
	}
	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "list", "ls":
		return c.cmdUserList(subArgs)
	case "create", "add":
		return c.cmdUserCreate(subArgs)
	case "passwd", "password":
		return c.cmdUserPasswd(subArgs)
	case "delete", "rm":
		return c.cmdUserDelete(subArgs)
	case "purge-sessions":
		return c.cmdUserPurgeSessions(subArgs)
	case "help", "-h", "--help":
		c.printUserUsage()
		return 0
	default:
		return c.errf("unknown user subcommand %q", sub)
	}
}

func (c *CLI) printUserUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter user <subcommand> [flags]

Subcommands:
  list            List dashboard users
  create          Create a new dashboard user
  passwd          Update a user's password
  delete          Delete a user
  purge-sessions  Remove expired dashboard sessions
`)
}

func (c *CLI) cmdUserList(args []string) int {
	fs := c.newFlagSet("user list", "Usage: sprouter user list")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	users, err := database.ListUsers()
	if err != nil {
		return c.errf("list users: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"users": users})
		return 0
	}
	rows := make([][]string, 0, len(users))
	for _, u := range users {
		rows = append(rows, []string{
			strconv.FormatInt(u.ID, 10),
			u.Name,
			u.Email,
			u.Role,
			u.CreatedAt.Local().Format("2006-01-02 15:04:05"),
		})
	}
	c.printTable([]string{"ID", "NAME", "EMAIL", "ROLE", "CREATED"}, rows)
	return 0
}

func (c *CLI) cmdUserCreate(args []string) int {
	fs := c.newFlagSet("user create", "Usage: sprouter user create --name <name> --email <email> [--password <pw>|--password-stdin] [--role admin|member]")
	var name, email, password, role string
	var passwordStdin bool
	fs.StringVar(&name, "name", "", "Display name (required)")
	fs.StringVar(&email, "email", "", "Email address (required)")
	fs.StringVar(&password, "password", "", "Password (min 8 characters)")
	fs.BoolVar(&passwordStdin, "password-stdin", false, "Read password from stdin")
	fs.StringVar(&role, "role", "", "User role: admin or member (defaults to admin for first user, member otherwise)")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	name = strings.TrimSpace(name)
	email = strings.ToLower(strings.TrimSpace(email))
	if name == "" || !strings.Contains(email, "@") {
		return c.errf("--name and valid --email are required")
	}
	if passwordStdin {
		pw, err := c.readStdinAll()
		if err != nil {
			return c.errf("read password from stdin: %v", err)
		}
		password = pw
	} else if password == "" {
		pw, err := c.readLinePrompt("Password (min 8 chars): ")
		if err != nil {
			return c.errf("read password: %v", err)
		}
		password = pw
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if _, err := database.GetUserByEmail(email); err == nil {
		return c.errf("an account with email %q already exists", email)
	}

	finalRole := strings.ToLower(strings.TrimSpace(role))
	if finalRole == "" {
		cnt, _ := database.CountUsers()
		if cnt == 0 {
			finalRole = "admin"
		} else {
			finalRole = "member"
		}
	} else if finalRole != "admin" && finalRole != "member" {
		return c.errf("invalid --role %q (must be admin or member)", role)
	}

	u, err := database.CreateUser(name, email, hash, finalRole)
	if err != nil {
		return c.errf("create user: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"user": u})
		return 0
	}
	if c.Global.Quiet {
		fmt.Fprintln(c.Stdout, u.ID)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Created user #%d: %s <%s> (role: %s)\n", u.ID, u.Name, u.Email, u.Role)
	return 0
}

func (c *CLI) cmdUserPasswd(args []string) int {
	fs := c.newFlagSet("user passwd", "Usage: sprouter user passwd (--id <id> | --email <email>) [--password <pw>|--password-stdin]")
	var id int64
	var email, password string
	var passwordStdin bool
	fs.Int64Var(&id, "id", 0, "User ID")
	fs.StringVar(&email, "email", "", "User email")
	fs.StringVar(&password, "password", "", "New password (min 8 characters)")
	fs.BoolVar(&passwordStdin, "password-stdin", false, "Read password from stdin")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if id == 0 && email == "" && len(pos) > 0 {
		if parsed, pErr := strconv.ParseInt(pos[0], 10, 64); pErr == nil {
			id = parsed
		} else {
			email = pos[0]
		}
	}
	if id <= 0 && strings.TrimSpace(email) == "" {
		return c.errf("specify --id or --email")
	}

	if passwordStdin {
		pw, err := c.readStdinAll()
		if err != nil {
			return c.errf("read password from stdin: %v", err)
		}
		password = pw
	} else if password == "" {
		pw, err := c.readLinePrompt("New password (min 8 chars): ")
		if err != nil {
			return c.errf("read password: %v", err)
		}
		password = pw
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	var u *db.User
	if id > 0 {
		u, err = database.GetUserByID(id)
	} else {
		u, err = database.GetUserByEmail(strings.ToLower(strings.TrimSpace(email)))
	}
	if err != nil {
		return c.errf("find user: %v", err)
	}
	if err := database.UpdateUserPassword(u.ID, hash); err != nil {
		return c.errf("update password: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "user_id": u.ID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Updated password for user #%d (%s)\n", u.ID, u.Email)
	}
	return 0
}

func (c *CLI) cmdUserDelete(args []string) int {
	fs := c.newFlagSet("user delete", "Usage: sprouter user delete (--id <id> | --email <email>)")
	var id int64
	var email string
	fs.Int64Var(&id, "id", 0, "User ID")
	fs.StringVar(&email, "email", "", "User email")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if id == 0 && email == "" && len(pos) > 0 {
		if parsed, pErr := strconv.ParseInt(pos[0], 10, 64); pErr == nil {
			id = parsed
		} else {
			email = pos[0]
		}
	}
	if id <= 0 && strings.TrimSpace(email) == "" {
		return c.errf("specify --id or --email")
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	var u *db.User
	if id > 0 {
		u, err = database.GetUserByID(id)
	} else {
		u, err = database.GetUserByEmail(strings.ToLower(strings.TrimSpace(email)))
	}
	if err != nil {
		return c.errf("find user: %v", err)
	}
	if err := database.DeleteUser(u.ID); err != nil {
		return c.errf("delete user: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "deleted_id": u.ID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Deleted user #%d (%s)\n", u.ID, u.Email)
	}
	return 0
}

func (c *CLI) cmdUserPurgeSessions(args []string) int {
	fs := c.newFlagSet("user purge-sessions", "Usage: sprouter user purge-sessions")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()
	if err := database.PurgeExpiredSessions(); err != nil {
		return c.errf("purge sessions: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintln(c.Stdout, "Purged expired sessions.")
	}
	return 0
}

// --- settings ---

func (c *CLI) cmdSettings(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	sub := "show"
	var subArgs []string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
		subArgs = rest[1:]
	} else {
		subArgs = rest
	}
	if helpReq {
		subArgs = append(subArgs, "--help")
	}

	switch sub {
	case "show", "get":
		return c.cmdSettingsShow(subArgs)
	case "set", "update":
		return c.cmdSettingsSet(subArgs)
	case "test-webhook":
		return c.cmdSettingsTestWebhook(subArgs)
	case "help", "-h", "--help":
		fmt.Fprint(c.Stderr, `Usage: sprouter settings <show|set|test-webhook> [flags]

Subcommands:
  show          Show current runtime router settings
  set           Update one or more runtime router settings
  test-webhook  Send a test alert to the configured webhook URL
`)
		return 0
	default:
		return c.errf("unknown settings subcommand %q (supported: show, set, test-webhook)", sub)
	}
}

func (c *CLI) cmdSettingsShow(args []string) int {
	fs := c.newFlagSet("settings show", "Usage: sprouter settings [show]")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	s, err := database.GetSettings()
	if err != nil {
		return c.errf("get settings: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"settings": s})
		return 0
	}
	c.printSettingsTable(s)
	return 0
}

func (c *CLI) cmdSettingsSet(args []string) int {
	fs := c.newFlagSet("settings set", "Usage: sprouter settings set [flags]")
	var (
		routingMode     optString
		pinnedRouteID   optInt64
		autoRouting     optBool
		speedInterval   optDurationSec
		healthInterval  optDurationSec
		alertThreshold  optDurationSec
		requestTimeout  optDurationSec
		logRetention    optDurationSec
		streaming       optBool
		authRateMax     optInt
		authRateWin     optDurationSec
		responseCache   optBool
		responseCacheTT optDurationSec
		globalBudget    optFloat64
		globalPeriod    optString
		strictModel     optBool
		webhookURL      optString
		webhookEvents   optString
	)

	fs.Var(optStringFlag{&routingMode}, "routing-mode", "Routing mode: priority | pinned | cheapest")
	fs.Var(optInt64Flag{&pinnedRouteID}, "pinned-route-id", "Pinned primary route ID (0 to clear)")
	fs.Var(optBoolFlag{&autoRouting}, "auto-routing", "Enable speed-based auto-routing (true|false)")
	fs.Var(optDurationSecFlag{&speedInterval}, "speed-check-interval", "Speed check interval (min 5s, e.g. 60, 1m)")
	fs.Var(optDurationSecFlag{&healthInterval}, "health-check-interval", "Background health check interval (min 5s, e.g. 30, 30s)")
	fs.Var(optDurationSecFlag{&alertThreshold}, "alert-threshold", "Outage alert threshold (min 5s, e.g. 60, 1m)")
	fs.Var(optDurationSecFlag{&requestTimeout}, "request-timeout", "Fallback request timeout (min 1s, e.g. 60, 1m)")
	fs.Var(optDurationSecFlag{&logRetention}, "log-retention", "Log & event retention period (0 disables auto-purge, e.g. 24h, 7d)")
	fs.Var(optBoolFlag{&streaming}, "streaming", "Enable upstream SSE streaming (true|false)")
	fs.Var(optIntFlag{&authRateMax}, "auth-rate-limit-max", "Max auth attempts per window")
	fs.Var(optDurationSecFlag{&authRateWin}, "auth-rate-limit-window", "Auth rate limit window (min 10s)")
	fs.Var(optBoolFlag{&responseCache}, "response-cache", "Enable deterministic non-streaming response cache (true|false)")
	fs.Var(optDurationSecFlag{&responseCacheTT}, "response-cache-ttl", "Response cache TTL (e.g. 300, 5m)")
	fs.Var(optFloat64Flag{&globalBudget}, "global-budget", "Global gateway spend limit in USD (0 = unlimited)")
	fs.Var(optStringFlag{&globalPeriod}, "global-budget-period", "Global budget reset period: daily | monthly | total")
	fs.Var(optBoolFlag{&strictModel}, "strict-model-routing", "Reject or avoid fallback when a specific requested model is unavailable (true|false)")
	fs.Var(optStringFlag{&webhookURL}, "webhook-url", "Outbound Slack/Discord/JSON webhook URL (empty to disable)")
	fs.Var(optStringFlag{&webhookEvents}, "webhook-events", "Comma-separated webhook events: outage,recovered,budget")

	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	cur, err := database.GetSettings()
	if err != nil {
		return c.errf("get settings: %v", err)
	}
	s := *cur

	if routingMode.Set {
		m := strings.ToLower(strings.TrimSpace(routingMode.Val))
		if m != "priority" && m != "pinned" && m != "cheapest" {
			return c.errf("invalid --routing-mode %q (must be priority, pinned, or cheapest)", routingMode.Val)
		}
		s.RoutingMode = m
		if m != "pinned" {
			s.PinnedRouteID = nil
		}
	}
	if pinnedRouteID.Set {
		if pinnedRouteID.Val <= 0 {
			s.PinnedRouteID = nil
			if !routingMode.Set {
				s.RoutingMode = "priority"
			}
		} else {
			v := pinnedRouteID.Val
			s.PinnedRouteID = &v
			if !routingMode.Set {
				s.RoutingMode = "pinned"
			}
		}
	}
	if autoRouting.Set {
		s.AutoRoutingEnabled = autoRouting.Val
	}
	if speedInterval.Set {
		s.SpeedCheckIntervalSec = int(speedInterval.Val)
	}
	if healthInterval.Set {
		s.HealthCheckIntervalSec = int(healthInterval.Val)
	}
	if alertThreshold.Set {
		s.AlertThresholdSec = int(alertThreshold.Val)
	}
	if requestTimeout.Set {
		s.RequestTimeoutSec = int(requestTimeout.Val)
	}
	if logRetention.Set {
		s.LogRetentionSec = int(logRetention.Val)
	}
	if streaming.Set {
		s.StreamingEnabled = streaming.Val
	}
	if authRateMax.Set {
		s.AuthRateLimitMax = authRateMax.Val
	}
	if authRateWin.Set {
		s.AuthRateLimitWindowSec = int(authRateWin.Val)
	}
	if responseCache.Set {
		s.ResponseCacheEnabled = responseCache.Val
	}
	if responseCacheTT.Set {
		s.ResponseCacheTTLSec = int(responseCacheTT.Val)
	}
	if globalBudget.Set {
		s.GlobalBudgetLimitUSD = globalBudget.Val
	}
	if globalPeriod.Set {
		s.GlobalBudgetPeriod = db.NormalizeBudgetPeriod(globalPeriod.Val)
	}
	if strictModel.Set {
		s.StrictModelRouting = strictModel.Val
	}
	if webhookURL.Set {
		u := strings.TrimSpace(webhookURL.Val)
		if u != "" {
			if _, wErr := router.ValidateWebhookURL(u); wErr != nil {
				return c.errf("%v", wErr)
			}
		}
		s.WebhookURL = u
	}
	if webhookEvents.Set {
		parts := strings.Split(webhookEvents.Val, ",")
		s.WebhookEvents = db.NormalizeWebhookEvents(parts)
	}

	updated, err := database.UpdateSettings(s)
	if err != nil {
		return c.errf("update settings: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"settings": updated})
		return 0
	}
	c.printSettingsTable(updated)
	return 0
}

func (c *CLI) printSettingsTable(s *db.RouterSettings) {
	pinned := "none"
	if s.PinnedRouteID != nil {
		pinned = fmt.Sprintf("#%d", *s.PinnedRouteID)
	}
	retention := "disabled (keep forever)"
	if s.LogRetentionSec > 0 {
		retention = formatDurSec(int64(s.LogRetentionSec))
	}
	globalBudgetStr := "unlimited"
	if s.GlobalBudgetLimitUSD > 0 {
		globalBudgetStr = fmt.Sprintf("$%.4f / %s", s.GlobalBudgetLimitUSD, s.GlobalBudgetPeriod)
	}
	rows := [][]string{
		{"routing_mode", s.RoutingMode},
		{"pinned_route_id", pinned},
		{"auto_routing_enabled", strconv.FormatBool(s.AutoRoutingEnabled)},
		{"speed_check_interval", formatDurSec(int64(s.SpeedCheckIntervalSec))},
		{"health_check_interval", formatDurSec(int64(s.HealthCheckIntervalSec))},
		{"alert_threshold", formatDurSec(int64(s.AlertThresholdSec))},
		{"request_timeout", formatDurSec(int64(s.RequestTimeoutSec))},
		{"log_retention", retention},
		{"streaming_enabled", strconv.FormatBool(s.StreamingEnabled)},
		{"auth_rate_limit_max", strconv.Itoa(s.AuthRateLimitMax)},
		{"auth_rate_limit_window", formatDurSec(int64(s.AuthRateLimitWindowSec))},
		{"response_cache_enabled", strconv.FormatBool(s.ResponseCacheEnabled)},
		{"response_cache_ttl", formatDurSec(int64(s.ResponseCacheTTLSec))},
		{"global_budget", globalBudgetStr},
		{"strict_model_routing", strconv.FormatBool(s.StrictModelRouting)},
		{"webhook_url", s.WebhookURL},
		{"webhook_events", strings.Join(s.WebhookEvents, ",")},
		{"updated_at", s.UpdatedAt.Local().Format("2006-01-02 15:04:05")},
	}
	c.printTable([]string{"SETTING", "VALUE"}, rows)
}

func (c *CLI) cmdSettingsTestWebhook(args []string) int {
	fs := c.newFlagSet("settings test-webhook", "Usage: sprouter settings test-webhook [--url <webhook-url>]")
	var targetURL string
	fs.StringVar(&targetURL, "url", "", "Override webhook URL (defaults to saved setting)")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	target := strings.TrimSpace(targetURL)
	if target == "" {
		s, err := database.GetSettings()
		if err != nil {
			return c.errf("get settings: %v", err)
		}
		target = s.WebhookURL
	}
	if target == "" {
		return c.errf("no webhook URL configured; pass --url or set one with 'sprouter settings set --webhook-url'")
	}

	notifier := router.NewWebhookNotifier(database)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := notifier.SendDirect(ctx, target, router.WebhookPayload{
		Event:   "test",
		Title:   "Sprouter Webhook Test",
		Message: "Your Sprouter outage, recovery, and budget alerts are connected.",
	}); err != nil {
		return c.errf("send webhook: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "webhook_url": target})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Test webhook delivered to %s\n", target)
	}
	return 0
}

// --- costs ---

func (c *CLI) cmdCosts(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if helpReq {
		fmt.Fprint(c.Stderr, "Usage: sprouter costs [--days N]\n")
		return 0
	}
	fs := c.newFlagSet("costs", "Usage: sprouter costs [--days N]")
	var days int
	fs.IntVar(&days, "days", 14, "Number of days to include in daily breakdown (1-90)")
	if _, err := parseFlagsInterspersed(fs, rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	summary, err := database.GetCostSummary(days)
	if err != nil {
		return c.errf("load cost summary: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"summary": summary})
		return 0
	}

	budgetDesc := "unlimited"
	if summary.GlobalBudgetLimitUSD > 0 {
		budgetDesc = fmt.Sprintf("$%.4f (%s)", summary.GlobalBudgetLimitUSD, summary.Period)
	}
	fmt.Fprintf(c.Stdout, "Sprouter Cost Summary\n")
	fmt.Fprintf(c.Stdout, "  Total Spend:     $%.4f (%d in / %d out tokens)\n",
		summary.TotalCostUSD, summary.TotalPromptTokens, summary.TotalCompletionTokens)
	fmt.Fprintf(c.Stdout, "  Period (%s): $%.4f / %s\n", summary.Period, summary.PeriodCostUSD, budgetDesc)
	fmt.Fprintf(c.Stdout, "  Today Spend:     $%.4f | Cache Savings: $%.4f\n", summary.TodayCostUSD, summary.SavedCostUSD)

	if len(summary.ByModel) > 0 {
		fmt.Fprintln(c.Stdout, "\nSpend by Model:")
		mRows := make([][]string, 0, len(summary.ByModel))
		for _, m := range summary.ByModel {
			mRows = append(mRows, []string{
				m.ProviderName,
				m.ModelName,
				strconv.FormatInt(m.Requests, 10),
				fmt.Sprintf("%d/%d", m.PromptTokens, m.CompletionTokens),
				fmt.Sprintf("$%.4f", m.CostUSD),
				fmt.Sprintf("$%.4f", m.SavedCostUSD),
			})
		}
		c.printTable([]string{"PROVIDER", "MODEL", "REQS", "TOK(P/C)", "COST", "SAVED"}, mRows)
	}

	if len(summary.ByKey) > 0 {
		fmt.Fprintln(c.Stdout, "\nAPI Key Usage & Budgets:")
		kRows := make([][]string, 0, len(summary.ByKey))
		for _, k := range summary.ByKey {
			bStr := "∞"
			if k.BudgetLimitUSD > 0 {
				bStr = fmt.Sprintf("$%.2f/%s", k.BudgetLimitUSD, k.BudgetPeriod)
			}
			kRows = append(kRows, []string{
				strconv.FormatInt(k.KeyID, 10),
				k.Name,
				strconv.FormatInt(k.RequestCount, 10),
				fmt.Sprintf("%d/%d", k.TotalPromptTokens, k.TotalCompletionTokens),
				bStr,
				fmt.Sprintf("$%.4f", k.SpentUSD),
				fmt.Sprintf("$%.4f", k.TotalSpentUSD),
			})
		}
		c.printTable([]string{"ID", "NAME", "REQS", "TOK(P/C)", "BUDGET", "PERIOD SPENT", "TOTAL SPENT"}, kRows)
	}
	return 0
}
