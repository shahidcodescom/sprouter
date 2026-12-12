package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

func (c *CLI) cmdRoute(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(rest) == 0 || helpReq {
		c.printRouteUsage()
		if helpReq {
			return 0
		}
		return 2
	}
	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "list", "ls":
		return c.cmdRouteList(subArgs)
	case "get", "show":
		return c.cmdRouteGet(subArgs)
	case "add", "create":
		return c.cmdRouteAdd(subArgs)
	case "update", "edit":
		return c.cmdRouteUpdate(subArgs)
	case "enable":
		return c.cmdRouteSetEnabled(subArgs, true)
	case "disable":
		return c.cmdRouteSetEnabled(subArgs, false)
	case "delete", "rm":
		return c.cmdRouteDelete(subArgs)
	case "reorder":
		return c.cmdRouteReorder(subArgs)
	case "pin":
		return c.cmdRoutePin(subArgs, true)
	case "unpin":
		return c.cmdRoutePin(subArgs, false)
	case "probe":
		return c.cmdRouteProbe(subArgs)
	case "probe-failed":
		return c.cmdRouteProbeFailed(subArgs)
	case "ignore", "snooze":
		return c.cmdRouteIgnore(subArgs)
	case "unignore", "unsnooze":
		return c.cmdRouteUnignore(subArgs)
	case "dismiss-alert":
		return c.cmdRouteDismissAlert(subArgs)
	case "speed-check":
		return c.cmdRouteSpeedCheck(subArgs)
	case "help", "-h", "--help":
		c.printRouteUsage()
		return 0
	default:
		return c.errf("unknown route subcommand %q", sub)
	}
}

func (c *CLI) printRouteUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter route <subcommand> [flags]

Subcommands:
  list           List routes (supports --capability, --language, --status, --enabled-only)
  get            Show detailed route info including last error & raw response
  add            Add a model route to a provider
  update         Update a route (partial updates supported)
  enable         Enable a route
  disable        Disable a route
  delete         Delete a route
  reorder        Reorder route priorities
  pin            Pin a route as primary (sets routing_mode=pinned)
  unpin          Unpin route (resets routing_mode=priority)
  probe          Probe a single route health check now
  probe-failed   Probe all failed non-ignored routes now
  ignore         Snooze health checks & alerts for a route (--duration)
  unignore       Clear snooze/ignore window for a route
  dismiss-alert  Dismiss active outage alert for a route
  speed-check    Run concurrent speed benchmark across all active routes
