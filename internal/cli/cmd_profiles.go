package cli

import (
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"sprouter/internal/db"
)

func (c *CLI) cmdProfile(args []string) int {
	rest, helpReq, _, err := extractLeadingGlobalFlags(args, &c.Global)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(rest) == 0 || helpReq {
		c.printProfileUsage()
		if helpReq {
			return 0
		}
		return 2
	}
	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "list", "ls":
		return c.cmdProfileList(subArgs)
	case "add", "create":
		return c.cmdProfileCreate(subArgs)
	case "update", "edit":
		return c.cmdProfileUpdate(subArgs)
	case "delete", "rm":
		return c.cmdProfileDelete(subArgs)
	case "help", "-h", "--help":
		c.printProfileUsage()
		return 0
	default:
		return c.errf("unknown profile subcommand %q", sub)
	}
}

func (c *CLI) printProfileUsage() {
	fmt.Fprint(c.Stderr, `Usage: sprouter profile <subcommand> [flags]

Subcommands:
  list      List virtual model routing profiles
  add       Create a new routing profile (model alias)
  update    Update a routing profile
  delete    Delete a routing profile
`)
}

func parseRouteIDCSV(vals []string) ([]int64, error) {
	var out []int64
	for _, raw := range vals {
		for _, part := range strings.Split(raw, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			id, err := strconv.ParseInt(trimmed, 10, 64)
			if err != nil || id <= 0 {
				return nil, fmt.Errorf("invalid route id %q", trimmed)
			}
			out = append(out, id)
		}
	}
	return out, nil
}

