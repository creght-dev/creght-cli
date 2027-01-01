package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

var desktopViper = viper.New()

func init() {
	desktopViper.SetDefault("api_host", defaultAPIHostValue)
	desktopViper.SetDefault("web_host", "")
	_ = desktopViper.BindEnv("api_host", "CREGHT_API_HOST")
	_ = desktopViper.BindEnv("web_host", "CREGHT_WEB_HOST")
}

func Run(ctx context.Context, args []string) error {
	// Auto-update, both halves: show the notice a background worker left, then
	// maybe spawn the next worker. `creght update` itself is excluded so the
	// worker cannot recurse and a manual update is not raced by an automatic
	// one; dev builds and CREGHT_NO_AUTO_UPDATE opt out inside.
	if len(args) == 0 || args[0] != "update" {
		// The notice is for a person. A program running creght (an agent, a
		// script parsing --json) often reads stdout and stderr as one stream,
		// and an unsolicited line breaks it; left pending, the notice shows on
		// the next run at a terminal instead.
		if isTerminal(os.Stderr) {
			notifyAutoUpdate(os.Stderr)
		}
		cleanupReplacedExecutable()
		startAutoUpdateIfDue()
	}

	if hasVersionArg(args) {
		fmt.Fprintln(os.Stdout, version)
		return nil
	}

	// Both are per command; reset so tests running several commands in one
	// process start clean.
	targetWorkspaceDir = ""
	resetTokenCommandCache()
	// Label every request of this run with the CLI version and the local
	// agent driving it (see agent.go).
	setStandaloneClientInfo(args)

	ctx = context.WithValue(ctx, invocationKey{}, invocationFor(ctx))
	cmd := newRootCommand(ctx, args)
	cmd.SetArgs(args)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	return cmd.Execute()
}

func hasVersionArg(args []string) bool {
	for _, arg := range args {
		if arg == "-v" || arg == "--version" {
			return true
		}
	}
	return false
}

func newRootCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	var showVersion bool
	root := &cobra.Command{
		Use:           "creght",
		Short:         "Local bridge for Creght site code",
		SilenceUsage:  true,
		SilenceErrors: true,

		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				fmt.Fprintln(cmd.OutOrStdout(), version)
				return nil
			}
			return cmd.Help()
		},
	}
	run := invocationFor(ctx)
	if run.embedded != nil {
		root.Long = "Creght site commands in embedded mode. API host: " + run.embedded.APIHost
	} else {
		root.Long = fmt.Sprintf(`Local bridge for Creght site code: pull a site into a workspace, edit, diff, push, preview, publish.

%s
%s

Host order: the workspace's .creght/state.json (the --dir site, else found from the
working directory), CREGHT_API_HOST, the saved default, the built-in.
CREGHT_API_HOST applies to one command and changes nothing saved; creght config set api_host=<url> moves the default.

Credentials file: %s
One token per API host; creght logout removes only the current host's.

CREGHT_TOKEN=<token> makes every command use that token instead of the saved
login. It is for a program that holds its own Creght token and runs creght for
the user; pair it with CREGHT_API_HOST so the token goes to the deployment that
issued it. creght never saves, refreshes or revokes it: when it expires, the
program that set it has to supply a new one. login and logout refuse to run
while it is set; creght whoami shows which token is in use.

CREGHT_TOKEN_COMMAND=<command line> outranks both: once the host is settled the
CLI runs that command, split like a shell would but without one, with
--host <host> appended, and uses its stdout as the token. It runs once per host
per invocation; a non-zero exit fails the command with its stderr.`, helpAPIHostBlock(), helpTokenLine(), helpConfigPath())
	}

	root.PersistentFlags().BoolVarP(&showVersion, "version", "v", false, "Print the installed CLI version.")

	root.AddCommand(loginCommand(ctx, rawArgs))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"logout"}, "logout", "Remove the saved CLI login for the current API host.", func(ctx context.Context, args []string) error {
		return runLogout(ctx, args)
	}, func(flags *pflag.FlagSet) {
		flags.Bool("local_only", false, "Only forget the local login; do not revoke the token server-side (for when the platform is unreachable).")
	}))
	root.AddCommand(configCommand(ctx, rawArgs))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"whoami"}, "whoami", "Show the API host, where the token in use comes from, and whose it is.", runWhoami, func(flags *pflag.FlagSet) {
		flags.Bool("json", false, `Print {"api_host","token_source","user"} as JSON; token_source is command, env, saved or none.`)
	},
		withLong(`Show the API host in effect, where the token in use comes from, and the
account it belongs to.

The token comes from CREGHT_TOKEN_COMMAND when that variable is set, then
CREGHT_TOKEN, otherwise the login saved by creght login for this host. whoami asks the backend, so a token it no longer
accepts fails here with the same message any other command would print. With
no token at all it prints the host and exits non-zero.`),
		withExample(`  creght whoami
  creght whoami --json
  CREGHT_API_HOST=https://creght.cn CREGHT_TOKEN=<token> creght whoami`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"update"}, "update", "Update the CLI to the latest release.", runUpdate, func(flags *pflag.FlagSet) {
		flags.Bool("check", false, "Report the latest release without installing it.")
		flags.Bool("auto", false, "Run as the detached background auto-update worker.")
		_ = flags.MarkHidden("auto")
	},
		withLong(`Update this CLI in place to the newest published release.

The install is detected, not assumed. A binary vendored by the npm package is
updated by running npm install -g creght-cli@<version>, so the package's own
metadata stays consistent; a standalone binary is replaced directly with the
release archive for this platform, after its SHA-256 is checked against the
release checksums.

--check reports the installed and latest versions and installs nothing. A local
dev build is never overwritten.

The CLI also runs this update by itself: a regular command start spawns it in
the background (at most once per hour), so the next start runs the new version
and prints a one-line notice on stderr — only when stderr is a terminal, so a
program reading creght's output never gets it. Set CREGHT_NO_AUTO_UPDATE=1 to disable that. The
background run logs to update.log next to the CLI's config.json.`),
		withExample(`  creght update
  creght update --check`)))
	root.AddCommand(projectCommand(ctx, rawArgs))
	root.AddCommand(tplCommand(ctx, rawArgs))
	root.AddCommand(refsCommand(ctx, rawArgs))
	root.AddCommand(siteFileCommand(ctx, rawArgs, "pull", "Download site files into a local workspace.", runPull,
		withLong(`Download a Creght site into a local workspace and record a base snapshot in
.creght/state.json for safe 3-way sync.

Local paths mirror remote site paths exactly (e.g. page/x.tsx <-> /page/x.tsx);
Func keys map to backend/func/ (e.g. booking <-> backend/func/booking.ts).

Without --dir, pull discovers .creght/state.json from the current directory or
its parents and reuses its site_id. The first pull still requires --site_id.
It also records the API host it pulled from in .creght/state.json, so later
commands in that directory reach the same deployment without CREGHT_API_HOST.
The recorded host is written once and never rewritten.
Without a path it merges the whole site; with an optional <path> it pulls just
that one file and updates only its base state.

Files changed only remotely are updated; local-only edits are kept. Files
changed on both sides are three-way merged against the base: non-overlapping
edits merge automatically, overlapping edits write git-style conflict markers
into the file (see creght resolve). Local content that pull overwrites is
first backed up under .creght/backup/. --force skips merging and overwrites
local with the remote copy.

Paths matched by a workspace-root .creghtignore are not pulled. The ignore
file supports gitignore-style comments, negation, and *, ?, and ** wildcards,
and is itself never synced.

Pulling a version (read-only snapshot):
  --version_no=<version_no> writes that site version's complete source into
  --dir instead of the current workspace. Paths are laid out as in a normal
  pull. The directory must be new, empty (a .git is fine), or a snapshot pulled
  before; pulling another version into it makes it match that version exactly,
  deleting files the version does not contain. .git and .creght at its root are
  left alone, so it can be a git work tree that commits version after version.

  A snapshot is read-only: it records no base state, and push, diff and rm
  refuse to run in it. <version_no> is the VERSION column of creght version list.

  This also works for a project you are not a member of, as long as it allows
  public copy: such a project shares its versions (never its unversioned
  workspace), so --version_no is the only pull available there.`),
		withExample(`  creght pull --site_id=<pid>/<sid> --dir=./mysite
  creght pull
  creght pull page/Index.tsx
  creght pull page/Index.tsx --site_id=<pid>/<sid> --dir=./mysite --force
  creght pull --site_id=<pid>/<sid> --version_no=12 --dir=./tpl-v12`)))
	root.AddCommand(siteFileCommand(ctx, rawArgs, "diff", "Show local site file changes before pushing.", runDiff,
		withLong(`Show what push would change, comparing three versions: the base snapshot in
.creght/state.json, current local files, and current remote files.

Without --dir, diff discovers .creght/state.json from the current directory or
its parents and reuses its site_id.

--json prints a machine-readable plan: {"has_conflicts":bool,"files":[{"path",
"status","action"}]} where status is local-change | remote-only | conflict |
no-base. Conflict entries additionally carry "reason", "auto_mergeable"
(whether creght pull would merge them without markers), "base_to_local_diff"
and "base_to_remote_diff", so an agent can resolve without extra round-trips.
With <path> it prints a git-style unified diff (remote vs local, hunks with 3
context lines) of that one file.`),
		withExample(`  creght diff
  creght diff --json
  creght diff page/Index.tsx
  creght diff --site_id=<pid>/<sid> --dir=./mysite`)))
	root.AddCommand(siteFileCommand(ctx, rawArgs, "push", "Safely push local site file changes to Creght.", runPush,
		withLong(`Upload local changes, comparing base/local/remote. Files changed only remotely
are kept; local deletions are skipped unless --delete; files changed both
locally and remotely report a conflict — run creght pull to merge them, or use
--skip-conflicts to push everything else and leave the conflicted files for a
later pull. Files still containing conflict markers are refused (see creght
resolve). --force overwrites remote with the local snapshot, backing up
diverged remote copies under .creght/backup/ first.

With an optional <path> it pushes just that one file and updates only its base
state (use --force to overwrite a remote copy that moved since the last pull).
Paths matched by the workspace-root .creghtignore are not uploaded or deleted
remotely; the ignore file itself is never synced. An ignored path also loses its
base state, so a rule added before its remote copy was deleted leaves that copy
live on the site and out of push's reach — push and diff now name those files,
and creght rm deletes one. --delete is not path-scoped: it deletes every remote
file missing locally, so preview the list with creght diff --delete first.

push also saves the JSON tables defined in platform/table/<key>.json: it creates
a missing table, and updates an existing one when its file changed in this push.
Tables belong to the project, so the change is live at once and is not part of a
site version. Deleting a file never deletes its table or records.

Without --dir, push discovers .creght/state.json from the current directory or
its parents and reuses its site_id, so creght push works anywhere inside a
pulled workspace.

push does not publish. Use creght publish to promote changes to the live site.`),
		withExample(`  creght push
  creght push --delete
  creght push --skip-conflicts
  creght push page/Index.tsx
  creght push --site_id=<pid>/<sid> --dir=./mysite`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"resolve"}, "resolve [path]", "List or resolve conflict markers left by creght pull.", runResolve, func(flags *pflag.FlagSet) {
		flags.String("dir", ".", "Local Creght project directory.")
		flags.Bool("list", false, "List files containing conflict markers.")
		flags.Bool("ours", false, "Keep the local side of every conflict in <path>.")
		flags.Bool("theirs", false, "Keep the remote side of every conflict in <path>.")
	},
		withLong(`When creght pull finds overlapping local and remote edits it writes git-style
conflict markers (<<<<<<< local / ======= / >>>>>>> remote) into the file.
push refuses to upload files that still contain markers.

Without <path> (or with --list) resolve lists the files that contain markers.
With <path> and --ours it keeps the local side of every conflict; --theirs
keeps the remote side. Editing the markers by hand works too. After resolving,
run creght push.`),
		withExample(`  creght resolve --list
  creght resolve page/Index.tsx --ours
  creght resolve page/Index.tsx --theirs`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"rm"}, "rm <path>", "Delete one remote site file, including one hidden by .creghtignore.", runRemove, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("dir", ".", "Local Creght project directory.")
	},
		withLong(`Delete a single file from the remote site, addressed by path.

Use it where push cannot reach: push --delete plans deletions from the base
state, and a path matched by .creghtignore has no base entry, so the remote copy
of an ignored file is otherwise undeletable from the CLI. rm is also
path-scoped, which --delete is not.

The local file is left on disk. If a local copy remains and is not ignored, the
next push re-creates the remote file.

rm does not publish. Use creght publish to promote the change to the live site.`),
		withExample(`  creght rm docs/notes.md
  creght rm /docs/notes.md
  creght rm docs/notes.md --site_id=<pid>/<sid> --dir=./mysite`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"cat"}, "cat <path>", "Print one site file's content to stdout (remote by default, or local).", runCat, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("dir", ".", "Local Creght project directory.")
		flags.String("ref", "remote", "Which version to read: remote | local.")
	},
		withLong(`Print a single site file's content to stdout without pulling the whole
workspace. --ref remote (default) reads the live remote file; --ref local reads
the workspace copy.

Inside a pulled workspace, cat discovers .creght/state.json like pull/push, so
--site_id is optional there. <path> accepts a workspace-root path (/page/x.tsx)
or a relative path (page/x.tsx), resolved from the current directory when run
inside the workspace.`),
		withExample(`  creght cat page/Index.tsx
  creght cat page/Index.tsx --ref=local
  creght cat page/Index.tsx --site_id=<pid>/<sid>`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"importmap"}, "importmap", "Print a site's effective importMap (platform built-ins + talizen.config).", runImportMap, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("dir", ".", "Local Creght project directory.")
		flags.String("ref", "remote", "Which config to read: remote | local.")
	},
		withLong(`Print the importMap that is actually in effect for a site: the platform
built-in imports (from the render config) overlaid with the project's
talizen.config importMap.imports, exactly how the renderer composes it.
Config imports override built-ins with the same specifier.

--ref remote (default) reads the live remote talizen.config; --ref local reads
the workspace copy. Inside a pulled workspace, importmap discovers
.creght/state.json like pull/push, so --site_id is optional there.

Output is JSON: {"imports":{<specifier>:<url>},"sources":{<specifier>:"builtin"
| "<config path>"}} where sources records where each specifier came from.`),
		withExample(`  creght importmap
  creght importmap --ref=local
  creght importmap --site_id=<pid>/<sid>`)))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"runtime"}, "runtime [section]", "Print what a site's runtime provides: packages (with SSR support) and platform limits.", runRuntime, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("dir", ".", "Local Creght project directory.")
		flags.String("ref", "remote", "Which talizen.config to read for packages: remote | local.")
	},
		withLong(`Print the runtime a site runs on, as the platform reports it for the current
API host (clusters can differ). Run it before adding a third-party package or a
large static file instead of assuming what the platform provides.

Sections (pass one to print only that part):
  packages  every importMap specifier the site can import: {url, source, ssr}.
            source is "builtin" or the config file that added it. ssr is true
            only for platform built-ins; a project-added package works in the
            browser but breaks SSR if imported at module top level.
  limits    platform hard limits, e.g. public_file_max_bytes for files under
            public/.
Other sections the platform adds appear automatically.

--ref remote (default) reads the live remote talizen.config; --ref local reads
the workspace copy. Inside a pulled workspace, --site_id is optional.`),
		withExample(`  creght runtime
  creght runtime packages --ref=local
  creght runtime limits`)))
	root.AddCommand(urlCommand(ctx, rawArgs, "url", "Print a site's preview, live and editor addresses."))
	root.AddCommand(urlCommand(ctx, rawArgs, "preview", "Print a site's addresses; alias of creght url."))
	root.AddCommand(publishCommand(ctx, rawArgs))
	root.AddCommand(cmsCommand(ctx, rawArgs))
	root.AddCommand(contentCommand(ctx, rawArgs))
	root.AddCommand(formCommand(ctx, rawArgs))
	root.AddCommand(tableCommand(ctx, rawArgs))
	root.AddCommand(funcCommand(ctx, rawArgs))
	root.AddCommand(domainCommand(ctx, rawArgs))
	root.AddCommand(envCommand(ctx, rawArgs))
	root.AddCommand(uploadCommand(ctx, rawArgs))
	root.AddCommand(redirectCommand(ctx, rawArgs))
	root.AddCommand(statsCommand(ctx, rawArgs))
	root.AddCommand(authCommand(ctx, rawArgs))
	root.AddCommand(siteCommand(ctx, rawArgs))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"export"}, "export <project_id>", "Download a project as a package to move it to another Creght deployment.", runExport, func(flags *pflag.FlagSet) {
		flags.String("out", "", "Output file (default <project_id>-<time>.creght.zip).")
		flags.String("with", "", "Optional data to include: members,form_logs.")
		flags.String("site_ids", "", "Only export these sites (comma separated).")
		flags.String("project_id", "", "Project id.")
		flags.String("skip-assets", "", "Leave these asset files out, by extension or file-name pattern: dmg,exe or '*_setup.exe'.")
		flags.String("max-asset-size", "", "Leave out asset files larger than this, e.g. 20MB.")
	}))
	root.AddCommand(legacyCommand(ctx, rawArgs, []string{"import"}, "import <file.zip>", "Create a project from a package made by creght export.", runImport, func(flags *pflag.FlagSet) {
		flags.String("name", "", "Name of the new project.")
		flags.Bool("skip-members", false, "Do not import site members.")
		flags.Bool("bind-domains", false, "Bind the package's custom domains to the new sites (self-hosted creght).")
		flags.Bool("json", false, "Print the import result as JSON.")
	}))
	root.AddCommand(versionCommand(ctx, rawArgs))

	if run.embedded != nil {
		root.AddCommand(siteFileCommand(ctx, rawArgs, "status", "Show the changes that push would make.", runDiff))
		configureEmbeddedCommands(root, run)
	}
	return root
}

