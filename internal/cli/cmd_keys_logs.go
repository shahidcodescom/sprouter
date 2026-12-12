package cli

import (
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"sprouter/internal/auth"
	"sprouter/internal/db"
)

// --- key ---

func (c *CLI) cmdKey(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(rest) == 0 || helpReq {
		c.printKeyUsage()
		if helpReq {
			return 0
		}
		return 2
	}
	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "list", "ls":
		return c.cmdKeyList(subArgs)
	case "create", "add":
		return c.cmdKeyCreate(subArgs)
	case "update", "edit":
		return c.cmdKeyUpdate(subArgs)
	case "enable":
		return c.cmdKeyToggle(subArgs, true)
	case "disable", "revoke":
		return c.cmdKeyToggle(subArgs, false)
	case "delete", "rm":
		return c.cmdKeyDelete(subArgs)
	case "help", "-h", "--help":
		c.printKeyUsage()
		return 0
	default:
		return c.errf("unknown key subcommand %q", sub)
	}
}

func (c *CLI) printKeyUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter key <subcommand> [flags]

Subcommands:
  list      List router API keys (sk-gr-*)
  create    Create a new router API key (with optional RPM/TPM/budget limits)
  update    Update an API key's name, rate limits, or spend budget
  enable    Re-enable a revoked API key
  disable   Revoke/disable an API key
  delete    Permanently delete an API key
