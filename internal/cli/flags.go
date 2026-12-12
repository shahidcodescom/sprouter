package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	*s = append(*s, val)
	return nil
}

type kvMapFlag map[string]string

func (m *kvMapFlag) String() string {
	if m == nil || len(*m) == 0 {
		return ""
	}
	parts := make([]string, 0, len(*m))
	for k, v := range *m {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, ",")
}

func (m *kvMapFlag) Set(val string) error {
	idx := strings.IndexByte(val, '=')
	if idx <= 0 {
		return fmt.Errorf("expected KEY=VALUE, got %q", val)
	}
	k := strings.TrimSpace(val[:idx])
	v := strings.TrimSpace(val[idx+1:])
	if k == "" {
		return fmt.Errorf("header key cannot be empty in %q", val)
	}
	if *m == nil {
		*m = make(map[string]string)
	}
	(*m)[k] = v
	return nil
}

type optString struct {
	Set bool
	Val string
}

func (o *optString) String() string { return o.Val }
func (o *optString) SetValue(v string) error {
	o.Val = v
	o.Set = true
	return nil
}

// Implement flag.Value cleanly with Set method
type optStringFlag struct{ *optString }

func (f optStringFlag) String() string {
	if f.optString == nil {
		return ""
	}
	return f.Val
}
func (f optStringFlag) Set(v string) error {
	f.Val = v
	f.optString.Set = true
	return nil
}

type optBool struct {
	Set bool
	Val bool
}

type optBoolFlag struct{ *optBool }

func (f optBoolFlag) String() string {
	if f.optBool == nil {
		return "false"
	}
	return strconv.FormatBool(f.Val)
}
func (f optBoolFlag) IsBoolFlag() bool { return true }
func (f optBoolFlag) Set(v string) error {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return err
	}
	f.Val = b
	f.optBool.Set = true
	return nil
}

type optInt struct {
	Set bool
	Val int
}

type optIntFlag struct{ *optInt }

func (f optIntFlag) String() string {
	if f.optInt == nil {
		return "0"
	}
	return strconv.Itoa(f.Val)
}
func (f optIntFlag) Set(v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return err
	}
	f.Val = n
	f.optInt.Set = true
	return nil
}

type optInt64 struct {
	Set bool
	Val int64
}

type optInt64Flag struct{ *optInt64 }

func (f optInt64Flag) String() string {
	if f.optInt64 == nil {
		return "0"
	}
	return strconv.FormatInt(f.Val, 10)
}
func (f optInt64Flag) Set(v string) error {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return err
	}
	f.Val = n
	f.optInt64.Set = true
	return nil
}

type optFloat64 struct {
	Set bool
	Val float64
}

type optFloat64Flag struct{ *optFloat64 }

func (f optFloat64Flag) String() string {
	if f.optFloat64 == nil {
		return "0"
	}
	return strconv.FormatFloat(f.Val, 'f', -1, 64)
}
func (f optFloat64Flag) Set(v string) error {
	x, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return err
	}
	f.Val = x
	f.optFloat64.Set = true
	return nil
}

type optDurationSec struct {
	Set bool
	Val int64
}

type optDurationSecFlag struct{ *optDurationSec }

func (f optDurationSecFlag) String() string {
	if f.optDurationSec == nil {
		return "0s"
	}
	return fmt.Sprintf("%ds", f.Val)
}
func (f optDurationSecFlag) Set(v string) error {
	sec, err := parseDurationSec(v)
	if err != nil {
		return err
	}
	f.Val = sec
	f.optDurationSec.Set = true
	return nil
}

// parseDurationSec parses either an integer number of seconds ("300"),
// a Go duration ("5m", "2h30m", "30s"), or day suffix ("1d", "7d").
func parseDurationSec(raw string) (int64, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, errors.New("duration cannot be empty")
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0, errors.New("duration cannot be negative")
		}
		return n, nil
	}
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		if f, err := strconv.ParseFloat(numStr, 64); err == nil && f >= 0 {
			return int64(f * 86400), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use seconds like 300 or units like 5m, 2h, 1d)", raw)
	}
	if d < 0 {
		return 0, errors.New("duration cannot be negative")
	}
	return int64(d.Seconds()), nil
}

type boolFlag interface {
	flag.Value
	IsBoolFlag() bool
}

// parseFlagsInterspersed parses flags anywhere in args (before or after positional arguments).
func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	flagArgs := make([]string, 0, len(args))
	posArgs := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				flagArgs = append(flagArgs, a)
				continue
			}
			f := fs.Lookup(name)
			if f != nil {
				if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
					flagArgs = append(flagArgs, a)
					continue
				}
				flagArgs = append(flagArgs, a)
				if i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
				continue
			}
			// Unknown or -h/-help: pass to fs.Parse so stdlib produces standard error/help
			flagArgs = append(flagArgs, a)
			continue
		}
		posArgs = append(posArgs, a)
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	posArgs = append(posArgs, fs.Args()...)
	return posArgs, nil
}

