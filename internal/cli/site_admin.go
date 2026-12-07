package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/creght-dev/creght-cli/internal/creght"
)

// Site administration commands: Func run logs, redirects, analytics, site login
// users and renames. Each resolves its site (or project) the way version does,
// so --site_id is optional inside a pulled workspace.

// resolveProjectTarget returns --project_id when given, otherwise the project
// of the site resolved from --site_id or the workspace.
func (r *invocation) resolveProjectTarget(fs *flag.FlagSet, projectID string, siteID string, dir string, quiet bool) (string, error) {
	if id := strings.TrimSpace(projectID); id != "" {
		return id, nil
	}
	pid, _, _, err := r.resolveSiteTarget(fs, siteID, dir, quiet)
	if err != nil {
		return "", fmt.Errorf("%w (or pass --project_id)", err)
	}
	return pid, nil
}

// parseInterspersed parses flags that may come before, between or after the
// positional arguments (creght redirect add /a /b --type=302) and returns the
// positionals in order. Everything after a bare -- is positional.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positionals, nil
		}
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			return append(positionals, rest...), nil
		}
		positionals = append(positionals, rest[0])
		args = rest[1:]
	}
}

func printRaw(r *invocation, raw json.RawMessage) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		_, err = fmt.Fprintln(r.out, string(raw))
		return err
	}
	return r.printJSON(v)
}

// oneLine flattens text for a table cell and cuts it at max runes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if max > 0 && len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return s
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// ---- creght func logs ----

func runFuncLogs(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("func logs")
	siteID, dir := siteTargetFlags(fs)
	key := fs.String("key", "", "only runs of this Func")
	onlyError := fs.Bool("only_error", false, "only failed runs")
	before := fs.String("before", "", "only runs before this RFC3339 time")
	limit := fs.Int("limit", 20, "max runs to return")
	console := fs.Bool("console", false, "also print each run's console output")
	jsonOut := fs.Bool("json", false, "print the raw response as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("func logs does not accept positional arguments; use --key=<func>")
	}
	if *limit < 1 || *limit > 200 {
		return fmt.Errorf("--limit must be between 1 and 200")
	}
	if b := strings.TrimSpace(*before); b != "" {
		if _, err := time.Parse(time.RFC3339Nano, b); err != nil {
			return fmt.Errorf("--before must be an RFC3339 time such as 2026-12-07T10:00:00Z")
		}
	}

	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, *jsonOut)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	res, raw, err := client.GetFuncRunLogs(ctx, projectID, creght.FuncRunLogQuery{
		SiteID:    realSiteID,
		Key:       normalizeFuncLogKey(*key),
		OnlyError: *onlyError,
		Before:    strings.TrimSpace(*before),
		Limit:     *limit,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printRaw(r, raw)
	}
	printFuncRunLogs(r.out, res, *limit, *console)
	return nil
}

// normalizeFuncLogKey accepts the file path an author has in hand
// (backend/func/booking.ts) as well as the bare key.
func normalizeFuncLogKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.TrimPrefix(key, "/")
	key = strings.TrimPrefix(key, "backend/func/")
	for _, ext := range []string{".ts", ".js"} {
		key = strings.TrimSuffix(key, ext)
	}
	return key
}