// versionCommand keeps bare `creght version` printing the CLI version, and hangs
// the site-version subcommands off it.
func versionCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the installed CLI version, or manage site versions.",
		Long: strings.TrimSpace(`Without a subcommand, print the installed CLI version.

The subcommands manage site versions: immutable snapshots of a site's source
files, the platform equivalent of a git commit. Create one whenever a piece of
work is done, then publish the one you want the live site to serve.

A snapshot covers source files only. CMS content and the platform state under
/platform/** (CMS/form/table/auth definitions) are live, so publishing an older
version does not roll those back.

Inside a pulled workspace --site_id is optional; these commands discover
.creght/state.json from the current directory or its parents like pull/push do.`),
		Example: strings.TrimSpace(`  creght version
  creght version create --note="Add pricing page"
  creght version list
  creght version publish 12`),
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), version)
		},
	}
	subcommand := func(use, short string, run func(context.Context, []string) error, flags func(*pflag.FlagSet), opts ...cmdOpt) *cobra.Command {
		if invocationFor(ctx).embedded != nil {
			name, _, _ := strings.Cut(use, " ")
			return legacyCommand(ctx, rawArgs, []string{"version", name}, use, short, run, flags, opts...)
		}
		return legacyCommandPass(ctx, rawArgs, []string{"version"}, use, short, runVersion, flags, opts...)
	}

	cmd.AddCommand(subcommand("create", "Snapshot the remote site source into a new version, without publishing it.", runVersionCreate, addVersionCreateFlags,
		withLong(`Snapshot the site's current remote source files into a new immutable version
and leave the live site untouched. This is the "commit" step: run it whenever a
piece of work is finished, then publish the version when you want it served.

A version records the remote workspace, so local edits that were never pushed
would be missing from it. Inside a pulled workspace create therefore compares
local files against the site first and refuses to run while anything is
unpushed, listing what to push. --allow-dirty skips that check and snapshots
the remote site as it is.

The platform rejects a snapshot identical to the newest version, so repeated
creates never pile up duplicates.

--tag labels the new version, like a git tag: letters, digits and . _ - +,
starting with a letter or digit, at most 64 characters, unique within the site
and fixed once set. Version numbers count per site, so the same content gets
different numbers on different sites; a tag you choose stays the same, and
version list shows it in the TAG column (and as "tag" in --json).`),
		withExample(`  creght version create --note="Add pricing page"
  creght version create --note="Release" --tag=v135
  creght version create --note="Checkpoint" --allow-dirty
  creght version create --site_id=<pid>/<sid> --note="Add pricing page"`)))
	cmd.AddCommand(subcommand("list", "List site versions, newest first, and show which one is live.", runVersionList, addVersionListFlags,
		withLong(`List the site's recent versions, newest first. A * marks the version the live
site currently serves; the footer names the hostnames serving it and any domain
pinned to a different version.

The VERSION column is the per-site number that creght version publish takes;
ID is the platform-wide version id. When the site's source has changed since the
newest version, the footer says so — run creght version create to capture it.

--json prints the raw publish state, including every version, the live version
id, the pinned domains, and the exact files that changed since the newest
version.

It also works for a project you are not a member of, as long as the project
allows public copy. You then get a read-only view: the versions and which one
is live, nothing else — no domains, publish targets or unversioned changes —
and --json carries "read_only": true. Pull a version from it with creght pull
--version_no=<version_no> --dir=<dir>.`),
		withExample(`  creght version list
  creght version list --limit=10
  creght version list --json
  creght version list --site_id=<pid>/<sid> --json`)))
	cmd.AddCommand(subcommand("publish <version_no>", "Make an existing site version the live one.", runVersionPublish, addVersionPublishFlags,
		withLong(`Point the live site at an existing version, forward to a newer one or back to
an older one. Every domain follows it except domains pinned to a specific
version.

<version_no> is the per-site number from the VERSION column of creght version
list. Pass id:<version_id> instead to select a version by id, which is how to
reach versions older than the window list returns.

Publishing the version already being served is a no-op that just refreshes its
caches.

This changes only which snapshot the live site serves. It restores nothing: the
editable site workspace and your local files are untouched, and creght pull
still fetches the current workspace rather than the published version's files.
So after rolling production back, the workspace still holds the newer source and
the next publish would ship it again — to revert the code itself, use creght
version rollback. CMS content and /platform/** definitions are live and never
move with a version either.

To snapshot the current source and publish it in one step, use creght publish.`),
		withExample(`  creght version publish 12
  creght version publish 12 --note="Roll back nav change"
  creght version publish id:456`)))
	cmd.AddCommand(subcommand("cat <version_no> <path>", "Print a site file as it was at a version.", runVersionCat, addSiteTargetFlags,
		withLong(`Print one file's content as of a version, to stdout.

The live files carry no history of their own, so this is the only way to see what
a file used to contain. creght cat reads the current file; this reads a past one.`),
		withExample(`  creght version cat 190 page/Price.tsx
  creght version cat 190 page/Price.tsx > page/Price.tsx   # take it back`)))

	cmd.AddCommand(subcommand("diff <version_no> [<version_no>]", "Compare two versions, or one version against the live files.", runVersionDiff, addVersionDiffFlags,
		withLong(`List the files that differ between two versions.

With one version, compares it against the live files — which answers "what has
changed since that snapshot". With two, compares them to each other.

Use creght version cat to read either side of a change.`),
		withExample(`  creght version diff 190
  creght version diff 190 195`)))

	cmd.AddCommand(subcommand("rollback <version_no>", "Put the live site files back to an earlier version.", runVersionRollback, addVersionRollbackFlags,
		withLong(`Restore the live site files to an earlier version: files whose content changed
are reverted, files added since are deleted, and files deleted since are restored.

This is the counterpart to creght version publish. Publishing rolls PRODUCTION
back but leaves the editable files at the newest state; this rolls the editable
files back and leaves production alone. Both together undo a bad edit completely.

The change lands on the preview domain immediately, like creght push. History is
not rewritten — the rollback is an ordinary write on top of the current state, so
every version in between still exists. Record the result with creght version
create, and put it into production with creght version publish.

Applied as one batch, so a failure cannot leave the site half rolled back.`),
		withExample(`  creght version rollback 190 --dry_run
  creght version rollback 190`)))

	return cmd
}