func (c *CLI) newFlagSet(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	fs.Usage = func() {
		if usage != "" {
			fmt.Fprintln(c.Stderr, usage)
		}
		fmt.Fprintln(c.Stderr, "Flags:")
		fs.PrintDefaults()
	}
	c.addGlobalFlags(fs)
	return fs
}

func (c *CLI) addGlobalFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.Global.EnvFile, "env-file", c.Global.EnvFile, "Path to .env file (overrides ENV_FILE)")
	fs.StringVar(&c.Global.DBPath, "db", c.Global.DBPath, "Path to SQLite database file (overrides DB_PATH)")
	fs.StringVar(&c.Global.DBPath, "db-path", c.Global.DBPath, "Alias for --db")
	fs.StringVar(&c.Global.EncryptionKey, "encryption-key", c.Global.EncryptionKey, "AES-256-GCM encryption secret (overrides API_KEY_ENCRYPTION_KEY)")
	fs.BoolVar(&c.Global.JSON, "json", c.Global.JSON, "Output JSON")
	fs.BoolVar(&c.Global.Quiet, "quiet", c.Global.Quiet, "Minimal output")
	fs.BoolVar(&c.Global.Quiet, "q", c.Global.Quiet, "Shorthand for --quiet")
}

// extractLeadingGlobalFlags parses leading global flags before a subcommand name.
// It stops at the first non-flag token or unknown flag so subcommands handle their own flags.
func extractLeadingGlobalFlags(args []string, g *GlobalOptions) (rest []string, helpReq bool, versionReq bool, err error) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			return args[i:], helpReq, versionReq, nil
		}
		if a == "-h" || a == "--help" {
			helpReq = true
			i++
			continue
		}
		if a == "-v" || a == "--version" {
			versionReq = true
			i++
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			break
		}

		name := strings.TrimLeft(a, "-")
		val := ""
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			val = name[eq+1:]
			name = name[:eq]
			hasEq = true
		}

		consumeVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("flag needs an argument: %s", a)
			}
			i++
			return args[i], nil
		}

		switch name {
		case "env-file":
			v, e := consumeVal()
			if e != nil {
				return nil, false, false, e
			}
			g.EnvFile = v
		case "db", "db-path":
			v, e := consumeVal()
			if e != nil {
				return nil, false, false, e
			}
			g.DBPath = v
		case "encryption-key":
			v, e := consumeVal()
			if e != nil {
				return nil, false, false, e
			}
			g.EncryptionKey = v
		case "json":
			if hasEq {
				b, e := strconv.ParseBool(val)
				if e != nil {
					return nil, false, false, fmt.Errorf("invalid boolean value %q for --json", val)
				}
				g.JSON = b
			} else {
				g.JSON = true
			}
		case "quiet", "q":
			if hasEq {
				b, e := strconv.ParseBool(val)
				if e != nil {
					return nil, false, false, fmt.Errorf("invalid boolean value %q for --%s", val, name)
				}
				g.Quiet = b
			} else {
				g.Quiet = true
			}
		default:
			// Unknown leading flag (e.g. a serve flag like --port)
			return args[i:], helpReq, versionReq, nil
		}
		i++
	}
	return args[i:], helpReq, versionReq, nil
}

func (c *CLI) printJSON(v any) error {
	enc := json.NewEncoder(c.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (c *CLI) printTable(headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(c.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	seps := make([]string, len(headers))
	for i, h := range headers {
		seps[i] = strings.Repeat("-", len(h))
	}
	fmt.Fprintln(tw, strings.Join(seps, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

func (c *CLI) errf(format string, args ...any) int {
	msg := fmt.Sprintf(format, args...)
	if c.Global.JSON {
		_ = json.NewEncoder(c.Stdout).Encode(map[string]any{"error": msg})
		return 1
	}
	fmt.Fprintf(c.Stderr, "Error: %s\n", msg)
	return 1
}

func (c *CLI) confirm(prompt string) bool {
	fmt.Fprintf(c.Stderr, "%s [y/N]: ", prompt)
	reader := bufio.NewReader(c.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func (c *CLI) readStdinAll() (string, error) {
	b, err := io.ReadAll(c.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

func (c *CLI) readLinePrompt(prompt string) (string, error) {
	fmt.Fprint(c.Stderr, prompt)
	reader := bufio.NewReader(c.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func isStdinPiped(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return true // non-file reader (e.g. strings.Reader in tests)
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) == 0
}

func parseJSONOrAtFile(raw string, dst any) error {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(s, "@"))
		b, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		s = string(b)
	}
	return json.Unmarshal([]byte(s), dst)
}

func formatTimeShort(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func formatDurSec(sec int64) string {
	if sec <= 0 {
		return "0s"
	}
	if sec%86400 == 0 {
		return fmt.Sprintf("%dd", sec/86400)
	}
	if sec%3600 == 0 {
		return fmt.Sprintf("%dh", sec/3600)
	}
	if sec%60 == 0 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}

func truncateStr(s string, max int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", "")
	if max <= 3 || len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
