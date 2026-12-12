package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

func (c *CLI) cmdProvider(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(rest) == 0 || helpReq {
		c.printProviderUsage()
		if helpReq {
			return 0
		}
		return 2
	}
	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "presets":
		return c.cmdProviderPresets(subArgs)
	case "list", "ls":
		return c.cmdProviderList(subArgs)
	case "get", "show":
		return c.cmdProviderGet(subArgs)
	case "add", "create":
		return c.cmdProviderAdd(subArgs)
	case "update", "edit":
		return c.cmdProviderUpdate(subArgs)
	case "enable":
		return c.cmdProviderSetEnabled(subArgs, true)
	case "disable":
		return c.cmdProviderSetEnabled(subArgs, false)
	case "delete", "rm":
		return c.cmdProviderDelete(subArgs)
	case "models":
		return c.cmdProviderModels(subArgs)
	case "help", "-h", "--help":
		c.printProviderUsage()
		return 0
	default:
		return c.errf("unknown provider subcommand %q", sub)
	}
}

func (c *CLI) printProviderUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter provider <subcommand> [flags]

Subcommands:
  presets   List built-in provider presets and default base URLs
  list      List configured providers
  get       Show detailed provider info
  add       Add a new provider
  update    Update an existing provider
  enable    Enable a provider
  disable   Disable a provider
  delete    Delete a provider (and its routes)
  models    Discover available models from upstream provider API