`)
}

func (c *CLI) cmdKeyList(args []string) int {
	fs := c.newFlagSet("key list", "Usage: sprouter key list")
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

	keys, err := database.ListAPIKeys()
	if err != nil {
		return c.errf("list api keys: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"keys": keys})
		return 0
	}
	rows := make([][]string, 0, len(keys))
	for _, k := range keys {
		rpm := "∞"
		if k.RPMLimit > 0 {
			rpm = strconv.Itoa(k.RPMLimit)
		}
		tpm := "∞"
		if k.TPMLimit > 0 {
			tpm = strconv.Itoa(k.TPMLimit)
		}
		budget := "∞"
		if k.BudgetLimitUSD > 0 {
			budget = fmt.Sprintf("$%.2f/%s", k.BudgetLimitUSD, k.BudgetPeriod)
		}
		rows = append(rows, []string{
			strconv.FormatInt(k.ID, 10),
			strconv.FormatInt(k.UserID, 10),
			k.Name,
			k.KeyPrefix,
			strconv.FormatBool(k.Enabled),
			strconv.FormatInt(k.RequestCount, 10),
			rpm,
			tpm,
			budget,
			fmt.Sprintf("$%.4f", k.SpentUSD),
			formatTimeShort(k.LastUsedAt),
		})
	}
	c.printTable([]string{"ID", "USER", "NAME", "PREFIX", "ENABLED", "REQS", "RPM", "TPM", "BUDGET", "SPENT", "LAST USED"}, rows)
	return 0
}

func (c *CLI) cmdKeyCreate(args []string) int {
	fs := c.newFlagSet("key create", "Usage: sprouter key create [--name <name>] [--user-id <id> | --email <email>] [--rpm <n>] [--tpm <n>] [--budget <usd>] [--budget-period daily|monthly|total]")
	var name string
	var userID int64
	var email string
	var rpmLimit, tpmLimit int
	var budgetLimit float64
	var budgetPeriod string
	fs.StringVar(&name, "name", "CLI Router Key", "Friendly key name")
	fs.Int64Var(&userID, "user-id", 0, "Owner user ID (defaults to first admin/user)")
	fs.StringVar(&email, "email", "", "Owner user email")
	fs.IntVar(&rpmLimit, "rpm", 0, "Requests per minute limit (0 = unlimited)")
	fs.IntVar(&tpmLimit, "tpm", 0, "Tokens per minute limit (0 = unlimited)")
	fs.Float64Var(&budgetLimit, "budget", 0, "Spend budget cap in USD (0 = unlimited)")
	fs.StringVar(&budgetPeriod, "budget-period", "monthly", "Budget reset period: daily | monthly | total")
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

	var owner *db.User
	if userID > 0 {
		owner, err = database.GetUserByID(userID)
		if err != nil {
			return c.errf("find user #%d: %v", userID, err)
		}
	} else if strings.TrimSpace(email) != "" {
		owner, err = database.GetUserByEmail(strings.ToLower(strings.TrimSpace(email)))
		if err != nil {
			return c.errf("find user %q: %v", email, err)
		}
	} else {
		users, uErr := database.ListUsers()
		if uErr != nil {
			return c.errf("list users: %v", uErr)
		}
		if len(users) == 0 {
			return c.errf("no users exist yet; create one first with 'sprouter user create'")
		}
		owner = &users[0]
		for i := range users {
			if users[i].Role == "admin" {
				owner = &users[i]
				break
			}
		}
	}

	name = strings.TrimSpace(name)
	if name == "" {
		name = "CLI Router Key"
	}

	rawKey, keyHash, err := auth.GenerateSecret("sk-gr-", 24)
	if err != nil {
		return c.errf("generate key: %v", err)
	}
	prefix := rawKey[:10] + "..." + rawKey[len(rawKey)-4:]
	k, err := database.CreateAPIKeyWithLimits(owner.ID, name, prefix, keyHash, rpmLimit, tpmLimit, budgetLimit, budgetPeriod)
	if err != nil {
		return c.errf("create api key: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"key":        k,
			"secret_key": rawKey,
		})
		return 0
	}
	if c.Global.Quiet {
		fmt.Fprintln(c.Stdout, rawKey)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Created API key #%d (%s) for %s\n", k.ID, k.Name, owner.Email)
	fmt.Fprintf(c.Stdout, "Secret Key (save now, shown once): %s\n", rawKey)
	return 0
}

func (c *CLI) cmdKeyUpdate(args []string) int {
	fs := c.newFlagSet("key update", "Usage: sprouter key update (--id <id> | <id>) [--name <name>] [--rpm <n>] [--tpm <n>] [--budget <usd>] [--budget-period daily|monthly|total] [--reset-spend]")
	var (
		id           int64
		name         optString
		rpmLimit     optInt
		tpmLimit     optInt
		budgetLimit  optFloat64
		budgetPeriod optString
		resetSpend   bool
	)
	fs.Int64Var(&id, "id", 0, "API key ID")
	fs.Var(optStringFlag{&name}, "name", "New key label")
	fs.Var(optIntFlag{&rpmLimit}, "rpm", "Requests per minute limit (0 = unlimited)")
	fs.Var(optIntFlag{&tpmLimit}, "tpm", "Tokens per minute limit (0 = unlimited)")
	fs.Var(optFloat64Flag{&budgetLimit}, "budget", "Spend budget cap in USD (0 = unlimited)")
	fs.Var(optStringFlag{&budgetPeriod}, "budget-period", "Budget reset period: daily | monthly | total")
	fs.BoolVar(&resetSpend, "reset-spend", false, "Reset current period spend counter to $0")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	keyID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("invalid key id: %v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	var namePtr, periodPtr *string
	var rpmPtr, tpmPtr *int
	var budgetPtr *float64
	if name.Set {
		v := strings.TrimSpace(name.Val)
		namePtr = &v
	}
	if rpmLimit.Set {
		v := rpmLimit.Val
		rpmPtr = &v
	}
	if tpmLimit.Set {
		v := tpmLimit.Val
		tpmPtr = &v
	}
	if budgetLimit.Set {
		v := budgetLimit.Val
		budgetPtr = &v
	}
	if budgetPeriod.Set {
		v := db.NormalizeBudgetPeriod(budgetPeriod.Val)
		periodPtr = &v
	}

	k, err := database.UpdateAPIKeyLimits(keyID, namePtr, rpmPtr, tpmPtr, budgetPtr, periodPtr, resetSpend)
	if err != nil {
		return c.errf("update api key: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"key": k})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Updated API key #%d (%s): rpm=%d tpm=%d budget=$%.4f (%s) spent=$%.4f\n",
			k.ID, k.Name, k.RPMLimit, k.TPMLimit, k.BudgetLimitUSD, k.BudgetPeriod, k.SpentUSD)
	}
	return 0
}

func (c *CLI) cmdKeyToggle(args []string, en bool) int {
	verb := "enable"
	if !en {
		verb = "disable"
	}
	fs := c.newFlagSet("key "+verb, fmt.Sprintf("Usage: sprouter key %s (--id <id> | <id>)", verb))
	var id int64
	fs.Int64Var(&id, "id", 0, "API key ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	keyID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("invalid key id: %v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.ToggleAPIKey(keyID, en); err != nil {
		return c.errf("%s api key: %v", verb, err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "id": keyID, "enabled": en})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "API key #%d enabled=%v\n", keyID, en)
	}
	return 0
}

func (c *CLI) cmdKeyDelete(args []string) int {
	fs := c.newFlagSet("key delete", "Usage: sprouter key delete (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "API key ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	keyID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("invalid key id: %v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.DeleteAPIKey(keyID); err != nil {
		return c.errf("delete api key: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "deleted_id": keyID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Deleted API key #%d\n", keyID)
	}
	return 0
}

// --- logs ---

func (c *CLI) cmdLogs(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	sub := "requests"
	var subArgs []string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
		subArgs = rest[1:]
	} else {
		subArgs = rest
	}
	if helpReq && len(rest) == 0 {
		c.printLogsUsage()
		return 0
	}
	if helpReq {
		subArgs = append(subArgs, "--help")
	}

	switch sub {
	case "requests", "req":
		return c.cmdLogsRequests(subArgs)
	case "health", "events":
		return c.cmdLogsHealth(subArgs)
	case "speed", "speed-checks":
		return c.cmdLogsSpeed(subArgs)
	case "purge":
		return c.cmdLogsPurge(subArgs)
	case "clear":
		return c.cmdLogsClear(subArgs)
	case "help", "-h", "--help":
		c.printLogsUsage()
		return 0
	default:
		return c.errf("unknown logs subcommand %q", sub)
	}
}

func (c *CLI) printLogsUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter logs <subcommand> [flags]

Subcommands:
  requests  List request logs (default)
  health    List health & failover events
  speed     List speed check benchmark history
  purge     Purge logs/events older than retention period
  clear     Clear all request logs, health events, and speed checks
`)
}