// helpAPIHostBlock reports the host commands will talk to and where that host
// came from. Naming the source is the point: an auto-discovered host is
// otherwise indistinguishable from a saved default, and the two can disagree.
func helpAPIHostBlock() string {
	resolved := currentAPIHost()
	host := strings.TrimSpace(resolved.Host)
	if host == "" {
		host = defaultAPIHost()
	}

	return fmt.Sprintf("Current API host: %s\n  source: %s", host, resolved.describe())
}

// helpTokenLine names the token `creght -h` would use, without asking the
// backend whether it is still accepted — help has to work offline.
func helpTokenLine() string {
	cfg, err := loadConfig()
	if err != nil {
		return "Token: unknown (" + err.Error() + ")"
	}

	return "Token: " + describeToken(cfg)
}

// helpConfigPath reports where the CLI keeps its saved login tokens, so
// `creght -h` can point at the real file instead of a per-OS description.
func helpConfigPath() string {
	path, err := configPath()
	if err != nil {
		return filepath.Join("<user config dir>", "creght", "config.json")
	}

	return path
}

// cmdOpt customizes a command built by legacyCommand/siteFileCommand, so
// `creght <cmd> --help` can carry the authoritative usage docs.
type cmdOpt func(*cobra.Command)

// withLong sets the long description shown by `creght <cmd> --help`.
func withLong(long string) cmdOpt { return func(c *cobra.Command) { c.Long = strings.TrimSpace(long) } }