`)
}

func (c *CLI) cmdProviderPresets(args []string) int {
	fs := c.newFlagSet("provider presets", "Usage: sprouter provider presets")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	presets := providers.Presets()
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"presets": presets})
		return 0
	}
	rows := make([][]string, 0, len(presets))
	for _, p := range presets {
		rows = append(rows, []string{
			p.Type,
			p.Label,
			p.DefaultBaseURL,
			strconv.FormatBool(p.RequiresKey),
			strings.Join(p.SampleModels, ", "),
		})
	}
	c.printTable([]string{"TYPE", "LABEL", "DEFAULT BASE URL", "KEY REQ", "SAMPLE MODELS"}, rows)
	return 0
}

func resolveProviderByIDOrName(database *db.DB, id int64, ref string) (*db.Provider, error) {
	if id > 0 {
		return database.GetProvider(id)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("provider --id (or name) is required")
	}
	if parsed, err := strconv.ParseInt(ref, 10, 64); err == nil && parsed > 0 {
		return database.GetProvider(parsed)
	}
	list, err := database.ListProviders()
	if err != nil {
		return nil, err
	}
	var matches []db.Provider
	for _, p := range list {
		if strings.EqualFold(p.Name, ref) {
			matches = append(matches, p)
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("multiple providers named %q; specify --id", ref)
	}
	return nil, db.ErrNotFound
}

func (c *CLI) cmdProviderList(args []string) int {
	fs := c.newFlagSet("provider list", "Usage: sprouter provider list")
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

	list, err := database.ListProviders()
	if err != nil {
		return c.errf("list providers: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"providers": list})
		return 0
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		keyDisp := "-"
		if p.HasAPIKey {
			keyDisp = p.APIKeyMasked
		}
		rows = append(rows, []string{
			strconv.FormatInt(p.ID, 10),
			p.Name,
			p.Type,
			p.BaseURL,
			strconv.FormatBool(p.Enabled),
			keyDisp,
			strconv.Itoa(len(p.ExtraHeaders)),
		})
	}
	c.printTable([]string{"ID", "NAME", "TYPE", "BASE URL", "ENABLED", "API KEY", "HEADERS"}, rows)
	return 0
}

func (c *CLI) cmdProviderGet(args []string) int {
	fs := c.newFlagSet("provider get", "Usage: sprouter provider get (--id <id> | <id-or-name>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Provider ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ref := ""
	if len(pos) > 0 {
		ref = pos[0]
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	p, err := resolveProviderByIDOrName(database, id, ref)
	if err != nil {
		return c.errf("find provider: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"provider": p})
		return 0
	}
	hdrBytes, _ := json.Marshal(p.ExtraHeaders)
	rows := [][]string{
		{"ID", strconv.FormatInt(p.ID, 10)},
		{"Name", p.Name},
		{"Type", p.Type},
		{"Base URL", p.BaseURL},
		{"Enabled", strconv.FormatBool(p.Enabled)},
		{"Has API Key", strconv.FormatBool(p.HasAPIKey)},
		{"API Key", p.APIKeyMasked},
		{"Extra Headers", string(hdrBytes)},
		{"Created", p.CreatedAt.Local().Format("2006-01-02 15:04:05")},
		{"Updated", p.UpdatedAt.Local().Format("2006-01-02 15:04:05")},
	}
	c.printTable([]string{"FIELD", "VALUE"}, rows)
	return 0
}

func defaultBaseURLForType(pType string) string {
	for _, pr := range providers.Presets() {
		if strings.EqualFold(pr.Type, pType) {
			return pr.DefaultBaseURL
		}
	}
	return ""
}

func (c *CLI) cmdProviderAdd(args []string) int {
	fs := c.newFlagSet("provider add", "Usage: sprouter provider add --name <name> --type <type> [flags]")
	var (
		name        string
		pType       string
		baseURL     string
		apiKey      string
		apiKeyEnv   string
		apiKeyStdin bool
		headersKV   kvMapFlag
		headersJSON string
		enabled     = true
		disabled    bool
	)
	fs.StringVar(&name, "name", "", "Provider display name (required)")
	fs.StringVar(&pType, "type", "", "Provider type: openai|gemini|anthropic|openrouter|ollama|nvidia|custom (required)")
	fs.StringVar(&baseURL, "base-url", "", "Provider API base URL (defaults to preset URL for --type)")
	fs.StringVar(&apiKey, "api-key", "", "Provider API key")
	fs.StringVar(&apiKeyEnv, "api-key-env", "", "Read provider API key from environment variable")
	fs.BoolVar(&apiKeyStdin, "api-key-stdin", false, "Read provider API key from stdin")
	fs.Var(&headersKV, "header", "Extra HTTP header as KEY=VALUE (repeatable)")
	fs.StringVar(&headersJSON, "headers-json", "", "Extra HTTP headers as JSON object (or @path)")
	fs.BoolVar(&enabled, "enabled", true, "Enable provider")
	fs.BoolVar(&disabled, "disabled", false, "Create provider disabled")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	name = strings.TrimSpace(name)
	pType = strings.ToLower(strings.TrimSpace(pType))
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" && pType != "" {
		baseURL = defaultBaseURLForType(pType)
	}
	if name == "" || pType == "" || baseURL == "" {
		return c.errf("--name, --type, and --base-url (or known preset --type) are required")
	}

	if apiKeyStdin {
		v, err := c.readStdinAll()
		if err != nil {
			return c.errf("read api key from stdin: %v", err)
		}
		apiKey = strings.TrimSpace(v)
	} else if apiKeyEnv != "" {
		apiKey = strings.TrimSpace(os.Getenv(apiKeyEnv))
		if apiKey == "" {
			return c.errf("environment variable %q is empty or unset", apiKeyEnv)
		}
	}

	headers := map[string]string{}
	if strings.TrimSpace(headersJSON) != "" {
		if err := parseJSONOrAtFile(headersJSON, &headers); err != nil {
			return c.errf("invalid --headers-json: %v", err)
		}
	}
	for k, v := range headersKV {
		headers[k] = v
	}

	if disabled {
		enabled = false
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	p, err := database.CreateProvider(name, pType, baseURL, apiKey, headers, enabled)
	if err != nil {
		return c.errf("create provider: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"provider": p})
		return 0
	}
	if c.Global.Quiet {
		fmt.Fprintln(c.Stdout, p.ID)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Created provider #%d: %s (%s, %s)\n", p.ID, p.Name, p.Type, p.BaseURL)
	return 0
}

func (c *CLI) cmdProviderUpdate(args []string) int {
	fs := c.newFlagSet("provider update", "Usage: sprouter provider update --id <id> [flags]")
	var (
		id           int64
		name         optString
		pType        optString
		baseURL      optString
		apiKey       optString
		apiKeyEnv    string
		apiKeyStdin  bool
		clearAPIKey  bool
		headersKV    kvMapFlag
		headersJSON  optString
		clearHeaders bool
		enabled      optBool
	)
	fs.Int64Var(&id, "id", 0, "Provider ID")
	fs.Var(optStringFlag{&name}, "name", "New provider name")
	fs.Var(optStringFlag{&pType}, "type", "New provider type")
	fs.Var(optStringFlag{&baseURL}, "base-url", "New base URL")
	fs.Var(optStringFlag{&apiKey}, "api-key", "New provider API key")
	fs.StringVar(&apiKeyEnv, "api-key-env", "", "Read new API key from environment variable")
	fs.BoolVar(&apiKeyStdin, "api-key-stdin", false, "Read new API key from stdin")
	fs.BoolVar(&clearAPIKey, "clear-api-key", false, "Clear stored API key")
	fs.Var(&headersKV, "header", "Set/override extra header as KEY=VALUE (repeatable)")
	fs.Var(optStringFlag{&headersJSON}, "headers-json", "Replace extra headers with JSON object (or @path)")
	fs.BoolVar(&clearHeaders, "clear-headers", false, "Clear all extra headers")
	fs.Var(optBoolFlag{&enabled}, "enabled", "Set enabled state (true|false)")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ref := ""
	if len(pos) > 0 {
		ref = pos[0]
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	existing, err := resolveProviderByIDOrName(database, id, ref)
	if err != nil {
		return c.errf("find provider: %v", err)
	}

	newName := existing.Name
	if name.Set {
		newName = strings.TrimSpace(name.Val)
	}
	newType := existing.Type
	if pType.Set {
		newType = strings.ToLower(strings.TrimSpace(pType.Val))
	}
	newBaseURL := existing.BaseURL
	if baseURL.Set {
		newBaseURL = strings.TrimSpace(baseURL.Val)
	}
	newEnabled := existing.Enabled
	if enabled.Set {
		newEnabled = enabled.Val
	}

	var newKeyPtr *string
	if clearAPIKey {
		empty := ""
		newKeyPtr = &empty
	} else if apiKeyStdin {
		v, rErr := c.readStdinAll()
		if rErr != nil {
			return c.errf("read api key from stdin: %v", rErr)
		}
		trimmed := strings.TrimSpace(v)
		newKeyPtr = &trimmed
	} else if apiKeyEnv != "" {
		v := strings.TrimSpace(os.Getenv(apiKeyEnv))
		if v == "" {
			return c.errf("environment variable %q is empty or unset", apiKeyEnv)
		}
		newKeyPtr = &v
	} else if apiKey.Set {
		v := strings.TrimSpace(apiKey.Val)
		newKeyPtr = &v
	}

	newHeaders := map[string]string{}
	if !clearHeaders && !headersJSON.Set {
		for k, v := range existing.ExtraHeaders {
			newHeaders[k] = v
		}
	}
	if headersJSON.Set {
		if err := parseJSONOrAtFile(headersJSON.Val, &newHeaders); err != nil {
			return c.errf("invalid --headers-json: %v", err)
		}
	}
	for k, v := range headersKV {
		newHeaders[k] = v
	}

	updated, err := database.UpdateProvider(existing.ID, newName, newType, newBaseURL, newKeyPtr, newHeaders, newEnabled)
	if err != nil {
		return c.errf("update provider: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"provider": updated})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Updated provider #%d: %s (%s, enabled=%v)\n", updated.ID, updated.Name, updated.BaseURL, updated.Enabled)
	}
	return 0
}

func (c *CLI) cmdProviderSetEnabled(args []string, en bool) int {
	verb := "enable"
	if !en {
		verb = "disable"
	}
	fs := c.newFlagSet("provider "+verb, fmt.Sprintf("Usage: sprouter provider %s (--id <id> | <id-or-name>)", verb))
	var id int64
	fs.Int64Var(&id, "id", 0, "Provider ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ref := ""
	if len(pos) > 0 {
		ref = pos[0]
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	existing, err := resolveProviderByIDOrName(database, id, ref)
	if err != nil {
		return c.errf("find provider: %v", err)
	}
	updated, err := database.UpdateProvider(existing.ID, existing.Name, existing.Type, existing.BaseURL, nil, existing.ExtraHeaders, en)
	if err != nil {
		return c.errf("%s provider: %v", verb, err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"provider": updated})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Provider #%d (%s) enabled=%v\n", updated.ID, updated.Name, updated.Enabled)
	}
	return 0
}

func (c *CLI) cmdProviderDelete(args []string) int {
	fs := c.newFlagSet("provider delete", "Usage: sprouter provider delete (--id <id> | <id-or-name>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Provider ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ref := ""
	if len(pos) > 0 {
		ref = pos[0]
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	existing, err := resolveProviderByIDOrName(database, id, ref)
	if err != nil {
		return c.errf("find provider: %v", err)
	}
	if err := database.DeleteProvider(existing.ID); err != nil {
		return c.errf("delete provider: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "deleted_id": existing.ID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Deleted provider #%d (%s)\n", existing.ID, existing.Name)
	}
	return 0
}

func (c *CLI) cmdProviderModels(args []string) int {
	fs := c.newFlagSet("provider models", "Usage: sprouter provider models (--id <id> | <id-or-name>) [--filter <substr>]")
	var id int64
	var filter string
	var timeoutSec optDurationSec
	fs.Int64Var(&id, "id", 0, "Provider ID")
	fs.StringVar(&filter, "filter", "", "Filter model IDs containing substring (case-insensitive)")
	fs.Var(optDurationSecFlag{&timeoutSec}, "timeout", "Upstream discovery timeout (default 15s)")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ref := ""
	if len(pos) > 0 {
		ref = pos[0]
	}

	database, cfg, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	p, err := resolveProviderByIDOrName(database, id, ref)
	if err != nil {
		return c.errf("find provider: %v", err)
	}

	to := 15 * time.Second
	if timeoutSec.Set && timeoutSec.Val > 0 {
		to = time.Duration(timeoutSec.Val) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), to)
	defer cancel()

	reg := providers.NewRegistry(to)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	models, err := reg.AdapterFor(p.Type).ListModels(ctx, providers.ProviderConfig{
		ProviderID:   p.ID,
		ProviderName: p.Name,
		ProviderType: p.Type,
		BaseURL:      p.BaseURL,
		APIKey:       p.APIKey,
		ExtraHeaders: p.ExtraHeaders,
	})
	if err != nil {
		return c.errf("list models from %s: %v", p.Name, err)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })

	f := strings.ToLower(strings.TrimSpace(filter))
	if f != "" {
		filtered := make([]providers.ModelInfo, 0, len(models))
		for _, m := range models {
			if strings.Contains(strings.ToLower(m.ID), f) || strings.Contains(strings.ToLower(m.DisplayName), f) {
				filtered = append(filtered, m)
			}
		}
		models = filtered
	}

	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"provider_id": p.ID, "provider_name": p.Name, "models": models})
		return 0
	}
	if c.Global.Quiet {
		for _, m := range models {
			fmt.Fprintln(c.Stdout, m.ID)
		}
		return 0
	}
	rows := make([][]string, 0, len(models))
	for _, m := range models {
		rows = append(rows, []string{m.ID, m.DisplayName, m.OwnedBy})
	}
	c.printTable([]string{"MODEL ID", "DISPLAY NAME", "OWNED BY"}, rows)
	return 0
}