func (c *CLI) cmdProfileList(args []string) int {
	fs := c.newFlagSet("profile list", "Usage: sprouter profile list")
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

	list, err := database.ListRoutingProfiles()
	if err != nil {
		return c.errf("list profiles: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"profiles": list})
		return 0
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		rids := "-"
		if len(p.RouteIDs) > 0 {
			parts := make([]string, len(p.RouteIDs))
			for i, id := range p.RouteIDs {
				parts[i] = strconv.FormatInt(id, 10)
			}
			rids = strings.Join(parts, ",")
		}
		caps := strings.Join(append(append([]string{}, p.Capabilities...), p.Languages...), ",")
		if caps == "" {
			caps = "-"
		}
		rows = append(rows, []string{
			strconv.FormatInt(p.ID, 10),
			p.Name,
			p.Strategy,
			rids,
			caps,
			strconv.FormatBool(p.Strict),
			strconv.FormatBool(p.Enabled),
			p.Description,
		})
	}
	c.printTable([]string{"ID", "NAME", "STRATEGY", "ROUTE IDS", "CAPS/LANGS", "STRICT", "ENABLED", "DESCRIPTION"}, rows)
	return 0
}

func (c *CLI) cmdProfileCreate(args []string) int {
	fs := c.newFlagSet("profile add", "Usage: sprouter profile add --name <alias> [--strategy priority|fastest|cheapest] [--routes 1,2] [flags]")
	var (
		name        string
		description string
		strategy    string
		routes      stringSliceFlag
		caps        stringSliceFlag
		langs       stringSliceFlag
		strict      bool
		disabled    bool
	)
	fs.StringVar(&name, "name", "", "Virtual model alias name (required, e.g. support-bot)")
	fs.StringVar(&description, "description", "", "Profile description")
	fs.StringVar(&strategy, "strategy", "priority", "Routing strategy: priority | fastest | cheapest")
	fs.Var(&routes, "routes", "Ordered route IDs (comma-separated or repeatable)")
	fs.Var(&caps, "capability", "Default capability tags (comma-separated or repeatable)")
	fs.Var(&langs, "language", "Default language tags (comma-separated or repeatable)")
	fs.BoolVar(&strict, "strict", false, "Only use profile routes (do not fall back outside profile)")
	fs.BoolVar(&disabled, "disabled", false, "Create profile disabled")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	routeIDs, err := parseRouteIDCSV(routes)
	if err != nil {
		return c.errf("%v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	prof, err := database.CreateRoutingProfile(db.RoutingProfile{
		Name:         name,
		Description:  description,
		Strategy:     strategy,
		RouteIDs:     routeIDs,
		Capabilities: caps,
		Languages:    langs,
		Strict:       strict,
		Enabled:      !disabled,
	})
	if err != nil {
		return c.errf("create profile: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"profile": prof})
		return 0
	}
	if c.Global.Quiet {
		fmt.Fprintln(c.Stdout, prof.ID)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Created routing profile #%d: %s (strategy=%s, strict=%v)\n",
		prof.ID, prof.Name, prof.Strategy, prof.Strict)
	return 0
}

func (c *CLI) cmdProfileUpdate(args []string) int {
	fs := c.newFlagSet("profile update", "Usage: sprouter profile update (--id <id> | <id-or-name>) [flags]")
	var (
		id          int64
		name        optString
		description optString
		strategy    optString
		routes      stringSliceFlag
		clearRoutes bool
		caps        stringSliceFlag
		langs       stringSliceFlag
		strict      optBool
		enabled     optBool
	)
	fs.Int64Var(&id, "id", 0, "Profile ID")
	fs.Var(optStringFlag{&name}, "name", "New profile name")
	fs.Var(optStringFlag{&description}, "description", "New description")
	fs.Var(optStringFlag{&strategy}, "strategy", "Routing strategy: priority | fastest | cheapest")
	fs.Var(&routes, "routes", "Replace ordered route IDs")
	fs.BoolVar(&clearRoutes, "clear-routes", false, "Clear explicit route IDs (match all enabled routes)")
	fs.Var(&caps, "capability", "Replace default capabilities")
	fs.Var(&langs, "language", "Replace default languages")
	fs.Var(optBoolFlag{&strict}, "strict", "Set strict mode (true|false)")
	fs.Var(optBoolFlag{&enabled}, "enabled", "Set enabled state (true|false)")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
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

	var existing *db.RoutingProfile
	if id > 0 {
		existing, err = database.GetRoutingProfile(id)
	} else if len(pos) > 0 {
		if parsed, pErr := strconv.ParseInt(strings.TrimSpace(pos[0]), 10, 64); pErr == nil && parsed > 0 {
			existing, err = database.GetRoutingProfile(parsed)
		} else {
			existing, err = database.GetRoutingProfileByName(pos[0])
		}
	} else {
		return c.errf("specify profile --id or name")
	}
	if err != nil {
		return c.errf("find profile: %v", err)
	}

	upd := *existing
	if name.Set {
		upd.Name = name.Val
	}
	if description.Set {
		upd.Description = description.Val
	}
	if strategy.Set {
		upd.Strategy = strategy.Val
	}
	if clearRoutes {
		upd.RouteIDs = []int64{}
	} else if len(routes) > 0 {
		rids, rErr := parseRouteIDCSV(routes)
		if rErr != nil {
			return c.errf("%v", rErr)
		}
		upd.RouteIDs = rids
	}
	if len(caps) > 0 {
		upd.Capabilities = caps
	}
	if len(langs) > 0 {
		upd.Languages = langs
	}
	if strict.Set {
		upd.Strict = strict.Val
	}
	if enabled.Set {
		upd.Enabled = enabled.Val
	}

	prof, err := database.UpdateRoutingProfile(existing.ID, upd)
	if err != nil {
		return c.errf("update profile: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"profile": prof})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Updated profile #%d (%s): strategy=%s strict=%v enabled=%v\n",
			prof.ID, prof.Name, prof.Strategy, prof.Strict, prof.Enabled)
	}
	return 0
}

func (c *CLI) cmdProfileDelete(args []string) int {
	fs := c.newFlagSet("profile delete", "Usage: sprouter profile delete (--id <id> | <id>)")
	var id int64
	fs.Int64Var(&id, "id", 0, "Profile ID")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	profID, err := parseRouteIDArg(id, pos)
	if err != nil {
		return c.errf("invalid profile id: %v", err)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	if err := database.DeleteRoutingProfile(profID); err != nil {
		return c.errf("delete profile: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"ok": true, "deleted_id": profID})
		return 0
	}
	if !c.Global.Quiet {
		fmt.Fprintf(c.Stdout, "Deleted profile #%d\n", profID)
	}
	return 0
}
