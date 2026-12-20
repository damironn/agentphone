// Package cli wires the commands behind cmd/agentphone.
package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/damironn/agentphone/internal/config"
	"github.com/damironn/agentphone/internal/platform/browseruse"
	"github.com/damironn/agentphone/internal/runner"
	"github.com/damironn/agentphone/internal/storage"
)

// Main is the entry point; it returns a process exit code.
func Main(args []string) int {
	if len(args) < 2 {
		usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[1] {
	case "run":
		return cmdRun(ctx, args[2:])
	case "browsers":
		return cmdBrowsers(ctx, args[2:])
	case "messages":
		return cmdMessages(ctx, args[2:])
	case "doctor":
		return cmdDoctor(ctx)
	case "version", "-v", "--version":
		fmt.Println("agentphone 0.1.0")
		return 0
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[1])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `agentphone — AgentPhone signup automation on browser-use cloud browsers

Usage:
  agentphone run         run the signup flow over accounts.txt
  agentphone browsers    list browser-use sessions and their live URLs
  agentphone messages    read inbound messages for a number
  agentphone doctor      validate configuration and API connectivity

Environment (see .env.example):
  BROWSER_USE_API_KEY      browser-use v4 key (required for run/browsers/doctor)
  AP_ACCOUNTS              accounts file, default accounts.txt ("email|password")
  AP_WORKERS               concurrent browsers, default 2
  AP_OUT_DIR               output directory, default out
  AGENTPHONE_COUNTRY       US or CA, default US
  AGENTPHONE_AREA_CODE     optional US area code
  AGENTPHONE_DEMO          skip (default) or call_in
`)
}

func cmdRun(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	accountsPath := fs.String("accounts", "", "accounts file (email|password per line)")
	workers := fs.Int("workers", 0, "concurrent browsers")
	outDir := fs.String("out", "", "output directory")
	country := fs.String("country", "", "number country: US or CA")
	areaCode := fs.String("area-code", "", "US area code (optional)")
	demo := fs.String("demo", "", "demo screen action: skip or call_in")
	apiKey := fs.Bool("api-key", true, "generate an API key in Settings after the number")
	allowNoNumber := fs.Bool("allow-no-number", false, "treat a run without a number as success")
	proxyPool := fs.String("proxy-pool", "", "comma-separated proxy countries, e.g. us,ca,uk,id,de,nl")
	proxyRotate := fs.Bool("proxy-rotate", true, "use a different pool country per account")
	timeout := fs.Int("timeout-min", 0, "browser session timeout in minutes")
	dryRun := fs.Bool("dry-run", false, "validate accounts/config without browsers")
	resume := fs.Bool("resume", true, "skip accounts that already succeeded")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	if *accountsPath != "" {
		cfg.Runner.Accounts = *accountsPath
	}
	if *workers > 0 {
		cfg.Runner.Workers = *workers
	}
	if *outDir != "" {
		cfg.Runner.OutDir = *outDir
	}
	if *country != "" {
		cfg.Flow.Country = *country
	}
	if *areaCode != "" {
		cfg.Flow.AreaCode = *areaCode
	}
	if *demo != "" {
		cfg.Flow.Demo = config.ParseDemoMode(*demo)
	}
	cfg.Flow.CreateAPIKey = *apiKey
	cfg.Flow.AllowNoNumber = *allowNoNumber
	if *proxyPool != "" {
		pool, err := config.ProxyPool(*proxyPool)
		if err != nil {
			fmt.Fprintln(os.Stderr, "proxy pool:", err)
			return 2
		}
		if len(pool) == 0 {
			fmt.Fprintln(os.Stderr, "proxy pool: no valid entries")
			return 2
		}
		cfg.BrowserUse.ProxyPool = pool
	}
	cfg.BrowserUse.ProxyRotate = *proxyRotate
	if *timeout > 0 {
		cfg.BrowserUse.TimeoutMin = *timeout
	}
	cfg.Runner.DryRun = *dryRun
	cfg.Runner.Resume = *resume

	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}

	accounts, err := config.LoadAccounts(cfg.Runner.Accounts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "accounts:", err)
		return 1
	}

	logf := func(format string, a ...any) {
		fmt.Printf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
	}
	logf("accounts: %d from %s | workers: %d | number country: %s | demo: %s",
		len(accounts), cfg.Runner.Accounts, cfg.Runner.Workers, cfg.Flow.Country, cfg.Flow.Demo)
	if len(cfg.BrowserUse.ProxyPool) > 0 {
		mode := "sticky"
		if cfg.BrowserUse.ProxyRotate {
			mode = "rotating"
		}
		logf("proxy pool: %s (%s)", strings.Join(cfg.BrowserUse.ProxyPool, ","), mode)
	} else {
		logf("proxy: %s", cfg.BrowserUse.ProxyCountry)
	}

	store, err := storage.Open(cfg.Runner.OutDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storage:", err)
		return 1
	}
	defer store.Close()
	logf("results: %s", store.Path())

	var secrets *storage.Secrets
	if cfg.Flow.CreateAPIKey {
		secrets, err = storage.OpenSecrets(cfg.Runner.OutDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "secrets:", err)
			return 1
		}
		defer secrets.Close()
		logf("api keys: %s (0600)", secrets.Path())
	}

	bu := browseruse.New(cfg.BrowserUse.APIKey)
	stats, err := runner.New(cfg, bu, store, secrets, logf).Run(ctx, accounts)
	logf("done: %d ok, %d failed, %d skipped (of %d)", stats.Succeeded, stats.Failed, stats.Skipped, stats.Total)
	if err != nil {
		fmt.Fprintln(os.Stderr, "run:", err)
		return 1
	}
	if stats.Failed > 0 {
		return 1
	}
	return 0
}

