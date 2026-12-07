package cli

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Cobra registration for the site administration commands in site_admin.go.

func groupCommand(use, short, long string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	if long != "" {
		withLong(long)(cmd)
	}
	return cmd
}

func funcLogsCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{"func", "logs"}, "logs", "List recent Func runs: time, func, status, duration, error.", runFuncLogs, func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.String("key", "", "Only runs of this Func (booking, booking.ts or backend/func/booking.ts).")
		flags.Bool("only_error", false, "Only failed runs.")
		flags.String("before", "", "Only runs before this RFC3339 time; the footer prints the value for the next page.")
		flags.Int("limit", 20, "Max runs to return, 1-200.")
		flags.Bool("console", false, "Also print each run's console output (console.log/warn/error).")
		flags.Bool("json", false, "Print the raw response as JSON.")
	},
		withLong(`List a site's Func runs, newest first, from every source: the editor's Run
dialog, the preview host and the live site. SOURCE tells them apart; a run a
visitor triggered on their phone shows up here as prod.

Each run records its status, duration, error and console output (environment
variable values are redacted before they are stored). The platform keeps run
logs for a limited number of days; an empty result says how many.

--console prints every run with its console output instead of the table.
When as many runs as --limit come back, the footer prints the --before value
that fetches the next older page.`),
		withExample(`  creght func logs
  creght func logs --only_error
  creght func logs --key=booking --console --limit=5
  creght func logs --site_id=<pid>/<sid> --json`))
}

func redirectCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := groupCommand("redirect", "List and manage a site's 301/302 redirects.", `Manage the site's redirect rules. They are served on the live site: a request
to <from> on the site's domains answers with a 301 (permanent, the default) or
302 (temporary) redirect to <to>.

Rules are site settings, not source files: they take effect without push or
publish, and site versions do not include them.

<from> is a path: an exact path (/old-page) or a prefix ending in /* (/blog/*)
that also matches the prefix itself. <to> is a path or a full URL; a * in <to>
is replaced with whatever the /* in <from> matched.

Inside a pulled workspace --site_id is optional.`)
	siteFlags := func(flags *pflag.FlagSet) { addSiteTargetFlags(flags) }
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"redirect", "list"}, "list", "List the site's redirect rules.", runRedirectList, func(flags *pflag.FlagSet) {
		siteFlags(flags)
		flags.Bool("json", false, "Print the raw rules as JSON.")
	}, withExample(`  creght redirect list
  creght redirect list --site_id=<pid>/<sid> --json`)))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"redirect", "add"}, "add <from> <to>", "Add a redirect, or change the target of an existing <from>.", runRedirectAdd, func(flags *pflag.FlagSet) {
		siteFlags(flags)
		flags.Int("type", 301, "301 (permanent) or 302 (temporary).")
	}, withLong(`Add a redirect rule served on the live site. When a rule for <from> already
exists its target and type are replaced. A rule whose target matches itself
again (a redirect loop) is refused.`), withExample(`  creght redirect add /old-page /new-page
  creght redirect add /blog/* /news/*
  creght redirect add /promo https://example.com/sale --type=302`)))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"redirect", "remove"}, "remove <from>", "Remove the redirect for <from>.", runRedirectRemove, siteFlags,
		withExample(`  creght redirect remove /old-page`)))
	return cmd
}

func addStatsFlags(flags *pflag.FlagSet, limitDefault int, limitUsage string) {
	addSiteTargetFlags(flags)
	flags.String("from", "", "First day, YYYY-MM-DD (local time).")
	flags.String("to", "", "Last day, YYYY-MM-DD (default today).")
	flags.Int("days", 7, "Days up to --to, when --from is not given.")
	if limitUsage != "" {
		flags.Int("limit", limitDefault, limitUsage)
	}
	flags.Bool("json", false, "Print the raw response as JSON.")
}

func statsCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := legacyCommand(ctx, rawArgs, []string{"stats"}, "stats", "Show website analytics: visits, top pages, referrers, custom events.", runStatsOverview, func(flags *pflag.FlagSet) {
		addStatsFlags(flags, 5, "Rows per breakdown (top pages, referrers, countries...).")
	},
		withLong(`Show a site's analytics. Without a subcommand it prints the overview: totals,
the daily trend and the top pages, referrers, channels, countries, cities,
devices, browsers and operating systems.

  stats visits   daily page views (PV), visitors (UV) and IPs
  stats events   custom events sent from site code, by name
  stats project  totals for every site of the project

The range defaults to the last 7 days including today; set it with --days, or
with --from/--to (YYYY-MM-DD, local time, both inclusive). The platform caps how
far back data goes by the project's plan and silently trims older days.

Inside a pulled workspace --site_id is optional.`),
		withExample(`  creght stats
  creght stats --days=30 --limit=10
  creght stats visits --from=2026-11-01 --to=2026-11-30
  creght stats events --json
  creght stats project`))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"stats", "overview"}, "overview", "Totals, daily trend and top breakdowns (the default).", runStatsOverview, func(flags *pflag.FlagSet) {
		addStatsFlags(flags, 5, "Rows per breakdown (top pages, referrers, countries...).")
	}))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"stats", "visits"}, "visits", "Daily page views, visitors and IPs.", runStatsVisits, func(flags *pflag.FlagSet) {
		addStatsFlags(flags, 0, "")
	}))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"stats", "events"}, "events", "Custom event counts by event name.", runStatsEvents, func(flags *pflag.FlagSet) {
		addStatsFlags(flags, 50, "Max events to list.")
	}))
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"stats", "project"}, "project", "Visit totals for every site of the project.", runStatsProject, func(flags *pflag.FlagSet) {
		addStatsFlags(flags, 0, "")
		addProjectIDFlag(flags)
	}))
	return cmd
}