func printFuncRunLogs(out io.Writer, res creght.FuncRunLogList, limit int, console bool) {
	if len(res.List) == 0 {
		if res.RetentionDays > 0 {
			fmt.Fprintf(out, "No Func runs found. Run logs are kept for %d days.\n", res.RetentionDays)
		} else {
			fmt.Fprintln(out, "No Func runs found.")
		}
		return
	}
	if console {
		for i, run := range res.List {
			if i > 0 {
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "%s  %s  %s  %s  %s\n", run.HappenAt.Local().Format("2006-01-02 15:04:05"), funcLabel(run), dash(run.Source), runStatus(run), formatDurationMs(run.DurationMs))
			if run.Path != "" {
				fmt.Fprintf(out, "  path: %s\n", run.Path)
			}
			if run.Error != "" {
				fmt.Fprintf(out, "  error: %s\n", run.Error)
			}
			for _, entry := range run.Logs {
				fmt.Fprintf(out, "  [%s] %s\n", entry.Level, strings.ReplaceAll(entry.Text, "\n", "\n    "))
			}
			if run.LogsTruncated {
				fmt.Fprintln(out, "  (console output truncated)")
			}
		}
	} else {
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "TIME\tFUNC\tSOURCE\tSTATUS\tDURATION\tERROR")
		for _, run := range res.List {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", run.HappenAt.Local().Format("2006-01-02 15:04:05"), funcLabel(run), dash(run.Source), runStatus(run), formatDurationMs(run.DurationMs), dash(oneLine(run.Error, 80)))
		}
		_ = tw.Flush()
	}
	if len(res.List) >= limit {
		last := res.List[len(res.List)-1].HappenAt
		fmt.Fprintf(out, "\nOlder runs: add --before=%s\n", last.Format(time.RFC3339Nano))
	}
}

func funcLabel(run creght.FuncRunLog) string {
	key := strings.TrimPrefix(run.FuncKey, "/")
	if run.Method != "" && run.Method != "main" {
		return key + "." + run.Method
	}
	return key
}

func runStatus(run creght.FuncRunLog) string {
	if run.Ok {
		return "ok"
	}
	return "error"
}

func formatDurationMs(ms float64) string {
	if ms >= 1000 {
		return strconv.FormatFloat(ms/1000, 'f', 2, 64) + "s"
	}
	return strconv.FormatFloat(ms, 'f', 0, 64) + "ms"
}

// ---- creght redirect ----

func runRedirectList(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("redirect list")
	siteID, dir := siteTargetFlags(fs)
	jsonOut := fs.Bool("json", false, "print the raw rules as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("redirect list does not accept positional arguments")
	}
	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, *jsonOut)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	res, raw, err := client.GetSiteRedirects(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printRaw(r, raw)
	}
	printRedirects(r.out, res.Redirects)
	return nil
}

func printRedirects(out io.Writer, rules []creght.RedirectRecord) {
	if len(rules) == 0 {
		fmt.Fprintln(out, "No redirects. Add one with creght redirect add <from> <to>.")
		return
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "FROM\tTO\tTYPE")
	for _, rule := range rules {
		fmt.Fprintf(tw, "%s\t%s\t%d\n", rule.From, rule.To, redirectType(rule))
	}
	_ = tw.Flush()
}

func redirectType(rule creght.RedirectRecord) int {
	if rule.Type == 302 {
		return 302
	}
	return 301
}