// withExample sets the example block shown by `creght <cmd> --help`.
func withExample(example string) cmdOpt {
	return func(c *cobra.Command) { c.Example = strings.TrimSpace(example) }
}

func legacyCommand(ctx context.Context, rawArgs []string, path []string, use string, short string, run func(context.Context, []string) error, flags func(*pflag.FlagSet), opts ...cmdOpt) *cobra.Command {
	return legacyCommandPass(ctx, rawArgs, path, use, short, run, flags, opts...)
}

func legacyCommandPass(ctx context.Context, rawArgs []string, passAfterPath []string, use string, short string, run func(context.Context, []string) error, flags func(*pflag.FlagSet), opts ...cmdOpt) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			if invocation := invocationFor(ctx); invocation.embedded != nil {
				var flags []string
				cmd.Flags().Visit(func(f *pflag.Flag) {
					flags = append(flags, "--"+f.Name+"="+f.Value.String())
				})
				return run(ctx, append(flags, args...))
			}
			return run(ctx, originalArgsAfter(rawArgs, passAfterPath))
		},
	}
	if flags != nil {
		flags(cmd.Flags())
	}
	for _, opt := range opts {
		opt(cmd)
	}
	return cmd
}

func originalArgsAfter(rawArgs []string, path []string) []string {
	if len(rawArgs) < len(path) {
		return nil
	}
	for i, part := range path {
		if rawArgs[i] != part {
			return rawArgs
		}
	}
	return rawArgs[len(path):]
}

func loginCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{"login"}, "login", "Authenticate this machine with Creght and save a CLI token for the current API host.", runLogin, func(flags *pflag.FlagSet) {
		flags.String("web", "", "Creght web host. Defaults to CREGHT_WEB_HOST, localhost:5173 for local APIs, or the API host.")
	})
}

func configCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show or change the saved default API host.",
		Long: strings.TrimSpace(`Show or change the API host the CLI talks to when CREGHT_API_HOST is not set.

CREGHT_API_HOST overrides the host for the command it is set on and nothing
else — including creght login, which saves a token for that host without
repointing the default. This command is the deliberate way to move the default,
so switching sites is never a side effect of one prefixed command.

Tokens are kept per API host, so changing api_host between hosts you have logged
in to needs no new login.

api_host is currently the only settable key.`),
		Example: strings.TrimSpace(`  creght config get
  creght config set api_host=https://creght.cn
  creght config set api_host=http://localhost:8433`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runConfig(ctx, originalArgsAfter(rawArgs, []string{"config"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"config"}, "get [key]", "Print the saved default API host.", runConfig, nil,
		withLong(`Print the saved default API host — the one used by commands run without
CREGHT_API_HOST. When that variable is set to something else, the value it
overrides the default with for the current command is noted underneath.`),
		withExample(`  creght config get
  creght config get api_host`)))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"config"}, "set <key>=<value>", "Change the saved default API host.", runConfig, nil,
		withLong(`Change the saved default API host, which every command run without
CREGHT_API_HOST then uses.

The value must be an absolute URL (https://creght.cn, http://localhost:8433).
Existing tokens are untouched, so setting the host to one already logged in to
needs no new login; setting it to an unknown host says so, and creght login
saves the token for it.`),
		withExample(`  creght config set api_host=https://creght.cn
  creght config set api_host=http://localhost:8433`)))

	return cmd
}

func projectCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "List and manage projects.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if invocationFor(ctx).embedded != nil {
				return runProjectList(ctx, args)
			}
			return runProject(ctx, originalArgsAfter(rawArgs, []string{"project"}))
		},
	}
	list := legacyCommand(ctx, rawArgs, []string{"project", "list"}, "list", "List available projects and sites.", runProjectList, nil)
	create := legacyCommand(ctx, rawArgs, []string{"project", "create"}, "create", "Create a project.", runProjectCreate, addProjectCreateFlags)
	cmd.AddCommand(list)
	cmd.AddCommand(create)
	cmd.AddCommand(projectRenameCommand(ctx, rawArgs))
	return cmd
}

func tplCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tpl",
		Short: "Browse project templates and start a project from one.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTpl(ctx, originalArgsAfter(rawArgs, []string{"tpl"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"tpl"}, "list", "List project templates: name, description, categories, preview URL.", runTpl, addTplListFlags,
		withExample(`  creght tpl list
  creght tpl list --category_id=3 --json
  creght tpl list --recommend`)))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"tpl"}, "get <id>", "Show one template's details: sites, CMS collections, preview URL.", runTpl, addTplJSONFlag,
		withExample(`  creght tpl get 12
  creght tpl get 12 --json`)))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"tpl"}, "categories", "List template categories for filtering tpl list.", runTpl, addTplJSONFlag))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"tpl"}, "use <id>", "Create a new project from a template and print its sites, ready to pull.", runTpl, addTplUseFlags,
		withExample(`  creght tpl use 12 --name="My website"
  creght tpl use 12 --name="My website" --json`)))
	return cmd
}

func refsCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "refs",
		Short: "Search a curated library of well-designed real sites for visual references.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRefs(ctx, originalArgsAfter(rawArgs, []string{"refs"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"refs"}, "search", "Find reference designs by industry, site type and page type; --save downloads them.", runRefs, addRefsSearchFlags,
		withLong(`Search the curated UI reference library (screenshots of well-designed real
sites, EDMs, A+ modules, KVs...) before deciding a new site's look, a homepage
or a visual redesign. No login needed.

Values for --industry, --site_type and --page_type come from creght refs vocab
and must match exactly. Give --page_type only when designing one specific page
or asset (an EDM, an A+ module, a KV, a pricing page); omit it to get whole-site
references. When nothing matches exactly the library drops conditions (page
type last) and says which.

Results are shuffled and spread across styles, so repeat calls return a
different mix. --save downloads each image resized to 1200px wide as
<dir>/<id>.jpg, so an agent that reads only local files can open them.`),
		withExample(`  creght refs search --industry="家居 / 家具 / 生活方式" --site_type=商城
  creght refs search --industry="工业 / 制造 / B2B" --site_type=外贸B2B --save=./refs
  creght refs search --industry="家居 / 家具 / 生活方式" --page_type="EDM 邮件" --limit=4 --json`)))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"refs"}, "vocab", "List the valid industry, site type and page type values.", runRefs, addTplJSONFlag))
	return cmd
}