`)
}

func combineRouteTags(caps, langs []string) []string {
	normCaps := db.NormalizeCapabilities(caps)
	normLangs := db.NormalizeLanguages(langs)
	out := make([]string, 0, len(normCaps)+len(normLangs))
	seen := make(map[string]bool, len(normCaps)+len(normLangs))
	for _, x := range normCaps {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	for _, x := range normLangs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func (c *CLI) cmdRouteList(args []string) int {
	fs := c.newFlagSet("route list", "Usage: sprouter route list [--capability <tag>] [--language <lang>] [--status healthy|failed] [--enabled-only]")
	var (
		caps        stringSliceFlag
		langs       stringSliceFlag
		status      string
		enabledOnly bool
	)
	fs.Var(&caps, "capability", "Filter by required capability (repeatable or comma-separated)")
	fs.Var(&caps, "capabilities", "Alias for --capability")
	fs.Var(&langs, "language", "Filter by supported language (repeatable or comma-separated)")
	fs.Var(&langs, "languages", "Alias for --language")
	fs.StringVar(&status, "status", "", "Filter by status: healthy | failed")
	fs.BoolVar(&enabledOnly, "enabled-only", false, "Only show enabled routes with enabled providers")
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

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, err := database.ListRoutesMetadata(thresh)
	if err != nil {
		return c.errf("list routes: %v", err)
	}

	reqCaps := db.NormalizeCapabilities(caps)
	reqLangs := db.NormalizeLanguages(langs)
	stFilter := strings.ToLower(strings.TrimSpace(status))

	filtered := make([]db.Route, 0, len(routes))
	for _, rt := range routes {
		if enabledOnly && (!rt.Enabled || !rt.ProviderEnabled) {
			continue
		}
		if stFilter != "" && !strings.EqualFold(rt.Status, stFilter) {
			continue
		}
		if !router.RouteSupportsRequirements(rt, reqCaps, reqLangs) {
			continue
		}
		filtered = append(filtered, rt)
	}

	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"routes": filtered})
		return 0
	}
	c.printRoutesTable(filtered)
	return 0
}

func (c *CLI) printRoutesTable(routes []db.Route) {
	rows := make([][]string, 0, len(routes))
	for _, rt := range routes {
		en := "yes"
		if !rt.Enabled {
			en = "no"
		} else if !rt.ProviderEnabled {
			en = "prov-off"
		}
		spdRank := "-"
		if rt.SpeedRank > 0 {
			spdRank = fmt.Sprintf("#%d (%dms)", rt.SpeedRank, rt.SpeedLatencyMs)
		}
		ign := "-"
		if rt.IsIgnored {
			ign = formatDurSec(rt.IgnoreRemainingSec)
		}
		caps := "-"
		if len(rt.Capabilities) > 0 {
			caps = strings.Join(rt.Capabilities, ",")
		}
		price := "-"
		if rt.InputCostPer1M > 0 || rt.OutputCostPer1M > 0 {
			price = fmt.Sprintf("$%.2f/$%.2f", rt.InputCostPer1M, rt.OutputCostPer1M)
		}
		rows = append(rows, []string{
			strconv.FormatInt(rt.ID, 10),
			strconv.Itoa(rt.Priority),
			rt.ProviderName,
			rt.ModelName,
			en,
			func() string {
				if rt.IsCoolingDown {
					return fmt.Sprintf("cooldown(%ds)", rt.CooldownRemainingSec)
				}
				return rt.Status
			}(),
			fmt.Sprintf("%dms", rt.AvgLatencyMs),
			spdRank,
			price,
			fmt.Sprintf("%d/%d", rt.TotalRequests, rt.TotalFailures),
			ign,
			caps,
		})
	}
	c.printTable([]string{"ID", "PRI", "PROVIDER", "MODEL", "EN", "STATUS", "AVG LAT", "SPEED", "$/1M(IN/OUT)", "REQ/FAIL", "IGNORED", "CAPABILITIES"}, rows)
}

func parseRouteIDArg(id int64, pos []string) (int64, error) {
	if id > 0 {
		return id, nil
	}
	if len(pos) > 0 {
		parsed, err := strconv.ParseInt(strings.TrimSpace(pos[0]), 10, 64)
		if err != nil || parsed <= 0 {
			return 0, fmt.Errorf("invalid route id %q", pos[0])
		}
		return parsed, nil
	}
	return 0, errors.New("route --id is required")
}

func (c *CLI) cmdRouteGet(args []string) int {
	fs := c.newFlagSet("route get", "Usage: sprouter route get (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, err := database.GetRouteMetadata(routeID, thresh)
	if err != nil {
		return c.errf("get route: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": rt})
		return 0
	}
	rows := [][]string{
		{"ID", strconv.FormatInt(rt.ID, 10)},
		{"Provider", fmt.Sprintf("#%d %s (%s)", rt.ProviderID, rt.ProviderName, rt.ProviderType)},
		{"Provider Enabled", strconv.FormatBool(rt.ProviderEnabled)},
		{"Model Name", rt.ModelName},
		{"Display Name", rt.DisplayName},
		{"Priority", strconv.Itoa(rt.Priority)},
		{"Timeout Sec", strconv.Itoa(rt.TimeoutSec)},
		{"Input Cost / 1M", fmt.Sprintf("$%.4f", rt.InputCostPer1M)},
		{"Output Cost / 1M", fmt.Sprintf("$%.4f", rt.OutputCostPer1M)},
		{"Capabilities", strings.Join(rt.Capabilities, ", ")},
		{"Enabled", strconv.FormatBool(rt.Enabled)},
		{"Status", rt.Status},
		{"Cooldown", fmt.Sprintf("%v (remaining %ds)", rt.IsCoolingDown, rt.CooldownRemainingSec)},
		{"Last Error Class", rt.LastErrorClass},
		{"Is Alerting", strconv.FormatBool(rt.IsAlerting)},
		{"Down Seconds", strconv.FormatInt(rt.DownSeconds, 10)},
		{"Ignored", fmt.Sprintf("%v (remaining %ds)", rt.IsIgnored, rt.IgnoreRemainingSec)},
		{"Avg Latency", fmt.Sprintf("%dms", rt.AvgLatencyMs)},
		{"Speed Rank / Lat", fmt.Sprintf("#%d / %dms", rt.SpeedRank, rt.SpeedLatencyMs)},
		{"Requests / Failures", fmt.Sprintf("%d / %d (consecutive: %d)", rt.TotalRequests, rt.TotalFailures, rt.ConsecutiveFailures)},
		{"Last Checked", formatTimeShort(rt.LastCheckedAt)},
		{"Last Success", formatTimeShort(rt.LastSuccessAt)},
		{"Last Error", rt.LastError},
	}
	c.printTable([]string{"FIELD", "VALUE"}, rows)
	if rt.LastRawResponse != "" {
		fmt.Fprintf(c.Stdout, "\nLast Raw Response:\n%s\n", rt.LastRawResponse)
	}
	return 0
}

func (c *CLI) cmdRouteAdd(args []string) int {
	fs := c.newFlagSet("route add", "Usage: sprouter route add --provider <id-or-name> --model <model> [flags]")
	var (
		providerID   int64
		providerRef  string
		modelName    string
		displayName  string
		priority     int
		timeoutSec   optDurationSec
		caps         stringSliceFlag
		langs        stringSliceFlag
		inputCost    float64
		outputCost   float64
		autoPrice    bool
		enabled      = true
		disabled     bool
	)
	fs.Int64Var(&providerID, "provider-id", 0, "Provider ID")
	fs.StringVar(&providerRef, "provider", "", "Provider ID or exact name")
	fs.StringVar(&modelName, "model", "", "Upstream model ID/name (required)")
	fs.StringVar(&displayName, "display-name", "", "Display label (defaults to model name)")
	fs.IntVar(&priority, "priority", 0, "Priority rank (1 = highest; 0 = append at end)")
	fs.Var(optDurationSecFlag{&timeoutSec}, "timeout", "Per-route fallback timeout (e.g. 30, 30s; 0 = use global)")
	fs.Var(&caps, "capability", "Capability tag (repeatable or comma-separated)")
	fs.Var(&caps, "capabilities", "Alias for --capability")
	fs.Var(&langs, "language", "Language tag (repeatable or comma-separated)")
	fs.Var(&langs, "languages", "Alias for --language")
	fs.Float64Var(&inputCost, "input-cost", 0, "Input token cost in USD per 1M tokens")
	fs.Float64Var(&outputCost, "output-cost", 0, "Output token cost in USD per 1M tokens")
	fs.BoolVar(&autoPrice, "auto-price", false, "Auto-populate token pricing from built-in catalog when costs are 0")
	fs.BoolVar(&enabled, "enabled", true, "Enable route")
	fs.BoolVar(&disabled, "disabled", false, "Create route disabled")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	modelName = strings.TrimSpace(modelName)
	displayName = strings.TrimSpace(displayName)
	if modelName == "" || (providerID <= 0 && strings.TrimSpace(providerRef) == "") {
		return c.errf("--provider (or --provider-id) and --model are required")
	}
	if disabled {
		enabled = false
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	prov, err := resolveProviderByIDOrName(database, providerID, providerRef)
	if err != nil {
		return c.errf("resolve provider: %v", err)
	}

	if autoPrice && inputCost == 0 && outputCost == 0 {
		if preset, ok := db.LookupPricingPreset(prov.Type, modelName); ok {
			inputCost = preset.InputCostPer1M
			outputCost = preset.OutputCostPer1M
		}
	}

	allCaps := combineRouteTags(caps, langs)
	rt, err := database.CreateRouteWithPricing(prov.ID, modelName, displayName, priority, enabled, int(timeoutSec.Val), allCaps, inputCost, outputCost)
	if err != nil {
		return c.errf("create route: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": rt})
		return 0
	}
	if c.Global.Quiet {
		fmt.Fprintln(c.Stdout, rt.ID)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Created route #%d: %s / %s (priority=%d, capabilities=%s)\n",
		rt.ID, rt.ProviderName, rt.ModelName, rt.Priority, strings.Join(rt.Capabilities, ","))
	return 0
}

func (c *CLI) cmdRouteUpdate(args []string) int {
	fs := c.newFlagSet("route update", "Usage: sprouter route update --id <id> [flags]")
	var (
		id          int64
		providerID  int64
		providerRef optString
		modelName   optString
		displayName optString
		priority    optInt
		timeoutSec  optDurationSec
		caps        stringSliceFlag
		langs       stringSliceFlag
		addCaps     stringSliceFlag
		removeCaps  stringSliceFlag
		clearCaps   bool
		inputCost   optFloat64
		outputCost  optFloat64
		autoPrice   bool
		enabled     optBool
	)
	fs.Int64Var(&id, "id", 0, "Route ID")
	fs.Int64Var(&providerID, "provider-id", 0, "New provider ID")
	fs.Var(optStringFlag{&providerRef}, "provider", "New provider ID or exact name")
	fs.Var(optStringFlag{&modelName}, "model", "New upstream model name")
	fs.Var(optStringFlag{&displayName}, "display-name", "New display name")
	fs.Var(optIntFlag{&priority}, "priority", "New priority rank")
	fs.Var(optDurationSecFlag{&timeoutSec}, "timeout", "New per-route timeout (0 = use global)")
	fs.Var(&caps, "capability", "Replace capabilities (repeatable or comma-separated)")
	fs.Var(&caps, "capabilities", "Alias for --capability")
	fs.Var(&langs, "language", "Language tags to include when replacing or adding")
	fs.Var(&langs, "languages", "Alias for --language")
	fs.Var(&addCaps, "add-capability", "Add capability/language tag(s) without removing existing ones")
	fs.Var(&removeCaps, "remove-capability", "Remove capability/language tag(s)")
	fs.BoolVar(&clearCaps, "clear-capabilities", false, "Clear all capability/language tags")
	fs.Var(optFloat64Flag{&inputCost}, "input-cost", "Input token cost in USD per 1M tokens")
	fs.Var(optFloat64Flag{&outputCost}, "output-cost", "Output token cost in USD per 1M tokens")
	fs.BoolVar(&autoPrice, "auto-price", false, "Auto-populate token pricing from built-in catalog")
	fs.Var(optBoolFlag{&enabled}, "enabled", "Set enabled state (true|false)")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	existing, err := database.GetRouteMetadata(routeID, 60)
	if err != nil {
		return c.errf("find route: %v", err)
	}

	newProvID := existing.ProviderID
	if providerID > 0 || providerRef.Set {
		prov, pErr := resolveProviderByIDOrName(database, providerID, providerRef.Val)
		if pErr != nil {
			return c.errf("resolve provider: %v", pErr)
		}
		newProvID = prov.ID
	}
	newModel := existing.ModelName
	if modelName.Set {
		newModel = strings.TrimSpace(modelName.Val)
	}
	newDisplay := existing.DisplayName
	if displayName.Set {
		newDisplay = strings.TrimSpace(displayName.Val)
	}
	newPri := existing.Priority
	if priority.Set {
		newPri = priority.Val
	}
	newTimeout := existing.TimeoutSec
	if timeoutSec.Set {
		newTimeout = int(timeoutSec.Val)
	}
	newEnabled := existing.Enabled
	if enabled.Set {
		newEnabled = enabled.Val
	}

	var capsPtr *[]string
	if clearCaps {
		empty := []string{}
		capsPtr = &empty
	} else if len(caps) > 0 {
		combined := combineRouteTags(caps, langs)
		capsPtr = &combined
	} else if len(addCaps) > 0 || len(removeCaps) > 0 || len(langs) > 0 {
		cur := append([]string{}, existing.Capabilities...)
		if len(addCaps) > 0 {
			cur = append(cur, db.NormalizeCapabilities(addCaps)...)
		}
		if len(langs) > 0 {
			cur = append(cur, db.NormalizeLanguages(langs)...)
		}
		cur = db.NormalizeCapabilities(cur)
		if len(removeCaps) > 0 {
			remSet := map[string]bool{}
			for _, r := range combineRouteTags(removeCaps, removeCaps) {
				remSet[r] = true
			}
			kept := make([]string, 0, len(cur))
			for _, x := range cur {
				if !remSet[x] {
					kept = append(kept, x)
				}
			}
			cur = kept
		}
		capsPtr = &cur
	}

	var inCostPtr, outCostPtr *float64
	if autoPrice {
		provType := existing.ProviderType
		if newProvID != existing.ProviderID {
			if p, pErr := database.GetProvider(newProvID); pErr == nil {
				provType = p.Type
			}
		}
		if preset, ok := db.LookupPricingPreset(provType, newModel); ok {
			vIn := preset.InputCostPer1M
			vOut := preset.OutputCostPer1M
			inCostPtr = &vIn
			outCostPtr = &vOut
		}
	}
	if inputCost.Set {
		v := inputCost.Val
		inCostPtr = &v
	}
	if outputCost.Set {
		v := outputCost.Val
		outCostPtr = &v
	}

	updated, err := database.UpdateRouteWithPricing(existing.ID, newProvID, newModel, newDisplay, newPri, newEnabled, newTimeout, capsPtr, inCostPtr, outCostPtr)
	if err != nil {
		return c.errf("update route: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": updated})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Updated route #%d: %s / %s (priority=%d, enabled=%v)\n",
			updated.ID, updated.ProviderName, updated.ModelName, updated.Priority, updated.Enabled)
	}
	return 0
}

func (c *CLI) cmdRouteSetEnabled(args []string, en bool) int {
	verb := "enable"
	if !en {
		verb = "disable"
	}
	fs := c.newFlagSet("route "+verb, fmt.Sprintf("Usage: sprouter route %s (--id <id> | <id>)", verb))
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	existing, err := database.GetRouteMetadata(routeID, 60)
	if err != nil {
		return c.errf("find route: %v", err)
	}
	updated, err := database.UpdateRouteWithCapabilities(existing.ID, existing.ProviderID, existing.ModelName, existing.DisplayName, existing.Priority, en, existing.TimeoutSec, nil)
	if err != nil {
		return c.errf("%s route: %v", verb, err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": updated})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Route #%d (%s / %s) enabled=%v\n", updated.ID, updated.ProviderName, updated.ModelName, updated.Enabled)
	}
	return 0
}

func (c *CLI) cmdRouteDelete(args []string) int {
	fs := c.newFlagSet("route delete", "Usage: sprouter route delete (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.DeleteRoute(routeID); err != nil {
		return c.errf("delete route: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "deleted_id": routeID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Deleted route #%d\n", routeID)
	}
	return 0
}

func (c *CLI) cmdRouteReorder(args []string) int {
	fs := c.newFlagSet("route reorder", "Usage: sprouter route reorder (--ids 1,2,3 | <id1> <id2> ...)")
	var idsRaw string
	fs.StringVar(&idsRaw, "ids", "", "Comma-separated ordered route IDs")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	var tokens []string
	if strings.TrimSpace(idsRaw) != "" {
		tokens = strings.Split(idsRaw, ",")
	} else {
		tokens = pos
	}
	ordered := make([]int64, 0, len(tokens))
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		v, pErr := strconv.ParseInt(tok, 10, 64)
		if pErr != nil || v <= 0 {
			return c.errf("invalid route id %q", tok)
		}
		ordered = append(ordered, v)
	}
	if len(ordered) == 0 {
		return c.errf("provide ordered route IDs via --ids or positional arguments")
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.ReorderRoutes(ordered); err != nil {
		return c.errf("reorder routes: %v", err)
	}
	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, _ := database.ListRoutesMetadata(thresh)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"routes": routes})
		return 0
	}
	c.printRoutesTable(routes)
	return 0
}

func (c *CLI) cmdRoutePin(args []string, pin bool) int {
	if !pin {
		fs := c.newFlagSet("route unpin", "Usage: sprouter route unpin")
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
		s.RoutingMode = "priority"
		s.PinnedRouteID = nil
		updated, err := database.UpdateSettings(*s)
		if err != nil {
			return c.errf("unpin route: %v", err)
		}
		if c.Global.JSON {
			_ = c.printJSON(map[string]any{"settings": updated})
			return 0
		}
		if !c.Global.Quiet {
			fmt.Fprintln(c.Stdout, "Unpinned primary route (routing_mode=priority)")
		}
		return 0
	}

	fs := c.newFlagSet("route pin", "Usage: sprouter route pin (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID to pin")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if _, err := database.GetRouteMetadata(routeID, 60); err != nil {
		return c.errf("find route: %v", err)
	}
	s, err := database.GetSettings()
	if err != nil {
		return c.errf("get settings: %v", err)
	}
	s.RoutingMode = "pinned"
	s.PinnedRouteID = &routeID
	updated, err := database.UpdateSettings(*s)
	if err != nil {
		return c.errf("pin route: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"settings": updated})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Pinned route #%d (routing_mode=pinned)\n", routeID)
	}
	return 0
}

func (c *CLI) cmdRouteProbe(args []string) int {
	fs := c.newFlagSet("route probe", "Usage: sprouter route probe (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, cfg, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	reg := providers.NewRegistry(25 * time.Second)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	hw := router.NewHealthWorker(database, reg)
	probeErr := hw.ProbeRoute(context.Background(), routeID)

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, getErr := database.GetRouteMetadata(routeID, thresh)
	if getErr != nil {
		return c.errf("get route: %v", getErr)
	}

	errStr := ""
	if probeErr != nil {
		errStr = probeErr.Error()
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"route":   rt,
			"healthy": probeErr == nil,
			"error":   errStr,
		})
		if probeErr != nil {
			return 1
		}
		return 0
	}
	if probeErr != nil {
		fmt.Fprintf(c.Stdout, "Route #%d (%s / %s): FAILED (%s)\n", rt.ID, rt.ProviderName, rt.ModelName, errStr)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Route #%d (%s / %s): HEALTHY (avg_latency=%dms)\n", rt.ID, rt.ProviderName, rt.ModelName, rt.AvgLatencyMs)
	return 0
}

func (c *CLI) cmdRouteProbeFailed(args []string) int {
	fs := c.newFlagSet("route probe-failed", "Usage: sprouter route probe-failed")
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

	reg := providers.NewRegistry(25 * time.Second)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	hw := router.NewHealthWorker(database, reg)
	probed := hw.ProbeAllFailed(context.Background())

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, _ := database.ListRoutesMetadata(thresh)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"probed": probed, "routes": routes})
		return 0
	}
	fmt.Fprintf(c.Stdout, "Probed %d failed route(s).\n", probed)
	if len(routes) > 0 {
		c.printRoutesTable(routes)
	}
	return 0
}

func (c *CLI) cmdRouteIgnore(args []string) int {
	fs := c.newFlagSet("route ignore", "Usage: sprouter route ignore --id <id> --duration <dur>")
	var id int64
	var dur optDurationSec
	fs.Int64Var(&id, "id", 0, "Route ID")
	fs.Var(optDurationSecFlag{&dur}, "duration", "Ignore duration (e.g. 300, 15m, 2h, 1d; 0 clears)")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}
	if !dur.Set {
		return c.errf("--duration is required (e.g. --duration 30m)")
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.SetRouteIgnore(routeID, dur.Val); err != nil {
		return c.errf("ignore route: %v", err)
	}
	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, _ := database.GetRouteMetadata(routeID, thresh)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": rt})
		return 0
	}
	if !c.Global.Quiet {
		if dur.Val <= 0 {
			fmt.Fprintf(c.Stdout, "Cleared ignore on route #%d\n", routeID)
		} else {
			fmt.Fprintf(c.Stdout, "Ignored route #%d for %s\n", routeID, formatDurSec(dur.Val))
		}
	}
	return 0
}

func (c *CLI) cmdRouteUnignore(args []string) int {
	fs := c.newFlagSet("route unignore", "Usage: sprouter route unignore (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.SetRouteIgnore(routeID, 0); err != nil {
		return c.errf("unignore route: %v", err)
	}
	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, _ := database.GetRouteMetadata(routeID, thresh)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"route": rt})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Cleared ignore on route #%d\n", routeID)
	}
	return 0
}

func (c *CLI) cmdRouteDismissAlert(args []string) int {
	fs := c.newFlagSet("route dismiss-alert", "Usage: sprouter route dismiss-alert (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Route ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.DismissRouteAlert(routeID); err != nil {
		return c.errf("dismiss alert: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "route_id": routeID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Dismissed alert for route #%d\n", routeID)
	}
	return 0
}

func (c *CLI) cmdRouteSpeedCheck(args []string) int {
	fs := c.newFlagSet("route speed-check", "Usage: sprouter route speed-check")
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

	reg := providers.NewRegistry(25 * time.Second)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	sc := router.NewSpeedChecker(database, reg)
	results, err := sc.RunSpeedCheck(context.Background())
	if err != nil {
		return c.errf("speed check: %v", err)
	}

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, _ := database.ListRoutesMetadata(thresh)
	checks, _ := database.ListSpeedChecks(30)
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{
			"checked":      len(results),
			"routes":       routes,
			"speed_checks": checks,
		})
		return 0
	}
	fmt.Fprintf(c.Stdout, "Benchmarked %d route(s).\n", len(results))
	if len(routes) > 0 {
		c.printRoutesTable(routes)
	}
	return 0
}