// redirectMatches mirrors the backend matcher: an exact path, or a prefix
// written as /prefix/* that also matches /prefix itself.
func redirectMatches(from string, path string) bool {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if from == path {
		return true
	}
	if strings.HasSuffix(from, "/*") {
		prefix := strings.TrimSuffix(from, "/*")
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	return false
}

func validateRedirect(rule creght.RedirectRecord) error {
	if !strings.HasPrefix(rule.From, "/") {
		return fmt.Errorf("<from> must be a path starting with /, e.g. /old-page or /blog/*")
	}
	if strings.Contains(rule.From, "*") && (!strings.HasSuffix(rule.From, "/*") || strings.Count(rule.From, "*") > 1) {
		return fmt.Errorf("<from> supports one wildcard, only as a trailing /* (e.g. /blog/*)")
	}
	if strings.TrimSpace(rule.To) == "" {
		return fmt.Errorf("<to> is required")
	}
	if rule.Type != 301 && rule.Type != 302 {
		return fmt.Errorf("--type must be 301 or 302")
	}
	// A target that the rule itself matches again would loop forever. External
	// URLs never match since they do not start with /.
	if rule.From == rule.To || (strings.HasPrefix(rule.To, "/") && redirectMatches(rule.From, strings.Replace(rule.To, "*", "x", 1))) {
		return fmt.Errorf("redirect %s -> %s would loop: the target matches the rule again", rule.From, rule.To)
	}
	return nil
}

func runRedirectAdd(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("redirect add")
	siteID, dir := siteTargetFlags(fs)
	typ := fs.Int("type", 301, "301 (permanent) or 302 (temporary)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return fmt.Errorf("usage: creght redirect add <from> <to> [--type=301|302]")
	}
	rule := creght.RedirectRecord{From: strings.TrimSpace(pos[0]), To: strings.TrimSpace(pos[1]), Type: *typ}
	if err := validateRedirect(rule); err != nil {
		return err
	}

	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, false)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	current, _, err := client.GetSiteRedirects(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	rules := append([]creght.RedirectRecord{}, current.Redirects...)
	replaced := false
	for i := range rules {
		if rules[i].From == rule.From {
			rules[i] = rule
			replaced = true
		}
	}
	if !replaced {
		rules = append(rules, rule)
	}
	if err := client.PutSiteRedirects(ctx, projectID, realSiteID, rules); err != nil {
		return err
	}
	verb := "Added"
	if replaced {
		verb = "Updated"
	}
	fmt.Fprintf(r.out, "%s redirect %s -> %s (%d) on %s/%s\n", verb, rule.From, rule.To, rule.Type, projectID, realSiteID)
	return nil
}

func runRedirectRemove(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("redirect remove")
	siteID, dir := siteTargetFlags(fs)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: creght redirect remove <from>")
	}
	from := strings.TrimSpace(pos[0])

	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, false)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	current, _, err := client.GetSiteRedirects(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	kept := make([]creght.RedirectRecord, 0, len(current.Redirects))
	for _, rule := range current.Redirects {
		if rule.From != from {
			kept = append(kept, rule)
		}
	}
	if len(kept) == len(current.Redirects) {
		return fmt.Errorf("no redirect from %s; see creght redirect list", from)
	}
	if len(kept) == 0 {
		err = client.DeleteSiteRedirects(ctx, projectID, realSiteID)
	} else {
		err = client.PutSiteRedirects(ctx, projectID, realSiteID, kept)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Removed redirect from %s on %s/%s\n", from, projectID, realSiteID)
	return nil
}

// ---- creght stats ----

type statsFlags struct {
	siteID, dir, from, to *string
	days, limit           *int
	jsonOut               *bool
}

func addStatsRunnerFlags(fs *flag.FlagSet, defaultLimit int) statsFlags {
	siteID, dir := siteTargetFlags(fs)
	return statsFlags{
		siteID:  siteID,
		dir:     dir,
		from:    fs.String("from", "", "first day, YYYY-MM-DD"),
		to:      fs.String("to", "", "last day, YYYY-MM-DD (default today)"),
		days:    fs.Int("days", 7, "number of days up to --to when --from is not given"),
		limit:   fs.Int("limit", defaultLimit, "top N rows per list"),
		jsonOut: fs.Bool("json", false, "print the raw response as JSON"),
	}
}

type statWindow struct {
	from, to time.Time // local midnight of the first and last day
}

func (w statWindow) rangeFor(limit int) creght.StatRange {
	end := w.to.AddDate(0, 0, 1).Add(-time.Second)
	return creght.StatRange{StartAt: w.from.Unix(), EndAt: end.Unix(), Limit: limit}
}

func (w statWindow) String() string {
	return w.from.Format("2006-01-02") + " to " + w.to.Format("2006-01-02")
}

func parseStatWindow(from string, to string, days int, now time.Time) (statWindow, error) {
	parseDay := func(name, v string) (time.Time, error) {
		t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(v), now.Location())
		if err != nil {
			return time.Time{}, fmt.Errorf("--%s must be a date like 2026-12-01", name)
		}
		return t, nil
	}
	var w statWindow
	if strings.TrimSpace(to) == "" {
		w.to = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	} else {
		t, err := parseDay("to", to)
		if err != nil {
			return w, err
		}
		w.to = t
	}
	if strings.TrimSpace(from) == "" {
		if days < 1 {
			return w, fmt.Errorf("--days must be at least 1")
		}
		w.from = w.to.AddDate(0, 0, -(days - 1))
	} else {
		t, err := parseDay("from", from)
		if err != nil {
			return w, err
		}
		w.from = t
	}
	if w.from.After(w.to) {
		return w, fmt.Errorf("--from is after --to")
	}
	return w, nil
}