func addProjectIDFlag(flags *pflag.FlagSet) {
	flags.String("project_id", "", "Project id. Defaults to the project of --site_id or the pulled workspace.")
}

func authCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := groupCommand("auth", "Manage the site login users of a project.", "")
	users := groupCommand("users", "List, inspect and help site login users.", `Site login users are the visitors who sign up or log in on your sites (the
platform's Auth feature). They belong to the project, so every site of the
project shares them.

Commands take the project from --project_id, else from --site_id or the pulled
workspace. <user> is a user id, or an email/account that matches exactly one
user.`)
	userFlags := func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		addProjectIDFlag(flags)
	}
	users.AddCommand(legacyCommand(ctx, rawArgs, []string{"auth", "users", "list"}, "list", "List site login users.", runAuthUsersList, func(flags *pflag.FlagSet) {
		userFlags(flags)
		flags.String("search", "", "Search account, email, phone or name.")
		flags.String("status", "", "Only enabled or disabled users.")
		flags.String("order_by", "", `Sort: created_at, last_login_at or id, optionally followed by asc|desc.`)
		flags.Int("limit", 50, "Max users to return.")
		flags.Int("offset", 0, "Users to skip.")
		flags.Bool("json", false, "Print the raw response as JSON.")
	}, withExample(`  creght auth users list
  creght auth users list --search=alice --json
  creght auth users list --order_by="last_login_at desc" --limit=10`)))
	users.AddCommand(legacyCommand(ctx, rawArgs, []string{"auth", "users", "get"}, "get <user>", "Show one site login user.", runAuthUsersGet, func(flags *pflag.FlagSet) {
		userFlags(flags)
		flags.Bool("json", false, "Print the raw user as JSON.")
	}, withExample(`  creght auth users get <user_id>
  creght auth users get alice@example.com --json`)))
	users.AddCommand(legacyCommand(ctx, rawArgs, []string{"auth", "users", "reset-password"}, "reset-password <user>", "Set a new password for a site login user.", runAuthUsersResetPassword, func(flags *pflag.FlagSet) {
		userFlags(flags)
		flags.String("password", "", "The new password. Visible in shell history and the process list; prefer --password-stdin.")
		flags.Bool("password-stdin", false, "Read the new password from the first line of stdin.")
	}, withLong(`Set a new password for a site login user who signs in with a password.

Pass the password with --password-stdin (or --password). With neither, the CLI
generates a random 16-character password, sets it, and prints it once — that is
the only time it is shown. A password you supply is never echoed.`), withExample(`  creght auth users reset-password alice@example.com
  printf '%s\n' "$NEW_PASSWORD" | creght auth users reset-password <user_id> --password-stdin`)))
	users.AddCommand(legacyCommand(ctx, rawArgs, []string{"auth", "users", "unlock"}, "unlock <user>", "Clear the lockout after too many wrong passwords.", runAuthUsersUnlock, userFlags,
		withLong(`Clear the one-hour login lockout a site user gets after too many wrong
passwords, so they can try again right away. It reports whether there was a
lock to clear.`), withExample(`  creght auth users unlock alice@example.com`)))
	cmd.AddCommand(users)
	return cmd
}

func projectRenameCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{"project", "rename"}, "rename <new name>", "Rename a project.", runProjectRename, func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		addProjectIDFlag(flags)
	}, withLong(`Change a project's display name. Only the name changes; ids, sites and
domains stay the same.`), withExample(`  creght project rename "Acme website" --project_id=<pid>
  creght project rename "Acme website"   # inside a pulled workspace`))
}

func siteCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := groupCommand("site", "Manage site settings.", "")
	cmd.AddCommand(legacyCommand(ctx, rawArgs, []string{"site", "rename"}, "rename <new name>", "Rename a site.", runSiteRename, addSiteTargetFlags,
		withLong(`Change a site's display name. Only the name changes; the site id, its
domains and its files stay the same.`), withExample(`  creght site rename "Landing page"
  creght site rename "Landing page" --site_id=<pid>/<sid>`)))
	return cmd
}
