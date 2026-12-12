package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"

	"sprouter/internal/config"
	"sprouter/internal/db"
)

var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)

type GlobalOptions struct {
	EnvFile       string
	DBPath        string
	EncryptionKey string
	JSON          bool
	Quiet         bool
}

type CLI struct {
	Global      GlobalOptions
	EmbeddedWeb fs.FS
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

func Run(args []string, embeddedWeb fs.FS) int {
	return RunWithIO(args, embeddedWeb, os.Stdin, os.Stdout, os.Stderr)
}

func RunWithIO(args []string, embeddedWeb fs.FS, stdin io.Reader, stdout, stderr io.Writer) int {
	c := &CLI{
		EmbeddedWeb: embeddedWeb,
		Stdin:       stdin,
		Stdout:      stdout,
		Stderr:      stderr,
	}

	rest, helpReq, verReq, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if verReq {
		return c.cmdVersion(rest)
	}
	if helpReq {
		if len(rest) > 0 {
			return c.cmdHelp(rest)
		}
		c.printRootUsage()
		return 0
	}

	if len(rest) == 0 {
		return c.cmdServe(nil)
	}

	cmd := rest[0]
	subArgs := rest[1:]

	// If leading arg is a flag (e.g. `sprouter --port 8080`), run serve with those flags.
	if strings.HasPrefix(cmd, "-") {
		return c.cmdServe(rest)
	}

	return c.dispatch(cmd, subArgs)
}

func (c *CLI) dispatch(cmd string, args []string) int {
	switch cmd {
	case "serve", "server":
		return c.cmdServe(args)
	case "status", "dashboard":
		return c.cmdStatus(args)
	case "config":
		return c.cmdConfig(args)
	case "user", "users":
		return c.cmdUser(args)
	case "provider", "providers":
		return c.cmdProvider(args)
	case "route", "routes":
		return c.cmdRoute(args)
	case "profile", "profiles":
		return c.cmdProfile(args)
	case "capabilities", "capability", "caps":
		return c.cmdCapabilities(args)
	case "key", "keys":
		return c.cmdKey(args)
	case "settings", "setting":
		return c.cmdSettings(args)
	case "logs", "log":
		return c.cmdLogs(args)
	case "costs", "cost":
		return c.cmdCosts(args)
	case "chat":
		return c.cmdChat(args)
	case "models":
		return c.cmdModels(args)
	case "health", "ping", "healthz":
		return c.cmdHealth(args)
	case "version":
		return c.cmdVersion(args)
	case "help":
		return c.cmdHelp(args)
	default:
		fmt.Fprintf(c.Stderr, "Error: unknown command %q\n\n", cmd)
		c.printRootUsage()
		return 2
	}
}

func (c *CLI) loadConfig() config.Config {
	var cfg config.Config
	if strings.TrimSpace(c.Global.EnvFile) != "" {
		cfg = config.LoadFromFiles(strings.TrimSpace(c.Global.EnvFile))
	} else {
		cfg = config.Load()
	}
	if strings.TrimSpace(c.Global.DBPath) != "" {
		cfg.DBPath = strings.TrimSpace(c.Global.DBPath)
	}
	if strings.TrimSpace(c.Global.EncryptionKey) != "" {
		cfg.APIKeyEncryptionKey = strings.TrimSpace(c.Global.EncryptionKey)
	}
	return cfg
}

func (c *CLI) openDB() (*db.DB, config.Config, error) {
	cfg := c.loadConfig()
	database, err := db.Open(cfg.DBPath, cfg.APIKeyEncryptionKey)
	if err != nil {
		return nil, cfg, err
	}
	return database, cfg, nil
}

func (c *CLI) cmdVersion(args []string) int {
	fs := c.newFlagSet("version", "Usage: sprouter version")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"version":    Version,
			"commit":     Commit,
			"build_date": BuildDate,
			"go_version": runtime.Version(),
			"os":         runtime.GOOS,
			"arch":       runtime.GOARCH,
		})
		return 0
	}
	fmt.Fprintf(c.Stdout, "sprouter %s (commit: %s, built: %s, %s %s/%s)\n",
		Version, Commit, BuildDate, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return 0
}

func (c *CLI) cmdHelp(args []string) int {
	if len(args) == 0 {
		c.printRootUsage()
		return 0
	}
	return c.dispatch(args[0], append(args[1:], "--help"))
}

func (c *CLI) printRootUsage() {
	fmt.Fprint(c.Stderr, `Sprouter - Resilient AI / LLM Gateway & Smart Model Router

Usage:
  sprouter [global-flags] [command] [command-flags]
  sprouter [serve-flags]                             Start the HTTP gateway & web dashboard (default)

Commands:
  serve         Start the HTTP gateway, background workers, and web dashboard
  status        Show routing status, KPIs, active alerts, routes, and events
  config        Inspect resolved configuration (env files, environment, flags)
  user          Manage dashboard admin/member users and sessions
  provider      Manage upstream AI providers, presets, and model discovery
  route         Manage model routes, priority queue, probes, pins, snooze, and speed checks
  profile       Manage virtual model aliases and custom routing profiles
  capabilities  List built-in capability and natural language classification tags
  key           Manage router API keys (sk-gr-*)
  settings      View and update runtime router settings
  logs          Inspect, purge, or clear request logs, health events, and speed checks
  costs         Inspect token spend, budgets, cache savings, and cost breakdowns
  chat          Send chat completions (streaming, multimodal, tools, interactive REPL)
  models        List available models from local DB or a running Sprouter server
  health        Check local DB/routes or remote /healthz endpoint
  version       Print version and build information
  help          Show help for a command

Global Flags:
  --env-file <path>         Path to custom .env file (overrides ENV_FILE)
  --db, --db-path <path>    Path to SQLite database (overrides DB_PATH)
  --encryption-key <secret> AES-256-GCM encryption secret (overrides API_KEY_ENCRYPTION_KEY)
  --json                    Output machine-readable JSON
  -q, --quiet               Minimal output
  -h, --help                Show help
  -v, --version             Show version

Run 'sprouter <command> --help' for details on a specific command and its subcommands.
`)
}