// prepareStats parses the shared stats flags and resolves the site.
func prepareStats(ctx context.Context, name string, args []string, defaultLimit int) (*invocation, *creght.Client, statsFlags, statWindow, string, string, error) {
	r := invocationFor(ctx)
	fs := r.flags(name)
	f := addStatsRunnerFlags(fs, defaultLimit)
	if err := fs.Parse(args); err != nil {
		return nil, nil, f, statWindow{}, "", "", err
	}
	if fs.NArg() != 0 {
		return nil, nil, f, statWindow{}, "", "", fmt.Errorf("%s does not accept positional arguments", name)
	}
	w, err := parseStatWindow(*f.from, *f.to, *f.days, time.Now())
	if err != nil {
		return nil, nil, f, statWindow{}, "", "", err
	}
	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *f.siteID, *f.dir, *f.jsonOut)
	if err != nil {
		return nil, nil, f, statWindow{}, "", "", err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return nil, nil, f, statWindow{}, "", "", err
	}
	return r, client, f, w, projectID, realSiteID, nil
}

func runStatsOverview(ctx context.Context, args []string) error {
	r, client, f, w, projectID, siteID, err := prepareStats(ctx, "stats", args, 5)
	if err != nil {
		return err
	}
	res, raw, err := client.GetSiteVisitOverview(ctx, projectID, siteID, w.rangeFor(*f.limit))
	if err != nil {
		return err
	}
	if *f.jsonOut {
		return printRaw(r, raw)
	}
	printStatsOverview(r.out, res, w, *f.limit)
	return nil
}

// statsDimensions orders the overview breakdowns and names them for people.
var statsDimensions = []struct{ key, title string }{
	{"url", "Top pages"},
	{"referrer_host", "Referrers"},
	{"channel", "Channels"},
	{"country", "Countries"},
	{"city", "Cities"},
	{"device_type", "Devices"},
	{"browser", "Browsers"},
	{"os", "Operating systems"},
}

func printStatsOverview(out io.Writer, res creght.SiteVisitOverview, w statWindow, limit int) {
	fmt.Fprintf(out, "Visits %s\n", w)
	fmt.Fprintf(out, "Page views %d   Visitors %d   IPs %d\n", res.Summary.PvCount, res.Summary.UvCount, res.Summary.IpCount)
	if len(res.Trend) > 0 {
		fmt.Fprintln(out)
		printVisitDays(out, res.Trend)
	}
	known := map[string]bool{}
	for _, dim := range statsDimensions {
		known[dim.key] = true
		printBreakdown(out, dim.title, res.Breakdowns[dim.key], limit)
	}
	for key, rows := range res.Breakdowns {
		if !known[key] {
			printBreakdown(out, key, rows, limit)
		}
	}
}

func printBreakdown(out io.Writer, title string, rows []creght.VisitCount, limit int) {
	if len(rows) == 0 {
		return
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	fmt.Fprintf(out, "\n%s\n", title)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  VALUE\tPV\tUV")
	for _, row := range rows {
		fmt.Fprintf(tw, "  %s\t%d\t%d\n", dash(oneLine(row.Key, 70)), row.PvCount, row.UvCount)
	}
	_ = tw.Flush()
}

func printVisitDays(out io.Writer, days []creght.VisitCount) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DAY\tPV\tUV\tIP")
	for _, d := range days {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\n", formatStatDay(d.Day), d.PvCount, d.UvCount, d.IpCount)
	}
	_ = tw.Flush()
}