func cmdBrowsers(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("browsers", flag.ContinueOnError)
	stopID := fs.String("stop", "", "stop this session id")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	if cfg.BrowserUse.APIKey == "" {
		fmt.Fprintln(os.Stderr, "BROWSER_USE_API_KEY is required")
		return 1
	}
	bu := browseruse.New(cfg.BrowserUse.APIKey)

	if *stopID != "" {
		if err := bu.Stop(ctx, *stopID); err != nil {
			fmt.Fprintln(os.Stderr, "stop:", err)
			return 1
		}
		fmt.Println("stopped", *stopID)
		return 0
	}

	records, err := storage.Load(cfg.Runner.OutDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load results:", err)
		return 1
	}
	if len(records) == 0 {
		fmt.Println("no sessions recorded yet in", cfg.Runner.OutDir)
		return 0
	}
	sort.Slice(records, func(i, j int) bool { return records[i].At.After(records[j].At) })

	fmt.Printf("%-38s %-34s %-8s %-6s %s\n", "SESSION", "ACCOUNT", "OK", "STEP", "LIVE / NUMBER")
	for _, r := range records {
		ok := "no"
		if r.OK {
			ok = "yes"
		}
		extra := r.PhoneNumber
		if extra == "" {
			extra = r.LiveURL
		}
		if r.APIKeyPreview != "" {
			extra += "  key=" + r.APIKeyPreview
		}
		fmt.Printf("%-38s %-34s %-8s %-6s %s\n", r.SessionID, r.Email, ok, r.Step, extra)
	}
	return 0
}

func cmdDoctor(ctx context.Context) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	fail := false
	check := func(name string, ok bool, detail string) {
		status := "ok"
		if !ok {
			status = "FAIL"
			fail = true
		}
		fmt.Printf("[%-4s] %-22s %s\n", status, name, detail)
	}

	if cfg.BrowserUse.APIKey == "" {
		check("api key", false, "BROWSER_USE_API_KEY is empty")
	} else {
		check("api key", true, mask(cfg.BrowserUse.APIKey))
	}
	check("session timeout", cfg.BrowserUse.TimeoutMin >= 1 && cfg.BrowserUse.TimeoutMin <= 240,
		fmt.Sprintf("%d min (cap 240)", cfg.BrowserUse.TimeoutMin))
	check("country", cfg.Flow.Country == "US" || cfg.Flow.Country == "CA", cfg.Flow.Country)

	if accounts, err := config.LoadAccounts(cfg.Runner.Accounts); err != nil {
		check("accounts", false, err.Error())
	} else {
		check("accounts", true, fmt.Sprintf("%d in %s", len(accounts), cfg.Runner.Accounts))
	}

	if cfg.BrowserUse.APIKey != "" {
		bu := browseruse.New(cfg.BrowserUse.APIKey)
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		yes := cfg.BrowserUse.SolveCaptchas
		sess, err := bu.Create(cctx, browseruse.CreateBrowserRequest{
			Timeout:       5,
			SolveCaptchas: &yes,
			Metadata:      map[string]string{"project": "agentphone", "purpose": "doctor"},
		}, "")
		if err != nil {
			check("browser-use api", false, err.Error())
		} else {
			detail := sess.Status
			if sess.LiveURL != nil {
				detail += " " + *sess.LiveURL
			}
			check("browser-use api", true, detail)
			if err := bu.Stop(context.WithoutCancel(ctx), sess.ID); err != nil {
				fmt.Println("       (warn) could not stop probe session:", err)
			} else {
				fmt.Println("       probe session stopped:", sess.ID)
			}
		}
	}

	if fail {
		return 1
	}
	return 0
}

func mask(s string) string {
	if len(s) <= 10 {
		return "***"
	}
	return s[:8] + "…" + s[len(s)-4:]
}

// newFlagSet builds a subcommand flag set that prints usage on error.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// exitFor maps a flag parse error to an exit code.
func exitFor(err error) int {
	if err == flag.ErrHelp {
		return 0
	}
	return 2
}