func siteFileCommand(ctx context.Context, rawArgs []string, name string, short string, run func(context.Context, []string) error, opts ...cmdOpt) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{name}, name, short, run, func(flags *pflag.FlagSet) {
		flags.String("site_id", "", "Site reference in <project_id>/<site_id> format. Optional inside a pulled workspace.")
		flags.String("dir", ".", "Local Creght project directory.")
		if name == "pull" {
			flags.Bool("force", false, "Overwrite local files with the remote workspace.")
			flags.String("version_no", "", "Pull that site version (a number from creght version list) as a read-only snapshot.")
		}
		if name == "push" {
			flags.Bool("delete", false, "Delete remote files/functions that were removed locally.")
			flags.Bool("force", false, "Overwrite remote with the local workspace snapshot.")
			flags.Bool("skip-conflicts", false, "Push non-conflicting files and keep conflicted ones for a later pull.")
		}
		if name == "diff" || name == "status" {
			flags.Bool("delete", false, "Show remote deletions for files/functions removed locally.")
			flags.Bool("json", false, "Output the change plan as machine-readable JSON.")
		}
	}, opts...)
}

// urlCommand registers the addresses command under a name. `preview` is kept as
// a second registration rather than a cobra alias because the legacy runners
// re-parse the raw argv, which has to start with the name the user typed.
func urlCommand(ctx context.Context, rawArgs []string, name string, short string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{name}, name, short, runURL, func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.Bool("open", false, "Also open the preview URL in the browser.")
		flags.Bool("json", false, "Print the addresses as JSON.")
	},
		withLong(`Print every address a site answers on:

  Preview  the preview host, which always serves the current remote workspace,
           so a push is visible there immediately
  Live     each published domain and the version it serves; a pinned domain
           stays on its own version instead of following the site default
  Editor   the site in the Creght web editor

Nothing is opened unless --open is passed, so the command is safe over SSH, in
CI, and under an agent. --json prints {"preview","live":[...],"editor"} for
scripting.

Inside a pulled workspace --site_id is optional; it is read from
.creght/state.json like pull/push do.`),
		withExample(`  creght url
  creght url --open
  creght url --json
  creght url --site_id=<pid>/<sid>`))
}

func publishCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{"publish"}, "publish", "Publish a site to make the current remote site version live.", runPublish, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("note", "", "Optional publish note.")
	})
}

func uploadCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	return legacyCommand(ctx, rawArgs, []string{"upload"}, "upload", "Upload a local file as a Creght site asset and print its URL.", runUpload, func(flags *pflag.FlagSet) {
		addSiteIDFlag(flags)
		flags.String("file", "", "Local file path to upload.")
		flags.String("name", "", "Uploaded file name.")
		flags.String("mimetype", "", "File MIME type.")
		flags.String("cache-control", "", "Cache-Control metadata for uploaded object.")
		flags.Bool("no-compress", false, "Upload images as they are instead of re-encoding large JPEG and PNG files.")
		flags.Bool("private", false, "Upload a file that must not be public; prints a file id instead of a URL.")
		flags.String("delete-after", "", "Delete the file this long after the upload, e.g. 30s, 5m, 24h, 7d.")
		flags.Bool("json", false, "Print upload metadata as JSON.")
	},
		withLong(`Upload a build-time local file (downloaded stock image, generated favicon,
mockup, texture, exported illustration) as a Creght-hosted asset. With --json
the command prints {"file_url":"<cdn-url>"}. Use the printed URL as it is: its
extension can differ from the local file's.

JPEG and PNG files over 300 KB are re-encoded first when that makes them clearly
smaller. Dimensions never change and the local file is left alone; an opaque PNG
may become a JPEG. Pass --no-compress for files whose exact pixels matter
(normal maps, data textures).

A single file can be at most 50 MB unless the plan allows more, and all files
together count towards the plan's storage. Compress videos before uploading.

For assets created inside a Func at runtime (e.g. AI-generated images), use
ctx.assets.upload({filename, mimeType, base64}) in the Func instead; persist the
returned CDN URL/metadata, never base64 payloads.

Uploaded assets are public to anyone with the URL. For content behind a
password, sign-in or payment pass --private: the command prints a file id, and
the site's Func turns it into a short-lived link with ctx.files.signUrls([id])
after checking the visitor.

Files that are used once (a generated export, a hand-off between steps) should
not stay in storage: pass --delete-after=10m (30s to 30d), with or without
--private. The file is deleted for good, about half a minute after the time is
up; a public URL that was opened before can keep working from CDN cache. Never
use it for anything a page keeps showing.`),
		withExample(`  creght upload --site_id=<pid>/<sid> --file=./image.png
  creght upload --site_id=<pid>/<sid> --file=./image.png --json
  creght upload --site_id=<pid>/<sid> --file=./contract.pdf --private
  creght upload --site_id=<pid>/<sid> --file=./export.zip --delete-after=10m`))
}

func cmsCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cms",
		Short: "Manage CMS collections.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCMS(ctx, originalArgsAfter(rawArgs, []string{"cms"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"cms"}, "collections", "List CMS collections.", runCMS, addListFlags))
	collection := &cobra.Command{
		Use:   "collection",
		Short: "Manage a CMS collection.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCMS(ctx, originalArgsAfter(rawArgs, []string{"cms"}))
		},
	}
	collection.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"cms"}, "get", "Get a CMS collection.", runCMS, addGetFlags))
	collection.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"cms"}, "create", "Create a CMS collection.", runCMS, addSchemaCreateFlags))
	collection.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"cms"}, "update", "Update a CMS collection.", runCMS, addSchemaUpdateFlags))
	collection.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"cms"}, "delete", "Delete a CMS collection.", runCMS, addGetFlags))
	cmd.AddCommand(collection)
	return cmd
}

func contentCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "content",
		Short: "Manage CMS content entries.",
		Long: `Manage CMS content entries.

For create/update, --data points at a full content object whose business fields
are wrapped under a "body" key (top-level slug/sort are optional; matching flags
win when passed). Bare body files are rejected with a format error. Example
content.json:

  {"slug":"post-1","sort":1,"body":{"title":"Hi","tags":["skill"]}}

update applies a partial update, so --data is optional for it: pass --slug/--sort
alone to rename or reorder without re-submitting the body. create still needs
--data.

--sort works on both create and update; bigger sort shows first in the CMS list.
Omitting it lets create append the entry last and leaves update's current value
untouched. On create, --sort=0 also means "append last" — the platform reads a
zero sort as auto-assign, so a literal 0 can only be stored via update --sort=0.
Use content update --sort to reorder; deleting and recreating an entry changes
its id and cannot be undone.

Detail commands print JSON to stdout; use --out=<file> to save. content update
exits non-zero with "not updated: <reason>" when no field actually changed —
treat that as a signal to check the payload, not as success.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runContent(ctx, originalArgsAfter(rawArgs, []string{"content"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"content"}, "list", "List content entries.", runContent, addContentListFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"content"}, "get", "Get a content entry.", runContent, addContentGetFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"content"}, "create", "Create a content entry.", runContent, addContentCreateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"content"}, "update", "Update a content entry.", runContent, addContentUpdateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"content"}, "delete", "Delete a content entry.", runContent, addContentDeleteFlags))
	return cmd
}

func formCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "form",
		Short: "Manage forms and form submissions.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runForm(ctx, originalArgsAfter(rawArgs, []string{"form"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "list", "List forms.", runForm, addListFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "get", "Get a form.", runForm, addGetFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "create", "Create a form.", runForm, addFormCreateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "update", "Update a form.", runForm, addFormUpdateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "delete", "Delete a form.", runForm, addGetFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "logs", "List form submission logs.", runForm, addFormLogsFlags))
	logCmd := &cobra.Command{
		Use:   "log",
		Short: "Manage a form submission log.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runForm(ctx, originalArgsAfter(rawArgs, []string{"form"}))
		},
	}
	logCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "get", "Get a form submission log.", runForm, addFormLogFlags))
	logCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "delete", "Delete a form submission log.", runForm, addFormLogFlags))
	cmd.AddCommand(logCmd)
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"form"}, "submit", "Submit a form payload.", runForm, addFormSubmitFlags))
	return cmd
}

func tableCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "table",
		Short: "Manage project JSON tables and records for Func.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTable(ctx, originalArgsAfter(rawArgs, []string{"table"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "list", "List project JSON tables.", runTable, addListFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "get", "Get a project JSON table.", runTable, addGetFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "create", "Create a project JSON table.", runTable, addSchemaCreateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "update", "Update a project JSON table.", runTable, addSchemaUpdateFlags))
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "delete", "Delete a project JSON table.", runTable, addGetFlags))
	recordCmd := &cobra.Command{
		Use:   "record",
		Short: "Manage project JSON table records.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTable(ctx, originalArgsAfter(rawArgs, []string{"table"}))
		},
	}
	recordCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "list", "List table records, filtered and sorted by the platform.", runTable, addTableRecordListFlags,
		withLong(`List a table's records as JSON: {"total", "has_more", "list"}. The platform
filters, sorts and pages, so filter here instead of fetching everything and
filtering locally — a table larger than --limit would otherwise be cut off.