// formatStatDay turns the backend's 20240504 into 2024-05-04.
func formatStatDay(day string) string {
	if len(day) == 8 {
		return day[:4] + "-" + day[4:6] + "-" + day[6:]
	}
	return day
}

func runStatsVisits(ctx context.Context, args []string) error {
	r, client, f, w, projectID, siteID, err := prepareStats(ctx, "stats visits", args, 5)
	if err != nil {
		return err
	}
	days, raw, err := client.GetSiteVisitStat(ctx, projectID, siteID, w.rangeFor(0))
	if err != nil {
		return err
	}
	if *f.jsonOut {
		return printRaw(r, raw)
	}
	fmt.Fprintf(r.out, "Daily visits %s\n", w)
	if len(days) == 0 {
		fmt.Fprintln(r.out, "No visits recorded in this range.")
		return nil
	}
	printVisitDays(r.out, days)
	return nil
}

func runStatsEvents(ctx context.Context, args []string) error {
	r, client, f, w, projectID, siteID, err := prepareStats(ctx, "stats events", args, 50)
	if err != nil {
		return err
	}
	events, raw, err := client.GetSiteEventStat(ctx, projectID, siteID, w.rangeFor(*f.limit))
	if err != nil {
		return err
	}
	if *f.jsonOut {
		return printRaw(r, raw)
	}
	fmt.Fprintf(r.out, "Custom events %s\n", w)
	if len(events) == 0 {
		fmt.Fprintln(r.out, "No custom events recorded in this range.")
		return nil
	}
	tw := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EVENT\tCOUNT\tVISITORS")
	for _, e := range events {
		fmt.Fprintf(tw, "%s\t%d\t%d\n", e.Key, e.PvCount, e.UvCount)
	}
	return tw.Flush()
}