func (c *CLI) cmdLogsRequests(args []string) int {
	fs := c.newFlagSet("logs requests", "Usage: sprouter logs [requests] [--limit N] [--failed-only] [--raw]")
	var limit int
	var failedOnly bool
	var raw bool
	fs.IntVar(&limit, "limit", 25, "Max request log entries to return (1-500)")
	fs.BoolVar(&failedOnly, "failed-only", false, "Only show failed requests")
	fs.BoolVar(&raw, "raw", false, "Print fallback chain and raw error responses")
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

	logs, err := database.ListRequestLogs(limit)
	if err != nil {
		return c.errf("list request logs: %v", err)
	}
	if failedOnly {
		filtered := make([]db.RequestLog, 0, len(logs))
		for _, l := range logs {
			if !l.Success {
				filtered = append(filtered, l)
			}
		}
		logs = filtered
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"logs": logs})
		return 0
	}

	rows := make([][]string, 0, len(logs))
	for _, l := range logs {
		caps := "-"
		if len(l.RequestedCapabilities) > 0 {
			caps = strings.Join(l.RequestedCapabilities, ",")
		}
		rows = append(rows, []string{
			strconv.FormatInt(l.ID, 10),
			l.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			l.RequestedModel,
			l.ProviderName + "/" + l.ActualModel,
			strconv.Itoa(l.StatusCode),
			strconv.FormatBool(l.Success),
			strconv.Itoa(l.Attempts),
			fmt.Sprintf("%dms", l.LatencyMs),
			fmt.Sprintf("%d/%d", l.PromptTokens, l.CompletionTokens),
			fmt.Sprintf("$%.5f", l.CostUSD),
			caps,
			truncateStr(l.ErrorMessage, 50),
		})
	}
	c.printTable([]string{"ID", "TIME", "REQ MODEL", "ROUTED TO", "HTTP", "OK", "ATT", "LATENCY", "TOK(P/C)", "COST", "CAPS", "ERROR"}, rows)

	if raw {
		for _, l := range logs {
			if len(l.FallbackChain) > 0 || l.RawResponse != "" {
				fmt.Fprintf(c.Stdout, "\n--- Log #%d (%s -> %s/%s) ---\n", l.ID, l.RequestedModel, l.ProviderName, l.ActualModel)
				for i, att := range l.FallbackChain {
					fmt.Fprintf(c.Stdout, "  Attempt %d: route #%d (%s/%s) ok=%v status=%d %dms %s\n",
						i+1, att.RouteID, att.ProviderName, att.ModelName, att.Success, att.StatusCode, att.LatencyMs, att.Error)
				}
				if l.RawResponse != "" {
					fmt.Fprintf(c.Stdout, "  Raw Response:\n%s\n", l.RawResponse)
				}
			}
		}
	}
	return 0
}