--filter takes a JSON object, inline (a value starting with {) or a file path:
  {"conditions":[{"fieldId":"<field>","operator":"<op>","value":<value>}, ...]}
Every condition must hold (AND). There is no OR: run one query per branch.
  fieldId   a record field: "channel_id", or "body.channel_id" as in --order_by
  operator  eq, neq, in (value is an array), gt, gte, lt, lte,
            between (value is [from, to], both inclusive)
            gt/gte/lt/lte/between compare numbers as numbers and strings in
            lexical order, so ISO dates ("2026-09-16") compare correctly
  value     a JSON value compared with the field as stored (types matter:
            "100" does not equal 100)
A filter with an unknown key, a condition without fieldId/operator/value, or
an unsupported operator is an error — it is never silently ignored.

--where is the equality shorthand {"<field>": <value>, ...}, inline or a file.

--order_by is "<column> asc|desc", comma separated. System columns: id, sort,
user_id, created_at, updated_at; business fields need body., e.g.
"body.views desc".

has_more is true when more records match than were returned: page with
--offset, or raise --limit (at most 1000).`),
		withExample(`  creght table record list --site_id=<pid>/<sid> --table=social_posts --limit=50
  creght table record list --site_id=<pid>/<sid> --table=social_posts \
    --filter='{"conditions":[{"fieldId":"channel_id","operator":"eq","value":"p9mmtm4fbyxe"}]}'
  creght table record list --site_id=<pid>/<sid> --table=social_posts --order_by="body.views desc" --limit=10 \
    --filter='{"conditions":[{"fieldId":"published_at","operator":"gte","value":"2026-09-16"}]}'
  creght table record list --site_id=<pid>/<sid> --table=social_posts --where='{"status":"published"}'
  creght table record list --site_id=<pid>/<sid> --table=social_posts --filter=./filter.json`)))
	recordCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "get", "Get a table record.", runTable, addTableRecordGetFlags))
	recordCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "create", "Create a table record.", runTable, addTableRecordCreateFlags))
	recordCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "update", "Update a table record.", runTable, addTableRecordUpdateFlags))
	recordCmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"table"}, "delete", "Delete a table record.", runTable, addTableRecordGetFlags))
	cmd.AddCommand(recordCmd)
	return cmd
}

func funcCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "func",
		Short: "Run project Func backend code with sample input, or read its run logs.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFunc(ctx, originalArgsAfter(rawArgs, []string{"func"}))
		},
	}
	cmd.AddCommand(legacyCommandPass(ctx, rawArgs, []string{"func"}, "run", "Run a project Func with sample input.", runFunc, addFuncRunFlags))
	cmd.AddCommand(funcLogsCommand(ctx, rawArgs))
	return cmd
}

func addSiteIDFlag(flags *pflag.FlagSet) {
	flags.String("site_id", "", "Site reference in <project_id>/<site_id> format.")
}

// addSiteTargetFlags mirrors pull/push so a command can be run from inside a
// pulled workspace without repeating --site_id.
func addSiteTargetFlags(flags *pflag.FlagSet) {
	flags.String("site_id", "", "Site reference in <project_id>/<site_id> format. Optional inside a pulled workspace.")
	flags.String("dir", ".", "Local Creght project directory.")
}

func addVersionCreateFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.String("note", "", "Note describing what this version contains.")
	flags.String("tag", "", "Label for the new version, unique within the site (e.g. v135); cannot be changed later.")
	flags.Bool("allow-dirty", false, "Snapshot the remote site even when local changes are unpushed.")
	flags.Bool("json", false, "Print the created version as JSON.")
}

func addVersionListFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.Int("limit", 0, "Max versions to print. 0 prints every version returned.")
	flags.Bool("json", false, "Print the raw publish state as JSON.")
}

// addVersionPublishFlags deliberately has no --version flag: the root command
// treats a bare --version anywhere in the args as "print the CLI version", which
// would swallow it. The version to publish is a positional argument instead.
func addVersionPublishFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.String("note", "", "Optional publish note.")
	flags.Bool("json", false, "Print the publish result as JSON.")
}

func addVersionDiffFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.Bool("name_only", false, "List changed paths without the trailing summary.")
}

func addVersionRollbackFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.Bool("dry_run", false, "Show what would change and stop.")
	flags.Bool("yes", false, "Skip the confirmation prompt.")
}

func addProjectCreateFlags(flags *pflag.FlagSet) {
	flags.String("name", "", "Project name.")
	flags.String("from_id", "", "Existing project id to copy.")
	flags.Int64("tpl_id", 0, "Template id to use.")
}

func addTplListFlags(flags *pflag.FlagSet) {
	flags.Int64("category_id", 0, "Filter by template category id.")
	flags.Bool("recommend", false, "List the platform's recommended templates.")
	flags.Int("limit", 50, "Result limit.")
	flags.Int("offset", 0, "Result offset.")
	flags.Bool("json", false, "Print the raw template list as JSON.")
}

func addRefsSearchFlags(flags *pflag.FlagSet) {
	flags.String("industry", "", "The site's industry (required); see creght refs vocab.")
	flags.String("site_type", "", "The kind of site; see creght refs vocab.")
	flags.String("page_type", "", "Only when designing one specific page or asset, e.g. \"EDM 邮件\".")
	flags.Int("limit", 12, "How many references, max 16.")
	flags.String("save", "", "Download the images into this directory.")
	flags.Bool("json", false, "Print the result as JSON.")
}

func addTplJSONFlag(flags *pflag.FlagSet) {
	flags.Bool("json", false, "Print the raw response as JSON.")
}

func addTplUseFlags(flags *pflag.FlagSet) {
	flags.String("name", "", "Name for the new project.")
	flags.Bool("json", false, "Print the created project and sites as JSON.")
}

func addListFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.Int("limit", 100, "Result limit.")
	flags.Int("offset", 0, "Result offset.")
}

func addGetFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("id", "", "Resource id.")
	flags.String("key", "", "Resource key.")
}

func addSchemaCreateFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("key", "", "Resource key.")
	flags.String("name", "", "Resource name.")
	flags.String("desc", "", "Resource description.")
	flags.String("schema", "", "JSON schema or resource JSON file.")
}

func addSchemaUpdateFlags(flags *pflag.FlagSet) {
	addSchemaCreateFlags(flags)
	flags.String("id", "", "Resource id.")
	flags.String("new-key", "", "New resource key.")
}

func addContentBaseFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("collection", "", "Collection key or id.")
}

func addContentListFlags(flags *pflag.FlagSet) {
	addContentBaseFlags(flags)
	flags.Int("limit", 20, "Result limit.")
	flags.Int("offset", 0, "Result offset.")
	flags.String("search_key", "", "Search key.")
	flags.String("order_by", "", "Order by.")
	flags.String("filter", "", "JSON request body or filter file.")
}

func addContentGetFlags(flags *pflag.FlagSet) {
	addContentBaseFlags(flags)
	flags.String("id", "", "Content id.")
	flags.String("slug", "", "Content slug.")
	flags.String("out", "", "Write JSON output to file instead of stdout.")
}

func addContentCreateFlags(flags *pflag.FlagSet) {
	addContentBaseFlags(flags)
	flags.String("data", "", "Content JSON file.")
	flags.String("slug", "", "Content slug.")
	flags.Int("sort", 0, "Content sort.")
}

func addContentUpdateFlags(flags *pflag.FlagSet) {
	addContentCreateFlags(flags)
	flags.String("id", "", "Content id.")
	flags.Bool("publish", true, "Publish content update.")
}

func addContentDeleteFlags(flags *pflag.FlagSet) {
	addContentBaseFlags(flags)
	flags.String("id", "", "Content id.")
}

func addFormCreateFlags(flags *pflag.FlagSet) {
	addSchemaCreateFlags(flags)
	flags.String("setting", "", "Form setting JSON file.")
}

func addFormUpdateFlags(flags *pflag.FlagSet) {
	addSchemaUpdateFlags(flags)
	flags.String("setting", "", "Form setting JSON file.")
}

func addFormLogsFlags(flags *pflag.FlagSet) {
	addGetFlags(flags)
	flags.Int("limit", 20, "Result limit.")
	flags.Int("offset", 0, "Result offset.")
}

func addFormLogFlags(flags *pflag.FlagSet) {
	addGetFlags(flags)
	flags.String("log_id", "", "Form log id.")
}

func addFormSubmitFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("key", "", "Form key.")
	flags.String("data", "", "Form payload JSON file.")
	flags.String("from_url", "", "Form source URL.")
	flags.String("uid", "", "Submitter uid.")
	flags.String("ua", "", "Submitter user agent.")
	flags.String("ip", "", "Submitter IP.")
}

func addTableRecordBaseFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("table", "", "Table key or id.")
}

func addTableRecordListFlags(flags *pflag.FlagSet) {
	addTableRecordBaseFlags(flags)
	flags.Int("limit", 20, "Result limit.")
	flags.Int("offset", 0, "Result offset.")
	flags.String("order_by", "", `Sort: "<column> asc|desc", comma separated; business fields as body.<key>.`)
	flags.String("where", "", `Equality shorthand {"<field>": <value>}: inline JSON or a file path.`)
	flags.String("filter", "", `Structured filter {"conditions":[{"fieldId","operator","value"}]}: inline JSON or a file path.`)
}

func addTableRecordGetFlags(flags *pflag.FlagSet) {
	addTableRecordBaseFlags(flags)
	flags.String("id", "", "Record id.")
	flags.String("out", "", "Write JSON output to file instead of stdout.")
}

func addTableRecordCreateFlags(flags *pflag.FlagSet) {
	addTableRecordBaseFlags(flags)
	flags.String("data", "", "Record JSON file.")
	flags.Int("sort", 0, "Record sort.")
}

func addTableRecordUpdateFlags(flags *pflag.FlagSet) {
	addTableRecordCreateFlags(flags)
	flags.String("id", "", "Record id.")
}

func addFuncRunFlags(flags *pflag.FlagSet) {
	addSiteIDFlag(flags)
	flags.String("key", "", "Func key or key.method.")
	flags.String("method", "", "Method name.")
	flags.String("input", "", "Input JSON file.")
	flags.Int("timeout_ms", 0, "Timeout in milliseconds.")
}