func runStatsProject(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("stats project")
	f := addStatsRunnerFlags(fs, 0)
	projectIDFlag := fs.String("project_id", "", "project id (default: the project of --site_id or the workspace)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("stats project does not accept positional arguments")
	}
	w, err := parseStatWindow(*f.from, *f.to, *f.days, time.Now())
	if err != nil {
		return err
	}
	projectID, err := r.resolveProjectTarget(fs, *projectIDFlag, *f.siteID, *f.dir, *f.jsonOut)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	sites, raw, err := client.GetProjectVisitStat(ctx, projectID, w.rangeFor(0))
	if err != nil {
		return err
	}
	if *f.jsonOut {
		return printRaw(r, raw)
	}
	fmt.Fprintf(r.out, "Visits per site of %s, %s\n", projectID, w)
	if len(sites) == 0 {
		fmt.Fprintln(r.out, "No sites with visit data.")
		return nil
	}
	tw := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SITE\tNAME\tPV\tUV\tIP")
	for _, s := range sites {
		var total creght.VisitCount
		for _, d := range s.Stat {
			total.PvCount += d.PvCount
			total.UvCount += d.UvCount
			total.IpCount += d.IpCount
		}
		fmt.Fprintf(tw, "%s/%s\t%s\t%d\t%d\t%d\n", projectID, s.SiteID, dash(s.Name), total.PvCount, total.UvCount, total.IpCount)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(r.out, "UV and IP are summed per day, so a returning visitor counts once per day.")
	return nil
}

// ---- creght auth users ----

type authUserFlags struct {
	projectID, siteID, dir *string
}

func addAuthUserRunnerFlags(fs *flag.FlagSet) authUserFlags {
	siteID, dir := siteTargetFlags(fs)
	return authUserFlags{
		projectID: fs.String("project_id", "", "project id (default: the project of --site_id or the workspace)"),
		siteID:    siteID,
		dir:       dir,
	}
}

func (f authUserFlags) resolve(r *invocation, fs *flag.FlagSet, quiet bool) (string, *creght.Client, error) {
	projectID, err := r.resolveProjectTarget(fs, *f.projectID, *f.siteID, *f.dir, quiet)
	if err != nil {
		return "", nil, err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return "", nil, err
	}
	return projectID, client, nil
}

// resolveAuthUserID accepts a user id, or an email / account that matches
// exactly one user.
func resolveAuthUserID(ctx context.Context, client *creght.Client, projectID string, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("a user id or email is required")
	}
	if !strings.Contains(ref, "@") {
		return ref, nil
	}
	res, _, err := client.ListAuthUsers(ctx, projectID, creght.AuthUserQuery{Search: ref, Limit: 50})
	if err != nil {
		return "", err
	}
	var matches []creght.AuthUser
	for _, u := range res.List {
		if strings.EqualFold(u.Email, ref) || strings.EqualFold(u.Account, ref) {
			matches = append(matches, u)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no site user with email or account %s", ref)
	case 1:
		return string(matches[0].ID), nil
	default:
		return "", fmt.Errorf("%d site users match %s; pass the user id instead", len(matches), ref)
	}
}

func runAuthUsersList(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("auth users list")
	f := addAuthUserRunnerFlags(fs)
	search := fs.String("search", "", "search account, email, phone or name")
	status := fs.String("status", "", "enabled or disabled")
	orderBy := fs.String("order_by", "", "created_at, last_login_at or id, optionally with asc|desc")
	limit := fs.Int("limit", 50, "max users to return")
	offset := fs.Int("offset", 0, "users to skip")
	jsonOut := fs.Bool("json", false, "print the raw response as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("auth users list does not accept positional arguments")
	}
	if s := strings.TrimSpace(*status); s != "" && s != "enabled" && s != "disabled" {
		return fmt.Errorf("--status must be enabled or disabled")
	}
	projectID, client, err := f.resolve(r, fs, *jsonOut)
	if err != nil {
		return err
	}
	res, raw, err := client.ListAuthUsers(ctx, projectID, creght.AuthUserQuery{
		Search:  strings.TrimSpace(*search),
		Status:  strings.TrimSpace(*status),
		OrderBy: strings.TrimSpace(*orderBy),
		Limit:   *limit,
		Offset:  *offset,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printRaw(r, raw)
	}
	if len(res.List) == 0 {
		fmt.Fprintf(r.out, "No site users (total %d).\n", res.Total)
		return nil
	}
	tw := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tACCOUNT\tEMAIL\tNAME\tSTATUS\tLAST LOGIN\tCREATED")
	for _, u := range res.List {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", u.ID, dash(u.Account), dash(u.Email), dash(oneLine(u.Name, 30)), dash(u.Status), formatOptionalTime(u.LastLoginAt), formatTime(u.CreatedAt))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	shown := int64(*offset + len(res.List))
	if shown < res.Total {
		fmt.Fprintf(r.out, "\nShowing %d-%d of %d; next page: --offset=%d\n", *offset+1, shown, res.Total, shown)
	} else {
		fmt.Fprintf(r.out, "\n%d users\n", res.Total)
	}
	return nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func formatOptionalTime(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return formatTime(*t)
}

func runAuthUsersGet(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("auth users get")
	f := addAuthUserRunnerFlags(fs)
	jsonOut := fs.Bool("json", false, "print the raw user as JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: creght auth users get <user_id|email>")
	}
	projectID, client, err := f.resolve(r, fs, *jsonOut)
	if err != nil {
		return err
	}
	userID, err := resolveAuthUserID(ctx, client, projectID, pos[0])
	if err != nil {
		return err
	}
	u, raw, err := client.GetAuthUser(ctx, projectID, userID)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printRaw(r, raw)
	}
	tw := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"id", string(u.ID)},
		{"account", dash(u.Account)},
		{"email", dash(u.Email)},
		{"phone", dash(u.Phone)},
		{"name", dash(u.Name)},
		{"status", dash(u.Status)},
		{"last login", formatOptionalTime(u.LastLoginAt)},
		{"created", formatTime(u.CreatedAt)},
	} {
		fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1])
	}
	if p := strings.TrimSpace(string(u.Profile)); p != "" && p != "null" && p != "{}" {
		fmt.Fprintf(tw, "profile:\t%s\n", p)
	}
	return tw.Flush()
}

const generatedPasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func generatePassword(n int) (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(generatedPasswordAlphabet)))
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(generatedPasswordAlphabet[idx.Int64()])
	}
	return b.String(), nil
}

// passwordStdin is a variable so tests can feed it.
var passwordStdin io.Reader = os.Stdin

func runAuthUsersResetPassword(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("auth users reset-password")
	f := addAuthUserRunnerFlags(fs)
	password := fs.String("password", "", "the new password (visible in shell history; prefer --password-stdin)")
	fromStdin := fs.Bool("password-stdin", false, "read the new password from the first line of stdin")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: creght auth users reset-password <user_id|email> [--password-stdin | --password=<pw>]")
	}
	if *fromStdin && *password != "" {
		return fmt.Errorf("pass either --password or --password-stdin, not both")
	}

	newPassword := *password
	generated := false
	if *fromStdin {
		line, err := bufio.NewReader(passwordStdin).ReadString('\n')
		if err != nil && err != io.EOF {
			return fmt.Errorf("read password from stdin: %w", err)
		}
		newPassword = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(newPassword) == "" {
			return fmt.Errorf("stdin gave an empty password")
		}
	} else if newPassword == "" {
		p, err := generatePassword(16)
		if err != nil {
			return fmt.Errorf("generate password: %w", err)
		}
		newPassword, generated = p, true
	} else if strings.TrimSpace(newPassword) == "" {
		return fmt.Errorf("--password is empty")
	}

	projectID, client, err := f.resolve(r, fs, false)
	if err != nil {
		return err
	}
	userID, err := resolveAuthUserID(ctx, client, projectID, pos[0])
	if err != nil {
		return err
	}
	if err := client.ResetAuthUserPassword(ctx, projectID, userID, newPassword); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Password reset for site user %s\n", userID)
	if generated {
		fmt.Fprintf(r.out, "New password (shown only once): %s\n", newPassword)
	}
	return nil
}

func runAuthUsersUnlock(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("auth users unlock")
	f := addAuthUserRunnerFlags(fs)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: creght auth users unlock <user_id|email>")
	}
	projectID, client, err := f.resolve(r, fs, false)
	if err != nil {
		return err
	}
	userID, err := resolveAuthUserID(ctx, client, projectID, pos[0])
	if err != nil {
		return err
	}
	cleared, err := client.UnlockAuthUserLogin(ctx, projectID, userID)
	if err != nil {
		return err
	}
	if cleared == 0 {
		fmt.Fprintf(r.out, "Site user %s was not locked out; nothing to clear\n", userID)
	} else {
		fmt.Fprintf(r.out, "Cleared %d login lock(s) for site user %s\n", cleared, userID)
	}
	return nil
}

// ---- renames ----

func runProjectRename(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("project rename")
	siteID, dir := siteTargetFlags(fs)
	projectIDFlag := fs.String("project_id", "", "project id (default: the project of --site_id or the workspace)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return fmt.Errorf("usage: creght project rename <new name> [--project_id=<id>]")
	}
	name := strings.TrimSpace(pos[0])
	projectID, err := r.resolveProjectTarget(fs, *projectIDFlag, *siteID, *dir, false)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	if err := client.RenameProject(ctx, projectID, name); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Renamed project %s to %q\n", projectID, name)
	return nil
}

func runSiteRename(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	fs := r.flags("site rename")
	siteID, dir := siteTargetFlags(fs)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return fmt.Errorf("usage: creght site rename <new name> [--site_id=<project_id>/<site_id>]")
	}
	name := strings.TrimSpace(pos[0])
	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, false)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	if err := client.RenameSite(ctx, projectID, realSiteID, name); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Renamed site %s/%s to %q\n", projectID, realSiteID, name)
	return nil
}