func (c *CLI) cmdLogsHealth(args []string) int {
	fs := c.newFlagSet("logs health", "Usage: sprouter logs health [--limit N] [--raw]")
	var limit int
	var raw bool
	fs.IntVar(&limit, "limit", 50, "Max health events to return (1-200)")
	fs.BoolVar(&raw, "raw", false, "Print raw upstream responses")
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

	events, err := database.ListHealthEvents(limit)
	if err != nil {
		return c.errf("list health events: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"events": events})
		return 0
	}
	c.printHealthEventsTable(events)
	if raw {
		for _, e := range events {
			if e.RawResponse != "" {
				fmt.Fprintf(c.Stdout, "\n--- Event #%d (route #%d %s/%s) ---\n%s\n", e.ID, e.RouteID, e.ProviderName, e.ModelName, e.RawResponse)
			}
		}
	}
	return 0
}

func (c *CLI) printHealthEventsTable(events []db.HealthEvent) {
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		rows = append(rows, []string{
			strconv.FormatInt(e.ID, 10),
			e.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			fmt.Sprintf("#%d", e.RouteID),
			e.ProviderName + "/" + e.ModelName,
			e.EventType,
			fmt.Sprintf("%dms", e.LatencyMs),
			truncateStr(e.Message, 70),
		})
	}
	c.printTable([]string{"ID", "TIME", "ROUTE", "MODEL", "EVENT", "LATENCY", "MESSAGE"}, rows)
}

func (c *CLI) cmdLogsSpeed(args []string) int {
	fs := c.newFlagSet("logs speed", "Usage: sprouter logs speed [--limit N]")
	var limit int
	fs.IntVar(&limit, "limit", 50, "Max speed check records to return (1-200)")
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

	checks, err := database.ListSpeedChecks(limit)
	if err != nil {
		return c.errf("list speed checks: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"speed_checks": checks})
		return 0
	}
	c.printSpeedChecksTable(checks)
	return 0
}

func (c *CLI) printSpeedChecksTable(checks []db.SpeedCheck) {
	rows := make([][]string, 0, len(checks))
	for _, sc := range checks {
		rows = append(rows, []string{
			strconv.FormatInt(sc.ID, 10),
			sc.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			fmt.Sprintf("#%d", sc.RouteID),
			sc.ProviderName + "/" + sc.ModelName,
			strconv.Itoa(sc.Rank),
			fmt.Sprintf("%dms", sc.LatencyMs),
			strconv.FormatBool(sc.Success),
			truncateStr(sc.ErrorMessage, 60),
		})
	}
	c.printTable([]string{"ID", "TIME", "ROUTE", "MODEL", "RANK", "LATENCY", "OK", "ERROR"}, rows)
}

func (c *CLI) cmdLogsPurge(args []string) int {
	fs := c.newFlagSet("logs purge", "Usage: sprouter logs purge [--older-than <dur|sec>]")
	var olderThan optDurationSec
	fs.Var(optDurationSecFlag{&olderThan}, "older-than", "Override log retention duration (e.g. 24h, 7d)")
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

	retSec := 0
	if olderThan.Set {
		retSec = int(olderThan.Val)
	} else {
		settings, sErr := database.GetSettings()
		if sErr != nil {
			return c.errf("get settings: %v", sErr)
		}
		retSec = settings.LogRetentionSec
	}

	ev, logs, err := database.PurgeOldLogsAndEvents(retSec)
	if err != nil {
		return c.errf("purge logs: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"retention_sec":  retSec,
			"deleted_events": ev,
			"deleted_logs":   logs,
		})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Purged %d health event(s) and %d request log(s) (retention=%s)\n",
			ev, logs, formatDurSec(int64(retSec)))
	}
	return 0
}

func (c *CLI) cmdLogsClear(args []string) int {
	fs := c.newFlagSet("logs clear", "Usage: sprouter logs clear [--yes]")
	var yes bool
	fs.BoolVar(&yes, "yes", false, "Skip confirmation prompt")
	fs.BoolVar(&yes, "y", false, "Shorthand for --yes")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if !yes && !c.confirm("Clear ALL request logs, health events, and speed checks?") {
		return c.errf("aborted")
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	ev, logs, err := database.ClearAllLogsAndEvents()
	if err != nil {
		return c.errf("clear logs: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"deleted_events": ev,
			"deleted_logs":   logs,
		})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Cleared %d health event(s) and %d request log(s).\n", ev, logs)
	}
	return 0
}
