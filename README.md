# Creght CLI

Creght CLI is a thin local bridge for syncing site code between a local directory and Creght.

Creght remains responsible for cloud rendering, CMS, assets, and the preview environment. The CLI does not render sites locally; use `creght url` to print the canonical remote preview address.

## Install

Using npm:

```bash
npm install -g creght-cli
```

Build from source:

```bash
git clone https://github.com/creght-dev/creght-cli.git
cd creght-cli
go build -o creght ./cmd/creght
```

Optional:

```bash
mv ./creght /usr/local/bin/creght
```

## Update

Update the CLI in place to the newest published release:

```bash
creght update
creght update --check   # report versions, install nothing
```

The install method is detected, not assumed. A binary vendored by the npm package is updated by running `npm install -g creght-cli@<version>`, so the package's own metadata stays consistent with the binary; a standalone binary is replaced directly with the release archive for the running platform, after its SHA-256 is verified against the release checksums. A local `go build` reports `dev` and is never overwritten.

The CLI also keeps itself current. A regular command start spawns this update in the background — at most once per hour — so the command itself is never delayed; the next start runs the new version and prints a one-line notice. Set `CREGHT_NO_AUTO_UPDATE=1` to disable auto-update; the background run logs to `update.log` next to the CLI's `config.json`.

## Login

For production:

```bash
creght login
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght login --web=http://localhost:5173
```

The command opens a browser authorization page. After authorization succeeds, the CLI stores the token in:

```text
~/Library/Application Support/creght/config.json
```

The config file contains the default API host and CLI tokens. Tokens are stored per API host, so logging in to `https://creght.cn`, `https://creght.com`, or a local backend does not overwrite the other hosts' login state.

`CREGHT_API_HOST` applies to the single command it is set on and never changes the saved default or a workspace's recorded host. A login prefixed with it saves a token for that host and leaves the default alone, so a later bare `creght project list` still talks to the default host. A login run inside a pulled workspace behaves the same way. See [API Host](#api-host) for the full resolution order.

When `--web` is omitted, the CLI uses `CREGHT_WEB_HOST` if set. For local API hosts such as `localhost` or `127.0.0.1`, it defaults to `http://localhost:5173`.
For production, the default API host and default web host are both `https://creght.cn`.

## Token from the environment

A program that already holds a Creght token — say, an app that connects to
Creght over OAuth and runs `creght` for the user — passes it in instead of
making the user log in to the CLI:

```bash
CREGHT_API_HOST=https://creght.cn CREGHT_TOKEN=<token> creght pull --site_id=<pid>/<sid> --dir=./mysite
```

- `CREGHT_TOKEN` outranks the token saved in `config.json` for every command it
  is set on. It is sent to whichever API host is in effect, so set
  `CREGHT_API_HOST` alongside it to name the deployment that issued it.
- The CLI never saves, refreshes or revokes it. When the backend rejects it
  (401), the error names `CREGHT_TOKEN` and says the program that set it has to
  supply a new one:

  ```text
  GET /api/u/project_list: 请登录后操作
  The token comes from CREGHT_TOKEN and https://creght.cn did not accept it: it has expired, was revoked, or was issued by another Creght deployment. creght does not refresh it; the program that set CREGHT_TOKEN has to supply a new one. Unset CREGHT_TOKEN to use the saved login instead.
  ```

- `creght login` and `creght logout` refuse to run while it is set, and change
  nothing: a login would save a token the variable overrides, and a logout
  would revoke a token the CLI does not own.
- `creght whoami` (and `creght -h`) show which token is in use.

### Token command

One token serves one deployment until it expires. A program whose user has
sites on several deployments, or that runs `creght` over a session longer than
a token lives, sets `CREGHT_TOKEN_COMMAND` instead — a command line, in the
manner of git's credential helpers, that prints a token for a given host:

```bash
CREGHT_TOKEN_COMMAND='"/Applications/My App.app/Contents/MacOS/myapp" creght token'
```

- Once the CLI knows which host the command talks to (see [API Host](#api-host)),
  it runs the command with `--host <host>` appended — for a site pulled from
  talizen.com, `"/Applications/My App.app/Contents/MacOS/myapp" creght token --host https://talizen.com` —
  and sends its stdout, trimmed, as the token.
- The value is split into words like a shell would (single and double quotes,
  backslash escapes; on Windows a backslash is always literal, so
  `"C:\Program Files\My App\myapp.exe" creght token` works) and run directly,
  never through a shell.
- It runs at most once per host per `creght` invocation, and only when a
  request needs a token; `creght -h` never runs it.
- A non-zero exit fails the command with the helper's stderr as the message,
  so the helper can say why it has no token for that host.
- It outranks `CREGHT_TOKEN` and the saved login. `login` and `logout` refuse
  to run while it is set, as with `CREGHT_TOKEN`.

## Who am I

```bash
creght whoami
creght whoami --json
```

Prints the API host in effect, where the token comes from
(`CREGHT_TOKEN_COMMAND`, `CREGHT_TOKEN`, the saved login, or none) and the
account it belongs to. It asks the backend, so a token that is no longer
accepted fails here too. `--json` prints `{"api_host","token_source","user"}`
with `token_source` one of `command`, `env`, `saved`, `none`.

## Logout

Remove the saved CLI login for the current API host:

```bash
creght logout
```

`logout` revokes and forgets the token of the API host in effect — the workspace's recorded host, `CREGHT_API_HOST`, or the saved default, resolved the same way as every other command. Other saved hosts remain logged in.

Logging out never moves the default API host, not even when the default is the host being logged out of: the next command still talks to that host and asks you to run `creght login`. The config file is deleted only when no token is left and the default is the built-in one.

## Client Headers

Every request to the Creght backend says which program sent it, so the
platform can tell a CLI push from an editor save and see which coding agents
people use with the CLI:

| Header | Example | Meaning |
| --- | --- | --- |
| `User-Agent` | `creght-cli/0.32.0 (darwin; arm64)` | CLI version, OS and CPU |
| `X-Creght-Client` | `cli/0.32.0` | `cli` or `cli-embedded` (pkg/cli in a host program) |
| `X-Creght-Agent` | `claude-code` | The coding agent running the command, when one is detected |
| `X-Creght-Agent-Host` | `vscode` | The app the command runs in (`gerdr`, `cursor-ide`, `iterm`, `ci`...) |
| `X-Creght-Agent-Source` | `env` | How the agent was found: `explicit`, `env` or `process` |
| `X-Creght-Tty` | `0` | Whether stdin is a terminal |
| `X-Creght-Command` | `push` | The top-level command |
| `X-Creght-Invocation` | random hex | One id per command run, shared by all its requests |

Only these labels are sent. The CLI reads the variables coding agents set for
the commands they run (for example `CLAUDECODE`, `CODEX_SANDBOX`,
`CURSOR_AGENT`, `GEMINI_CLI`, `ANTIGRAVITY_AGENT`, `WORKBUDDY_APP_NAME`,
`CODEBUDDY_HOST`) and the names of its parent processes. If no specific agent
variable matches, the CLI checks `AI_AGENT` and then `GERDR_NATIVE_SESSION_ID`.
Only sanitized agent labels and versions are included in the agent header.
Paths, session IDs and command lines stay local.

A program that runs `creght` for an agent can name it explicitly, which wins
over detection:

```bash
CREGHT_AGENT=my-agent/1.4.0 creght push
```

The value is `name` or `name/version`, lowercase letters, digits, `.`, `_` and
`-`, up to 40 characters each; anything else is ignored. The embedded CLI
(`pkg/cli`) does no detection: it reads `CREGHT_AGENT` and
`CREGHT_AGENT_HOST` from `Options.Getenv` only.

## API Host

The host a command talks to is resolved most-specific-first:

| Order | Source | Scope |
| --- | --- | --- |
| 1 | `api_host` in `.creght/state.json` of the site directory the command works on (its `--dir`), or else discovered from the working directory or its parents | that workspace |
| 2 | `CREGHT_API_HOST` environment variable | the one command it prefixes |
| 3 | the saved default (`creght config set api_host`) | this machine |
| 4 | the built-in default, `https://creght.cn` | — |

`creght -h` prints the host in effect and names which of the four it came from, giving the directory when it was auto-discovered:

```text
Current API host: https://talizen.com
  source: auto-discovered from workspace /Users/me/sites/talizen (.creght/state.json)
```

### Workspace auto-discovery

`creght pull` records the host it pulled from in `.creght/state.json`, so every later command inside that directory — or any subdirectory of it — reaches the same deployment with no prefix, even when the saved default names another:

```bash
CREGHT_API_HOST=https://talizen.com creght pull --site_id=<pid>/<sid> --dir=./mysite
cd ./mysite
creght diff     # talks to https://talizen.com, no prefix needed
creght push
```

The recorded host is written once, on the first state write, and never rewritten afterwards, and it outranks `CREGHT_API_HOST`: a site lives on one deployment, and a program that sets the variable once for a whole project — whose sites may sit on different deployments — must not send one site's files to another. The variable only decides for commands outside any workspace, and for the first pull into a new directory. A command given `--dir` takes the host of that directory's workspace, wherever it is run from.

Workspaces pulled by CLI versions before auto-discovery have no recorded host and fall through to the saved default, exactly as before. Pulling once records it.

### Saved default

Commands outside any workspace, and with no `CREGHT_API_HOST`, use the saved default — `https://creght.cn` until it is changed. Show it, along with any override or auto-discovery in effect:

```bash
creght config get
```

Change it:

```bash
creght config set api_host=https://creght.com
creght config set api_host=http://localhost:8433
```

This is the only thing that moves the default. Neither `login` nor `logout` does, whether the host came from `CREGHT_API_HOST` or from a workspace. Tokens are kept per API host, so switching to a host already logged in to needs no new login.

## List Projects

```bash
creght project list
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght project list
```

Example output:

```text
project_id    Project Name
  project_id/site_id    Site Name
```

Use the `project_id/site_id` value with `pull` and `push`.

## Create Project

Create a new project:

```bash
creght project create --name="My Project"
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght project create --name="My Project"
```

You can also create from an existing project or template when the backend allows it:

```bash
creght project create --name="My Project" --from_id=<project_id>
creght project create --name="My Project" --tpl_id=<template_id>
```

## Site Templates

Browse the platform's project templates and start a project from one. `list`
and `get` show each template's name, description, categories, and a preview URL
you can open to see the template rendered:

```bash
creght tpl list
creght tpl list --category_id=<id> --limit=20
creght tpl list --recommend
creght tpl categories
creght tpl get <template_id>
```

Every command accepts `--json` for machine-readable output.

Once a template is chosen, create a project from it. The command prints the new
project's sites in `project_id/site_id` form, ready for `creght pull`:

```bash
creght tpl use <template_id> --name="My Project"
```

## UI References

Search a curated library of well-designed real sites (plus EDMs, A+ modules,
KVs...) for visual references before deciding a new site's look. No login
needed:

```bash
creght refs vocab
creght refs search --industry="家居 / 家具 / 生活方式" --site_type=商城
creght refs search --industry="工业 / 制造 / B2B" --site_type=外贸B2B --save=./refs
```

Values must match `creght refs vocab`. `--page_type` narrows to one page or
asset type; `--save` downloads the images (1200px wide) for agents that read
local files; `--json` prints machine-readable output. Set `CREGHT_UI_REFS_URL`
to point at another library.

## Pull Site Workspace

Download the current remote site workspace into a local directory:

```bash
creght pull --site_id=<project_id>/<site_id> --dir=./mysite
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght pull --site_id=<project_id>/<site_id> --dir=./mysite
```

The command writes a file-based workspace:

```text
mysite/
  AGENTS.md
  page/...
  component/...
  talizen.config.ts
  backend/
    func/
      booking.ts
      profile/settings.ts
```

Local paths mirror remote site paths exactly: `page/Index.tsx` maps to
`/page/Index.tsx` and `backend/func/booking.ts` maps to
`/backend/func/booking.ts`.

Every file in the workspace is an ordinary site file. Func backend code is
simply the set of site files under `backend/func/`; for example
`backend/func/booking.ts` is the Func with key `booking`, and
`backend/func/profile/settings.ts` is `profile/settings`.

The first pull requires `--site_id` and usually `--dir`. After that,
`.creght/state.json` records the site reference. From the workspace root or any
child directory, `pull`, `diff`, and `push` find that file by walking upward,
so normal ongoing usage does not repeat either option:

```bash
creght pull
creght diff
creght push
```

Pass `--dir` and `--site_id` explicitly when operating on another workspace.

Single-file `<path>` arguments resolve from the current directory, git-style:
`creght push Index.tsx` run inside `page/` pushes `/page/Index.tsx`, while
paths starting with `/` are always workspace-root paths. When the discovered
workspace root differs from the current directory, commands print
`workspace: <root>` before doing anything.

### Ignoring workspace files

Add a `.creghtignore` file at the workspace root to exclude local and remote
paths from `pull`, `diff`, and `push`. Ignored remote files are left untouched,
including when using `push --delete` or `push --force`. The `.creghtignore`
file itself is always local and is never synced.

Order matters: an ignored path also loses its base state, so a rule added
before the remote copy was deleted leaves that copy live on the site with no
base for `push --delete` to plan from. `push` and `diff` name the remote files
a rule is hiding, and `creght rm <path>` deletes one of them. To clear several,
remove the rule and run `push` to rebuild their base state (`pull` instead if
the local and remote copies have diverged), delete the files locally, run
`push --delete`, then add the rule back.

The syntax follows common gitignore conventions: blank lines, `#` comments,
`!` negation, root-relative patterns, directory patterns, and `*`, `?`, and
`**` wildcards. For example:

```gitignore
# Ignore generated files
generated/*

# Keep one generated file in sync
!generated/keep.ts

*.local.ts
/scratch/
```

## Push Local Changes

Push the current local directory snapshot to Creght and exit:

```bash
cd ./mysite
creght push
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght push --site_id=<project_id>/<site_id> --dir=./mysite
```

The CLI scans the local workspace and diffs every file against the remote site
files. Local paths map to remote paths as-is, so `page/Index.tsx` becomes
`/page/Index.tsx` and `backend/func/**/*.ts` becomes `/backend/func/**/*.ts`.

All files flow through the same site file mechanism (`file_list` /
`site_action`). Func code is not a separate resource; creating, editing,
renaming, or deleting a file under `backend/func/` creates, updates, renames, or
deletes the corresponding site file, and Func code is versioned and published
together with the rest of the site.

`push` also saves the JSON tables that Func reads through `ctx.db`. Each
`platform/table/<key>.json` defines one table (`name`, optional `desc`,
`json_schema`; the file name is the key):

- a table that does not exist yet is created;
- an existing table is updated when its file changed in this push. If the table
  was changed elsewhere and the file was not, it is left alone and reported;
  `creght push platform/table/<key>.json` applies the file on purpose;
- deleting a file never deletes the table or its records.

Tables belong to the project, not to a site version, so a change is live at once.

## Resolve Conflicts

`pull` and `push` compare three versions of every file: the base snapshot
recorded at the last pull/push (hashes in `.creght/state.json`, contents under
`.creght/base/`), the current local file, and the current remote file.

When a file changed on both sides, `pull` three-way merges it:

- Non-overlapping edits merge automatically; the file is reported as `merged`
  and the result stays local until the next `push`.
- Overlapping edits write git-style conflict markers
  (`<<<<<<< local` / `=======` / `>>>>>>> remote`) into the file and `pull`
  exits non-zero.

List and resolve marker files:

```bash
creght resolve --list
creght resolve page/Index.tsx --ours    # keep the local side
creght resolve page/Index.tsx --theirs  # keep the remote side
```

Editing the markers by hand works too. `push` refuses to upload any file that
still contains conflict markers.

`push` reports a conflict for files changed on both sides — run `creght pull`
to merge them first, push the rest with `creght push --skip-conflicts`, or
overwrite remote with `creght push --force`. Before anything is overwritten
(local work by `pull`, diverged remote copies by `push --force`), the losing
content is backed up under `.creght/backup/<timestamp>-*/`.

`creght diff --json` marks each conflict with `reason`, `auto_mergeable`, and
`base_to_local_diff` / `base_to_remote_diff`, so agents can decide how to
resolve without extra round-trips.

## Site Addresses

Print every address a site answers on:

```bash
creght url
```

```text
Preview:  https://<site_id>.preview.creght.cn/
Live:     https://demo.creght.cn/   v11
          https://www.example.com/  v12 (pinned)
Editor:   https://creght.cn/teditor/project/<project_id>/site/<site_id>
```

- **Preview** always serves the current remote workspace, so a `push` shows up
  there immediately.
- **Live** lists each published domain and the version it serves. A pinned
  domain stays on its own version instead of following the site default.
- **Editor** opens the site in the Creght web editor.

Nothing is opened unless you ask, so the command also works over SSH, in CI,
and under an agent:

```bash
creght url --open                       # print, then open the preview
creght url --json                       # {"preview":...,"live":[...],"editor":...}
creght url --site_id=<project_id>/<site_id>
```

`creght preview` is an alias of `creght url` and takes the same flags. Inside a
pulled workspace `--site_id` is optional; it is read from `.creght/state.json`
like `pull`/`push` do.

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght url --site_id=<project_id>/<site_id>
```

## Publish Site

Publish a site:

```bash
creght publish --site_id=<project_id>/<site_id>
```

With a publish note:

```bash
creght publish --site_id=<project_id>/<site_id> --note="Update homepage copy"
```

For local development:

```bash
CREGHT_API_HOST=http://localhost:8433 creght publish --site_id=<project_id>/<site_id>
```

`publish` reports the version it created, so you can publish it again later:

```text
Published <project_id>/<site_id>
version 14 (id 458) is live on:
  https://demo.creght.cn/
```

## Site Versions

A site version is an immutable snapshot of the site's source files — the
platform equivalent of a git commit. Create one whenever a piece of work is
done, then publish whichever version you want the live site to serve.

Snapshots cover source files only. CMS content and the platform state under
`/platform/**` (CMS/form/table/auth definitions) are live, so publishing an
older version does not roll those back.

Inside a pulled workspace `--site_id` is optional; the version commands
discover `.creght/state.json` from the current directory or its parents, like
`pull`/`push` do.

Snapshot the current site source without publishing it:

```bash
creght version create --note="Add pricing page"
```

A version records the *remote* files, so local edits that were never pushed
would be missing from it. `create` therefore compares the workspace against the
site first and refuses to run while anything is unpushed:

```text
update /page/Index.tsx
1 change is not pushed yet and would be missing from this version; run creght
push first, or pass --allow-dirty to snapshot the remote site as it is
```

Run `creght push` first, or pass `--allow-dirty` to snapshot the remote site as
it is. The platform rejects a snapshot identical to the newest version, so
repeated `create` calls never pile up duplicates.

List versions, newest first:

```bash
creght version list
```

```text
   VERSION  ID   CREATED           FROM                  NOTE
   12       456  2026-08-05 14:31  api_generate_version  Add pricing page
*  11       455  2026-08-05 11:02  publish               Fix nav
   10       442  2026-08-04 18:40  agent                 -
* live: version 11 (id 455), served by demo.creght.cn
pinned: www.example.com -> version 12 (id 456)
1 change is pending on the site since the newest version; run creght version create to snapshot them
```

`*` marks the version the live site serves. `VERSION` is the per-site number
that `version publish` takes; `ID` is the platform-wide version id. Use
`--limit=<n>` to shorten the list and `--json` to get the raw publish state,
including every version, the pinned domains, and the exact files that changed
since the newest version.

Make an existing version live, forward to a newer one or back to an older one:

```bash
creght version publish 12
creght version publish 12 --note="Roll back nav change"
```

Every domain follows it except domains pinned to a specific version.
Publishing the version already being served is a no-op that just refreshes its
caches.

Publishing a version changes only which snapshot the live site serves — it
restores nothing. The editable site workspace and your local files are
untouched, and `creght pull` still fetches the current workspace rather than the
published version's files. So after rolling production back to an older version,
the workspace still holds the newer source and the next `publish` would ship it
again; to revert the code itself, edit locally and push.

`12` is the per-site number from the `VERSION` column. To reach a version older
than the window `version list` returns, select it by id instead:

```bash
creght version publish id:456
```

Bare `creght version` still prints the installed CLI version.

## Manage CMS Collections

List CMS collections:

```bash
creght cms collections --site_id=<project_id>/<site_id>
```

Create a collection from a JSON Schema file:

```bash
creght cms collection create --site_id=<project_id>/<site_id> --key=blogs --name="Blogs" --schema=./blogs.schema.json
```

Update or delete by collection key or id:

```bash
creght cms collection get --site_id=<project_id>/<site_id> --key=blogs
creght cms collection update --site_id=<project_id>/<site_id> --key=blogs --schema=./blogs.schema.json
creght cms collection delete --site_id=<project_id>/<site_id> --key=blogs
```

`--schema` can point to either a raw JSON Schema object or a full collection JSON object containing fields such as `key`, `name`, `desc`, and `json_schema`.

## Manage CMS Content

List, get, create, update, and delete content entries:

```bash
creght content list --site_id=<project_id>/<site_id> --collection=blogs
creght content get --site_id=<project_id>/<site_id> --collection=blogs --slug=hello-world
creght content get --site_id=<project_id>/<site_id> --collection=blogs --slug=hello-world --out=./content.json
creght content create --site_id=<project_id>/<site_id> --collection=blogs --data=./content.json --slug=hello-world
creght content update --site_id=<project_id>/<site_id> --collection=blogs --id=<content_id> --data=./content.json
creght content delete --site_id=<project_id>/<site_id> --collection=blogs --id=<content_id>
```

`--data` must be a full content object whose business fields sit under an object-valued `body` key. This is the only accepted format — a bare body is rejected with a format error, because guessing between the two shapes silently dropped fields whenever the body itself contained a name like `tags`, `slug`, or `sort`.

```json
{
  "slug": "typography-v02",
  "sort": 15,
  "body": {
    "title": "Typography V.02",
    "description": "100vh",
    "tags": ["skill"]
  }
}
```

Top-level `slug` and `sort` are optional; the `--slug` / `--sort` flags override the file only when actually passed:

```bash
creght content create --site_id=<project_id>/<site_id> --collection=prompts --data=./content.json --slug=typography-v02
creght content update --site_id=<project_id>/<site_id> --collection=prompts --id=<content_id> --sort=15
```

`update` applies a partial update, so `--data` is optional there — pass `--slug` / `--sort` alone to rename or reorder without re-submitting the body, as in the command above. `create` still requires `--data`.

`sort` controls the order editors see in the CMS list, bigger first. Omitting it lets `create` append the entry last and leaves `update`'s current value alone. Use `content update --sort` to reorder; deleting and recreating an entry changes its id, and site versions do not snapshot CMS content, so that cannot be undone.

One asymmetry worth knowing: the platform reads a zero `sort` on **create** as "auto-assign, append last", so a literal `0` cannot be created — `create --sort=0` appends. `update --sort=0` does store a real 0.

## Manage Forms

List, create, update, and delete forms:

```bash
creght form list --site_id=<project_id>/<site_id>
creght form create --site_id=<project_id>/<site_id> --key=contact-form --name="Contact form" --schema=./contact.schema.json
creght form get --site_id=<project_id>/<site_id> --key=contact-form
creght form update --site_id=<project_id>/<site_id> --key=contact-form --schema=./contact.schema.json
creght form delete --site_id=<project_id>/<site_id> --key=contact-form
```

Inspect and delete form submissions:

```bash
creght form logs --site_id=<project_id>/<site_id> --key=contact-form
creght form log get --site_id=<project_id>/<site_id> --key=contact-form --log_id=<log_id>
creght form log delete --site_id=<project_id>/<site_id> --key=contact-form --log_id=<log_id>
```

Submit a form payload through the platform API:

```bash
creght form submit --site_id=<project_id>/<site_id> --key=contact-form --data=./payload.json
```

After creating or changing CMS collections or forms, run `creght pull` again to refresh generated files such as `/types/cms.d.ts` and `/types/form.d.ts` before writing code that imports those types.

## Manage Backend Tables

Project JSON tables provide persistent data for Creght/Talizen Func code through
`ctx.db.*`.

```bash
creght table list --site_id=<project_id>/<site_id>
creght table create --site_id=<project_id>/<site_id> --key=appointments --name="Appointments" --schema=./appointments.schema.json
creght table get --site_id=<project_id>/<site_id> --key=appointments
creght table update --site_id=<project_id>/<site_id> --key=appointments --schema=./appointments.schema.json
creght table delete --site_id=<project_id>/<site_id> --key=appointments
```

Manage seed or operational records:

```bash
creght table record list --site_id=<project_id>/<site_id> --table=appointments
creght table record list --site_id=<project_id>/<site_id> --table=appointments --where=./where.json
creght table record get --site_id=<project_id>/<site_id> --table=appointments --id=<record_id> --out=./record.json
creght table record create --site_id=<project_id>/<site_id> --table=appointments --data=./record.json
creght table record update --site_id=<project_id>/<site_id> --table=appointments --id=<record_id> --data=./patch.json
creght table record delete --site_id=<project_id>/<site_id> --table=appointments --id=<record_id>
```

`record update` sends a patch body to the backend. Existing fields are merged,
and a `null` field value removes that field. Both `create` and `update` accept
`--sort=<n>`; omitting the flag leaves `sort` out of the request instead of
zeroing it. Unlike content, a record's `sort` cannot be set to `0` — the platform
ignores a zero sort on record update, so `--sort=0` is rejected there rather than
silently doing nothing, and on `create` it means "append last".

## Func Backend Code As Files

Func is for small project-level backend workflows such as bookings, RSVP,
availability checks, protected status updates, and JSON-table reads/writes.
Func code is stored as ordinary site source files under `backend/func/`; there
is no separate Func resource. A Func's key is its extensionless path under
`backend/func/`, for example `booking` or `profile/settings`.

The workflow is the same as for any site file:

1. Run `creght pull --site_id=<project_id>/<site_id> --dir=./mysite`.
2. Edit or create files under `./mysite/backend/func/`.
3. Run `creght push --site_id=<project_id>/<site_id> --dir=./mysite`.

Examples:

- `backend/func/booking.ts` <-> remote site file `/backend/func/booking.ts`, Func key `booking`
- `backend/func/profile/settings.ts` <-> remote `/backend/func/profile/settings.ts`, Func key `profile/settings`

Because Func code is just a site file, it is versioned and published together
with the site, and it participates in the same 3-way merge and conflict
detection as every other file. Deleting a local Func file deletes the remote
site file on the next push (with `--delete`); renaming is treated as delete + create.

Func files should use ESM exports and the `(input, ctx)` signature:

```ts
export function create(input, ctx) {
  return ctx.db.insert("appointments", input)
}
```

Page and component code should call Func through the `talizen/func` SDK:

```ts
import { invoke } from "talizen/func"

await invoke("booking.create", input)
```

Use `talizen/auth` for login, registration, logout, current-user state, and
OAuth. Do not implement passwords, sessions, or OAuth callbacks in Func.

`func run` is the only Func command; it posts to a dedicated invocation endpoint
to self-test a Func method with sample input:

```bash
creght func run --site_id=<project_id>/<site_id> --key=booking.create --input=./input.json
```

The output matches the Func HTTP response protocol: successful runs print
`{"result": ...}` and thrown Func errors print `{"error": "..."}`. There is no
top-level `ok` execution wrapper.

There are no `creght func list/get/create/update/delete` commands. Manage Func
code by editing `backend/func` files and syncing them with pull/push
like any other site file; `func run` only runs sample input.

## Upload Assets

Upload a local file through the Creght site asset flow:

```bash
creght upload --site_id=<project_id>/<site_id> --file=./image.png
```

The command prints the public file URL by default; use that URL directly from
site code. Use `--json` to also get `file_path` (the storage path behind the URL)
and `hash_exist` (true when the same content was already uploaded, so only the
record was created):

```bash
creght upload --site_id=<project_id>/<site_id> --file=./image.png --json
```

Optional flags:

```bash
creght upload --site_id=<project_id>/<site_id> --file=./image.png --name=hero.png --mimetype=image/png
```

JPEG and PNG files over 300 KB are re-encoded before uploading when that makes
them clearly smaller. Dimensions stay the same and the local file is not touched;
an opaque PNG may become a JPEG, so use the printed URL as it is. Pass
`--no-compress` to upload the original bytes (normal maps, data textures).
Passing `--name` or `--mimetype` turns compression off too.

A single file can be at most 50 MB unless the project's plan allows more, and all
files together count towards the plan's storage. The command prints a notice to
stderr once storage is 80% full, and fails when it is full.

## Push And Pull Boundary

`push` is one-way:

```text
local directory -> Creght remote site
```

`push` fetches the remote file list, compares base/local/remote, uploads local
changes, and then exits. It never merges remote edits into local files — that
is `pull`'s job. If you edit the same site in the Web editor, run `creght pull`
to merge those edits into the workspace before pushing (see Resolve
Conflicts above).

Use a test project/site while validating the CLI. Do not run `push --force`
against production content unless the local directory is intended to be the
source of truth.

## Go Package

The sync commands are also a Go package, for programs that pull and push site
code themselves instead of running the CLI:

```bash
go get github.com/creght-dev/creght-cli@latest
```

```go
import "github.com/creght-dev/creght-cli/pkg/sitesync"

c, err := sitesync.New(sitesync.Options{
	Host:  "https://creght.cn",
	Token: func(ctx context.Context) (string, error) { return accessToken(ctx) },
	Log:   os.Stderr, // the lines creght prints; nil discards them
})
site, _ := sitesync.ParseSite("<project_id>/<site_id>")

res, err := c.Pull(ctx, "./site", site, sitesync.PullOptions{})            // creght pull
diff, err := c.Diff(ctx, "./site", sitesync.DiffOptions{Delete: true})     // creght diff --json --delete
pushed, err := c.Push(ctx, "./site", sitesync.PushOptions{Delete: true})   // creght push --delete
n, err := sitesync.Resolve("./site", "page/Index.tsx", sitesync.Theirs)    // creght resolve --theirs
state, err := c.Versions(ctx, site)                                        // creght version list --json
snap, err := c.Pull(ctx, "./tpl", site, sitesync.PullOptions{VersionNo: 3}) // creght pull --version_no=3
```

The package reads and writes the same workspace format as the CLI, so the two
can take turns on one directory. It never starts a process and never touches the
CLI's `config.json`: the token function is called before every request, so a
caller that refreshes its own OAuth token always sends the current one. A 401
matches `sitesync.ErrUnauthorized`. Set `sitesync.Options.FileConcurrency` to
control workspace I/O during pull, diff and push. Zero uses eight concurrent
calls, and one uses serial I/O. The standalone CLI uses the same default. See
the package documentation for every option and result field.

## Commands

Creght CLI is a local bridge for Creght site code. It can authenticate with
Creght, list projects and sites, pull remote site files into a local directory
with three-way merge, push local files back to Creght, resolve conflicts, print
a site's preview and live addresses, and publish a site.

It can also manage site versions: immutable snapshots of a site's source files,
created and published like git commits.

The CLI commands still use the Creght backend and web app for the canonical
preview. The CLI does not render sites locally.

```bash
creght login [--web=https://creght.cn]
creght logout
creght whoami [--json]
creght config get
creght config set api_host=https://creght.cn
creght project list
creght pull --site_id=<project_id>/<site_id> --dir=./mysite
creght push --site_id=<project_id>/<site_id> --dir=./mysite
creght resolve --list
creght url [--open] [--json] [--site_id=<project_id>/<site_id>]
creght publish --site_id=<project_id>/<site_id> [--note=<note>]
creght cms collections --site_id=<project_id>/<site_id>
creght cms collection create --site_id=<project_id>/<site_id> --key=<key> --name=<name> --schema=./schema.json
creght content list --site_id=<project_id>/<site_id> --collection=<key>
creght content create --site_id=<project_id>/<site_id> --collection=<key> --data=./content.json
creght form list --site_id=<project_id>/<site_id>
creght form create --site_id=<project_id>/<site_id> --key=<key> --name=<name> --schema=./schema.json
creght table list --site_id=<project_id>/<site_id>
creght table record create --site_id=<project_id>/<site_id> --table=<key> --data=./record.json
creght func run --site_id=<project_id>/<site_id> --key=<key.method> --input=./input.json
creght upload --site_id=<project_id>/<site_id> --file=./image.png
creght version
creght version create [--note=<note>] [--allow-dirty]
creght version list [--limit=<n>] [--json]
creght version publish <version_no> [--note=<note>]
```

Command meanings:

- `login`: Authenticate this machine with Creght and save a CLI token for the current API host.
- `logout`: Remove the saved CLI login for the current API host.
- `whoami`: Show the API host in effect, where the token in use comes from (`CREGHT_TOKEN_COMMAND`, `CREGHT_TOKEN` or the saved login), and whose it is.
- `config`: Show (`config get`) or change (`config set api_host=<url>`) the saved default API host, used when neither a workspace's recorded host nor `CREGHT_API_HOST` applies.
- `project`: List available projects and sites. Use `project_id/site_id` with site commands. Also supports `project create`.
- `pull`: Download site files (including Func code under `backend/func/`) into a local workspace, three-way merging remote and local edits.
- `push`: Push local workspace changes to the remote site/project after a three-way conflict check.
- `rm`: Delete one remote site file by path, including a file hidden by `.creghtignore` that `push --delete` cannot reach. Leaves the local copy on disk.
- `resolve`: List files with conflict markers, or resolve one by keeping the local (`--ours`) or remote (`--theirs`) side.
- `url`: Print a site's preview, live and editor addresses; `--open` also opens the preview, `--json` prints them for scripting. `preview` is an alias.
- `publish`: Snapshot the current remote site source into a new version and make it live in one step.
- `cms`: Manage CMS collections.
- `content`: Manage CMS content entries.
- `form`: Manage forms and form submissions.
- `table`: Manage project JSON tables and records used by Func.
- `func`: Run project Func backend code with sample input. Func code itself is edited as `backend/func` site files and synced with pull/push.
- `upload`: Upload a local file as a Creght site asset and print its URL.
- `update`: Update the CLI to the latest published release, or report versions with `--check`.
- `version`: Print the installed CLI version. Subcommands manage site versions — immutable source snapshots: `version create` records one, `version list` shows them and which is live, `version publish` makes one live.

## Embedding the CLI in Go

Import `github.com/creght-dev/creght-cli/pkg/cli` to execute site commands in
your process. Pass the arguments after the `creght` command name.

```go
import creghtcli "github.com/creght-dev/creght-cli/pkg/cli"

code := creghtcli.Run(ctx, []string{"pull", "--site_id=project/site"}, creghtcli.Options{
    APIHost: "https://creght.cn",
    Token:   accessToken,
    Dir:     "projects/my-site",
    FS:      workspaceFS,
    Stdin:   stdin,
    Stdout:  stdout,
    Stderr:  stderr,
})
```

`Run(ctx context.Context, args []string, opts Options) (exitCode int)` returns
`0` on success and `1` on error. Command errors go to `Stderr`. Nil output
streams discard output, and nil `Stdin` is empty. Cancellation stops backend
requests and queued filesystem work. The CLI waits for in-flight filesystem
calls to return. Bind the context to your adapter if it can cancel those calls.

- `APIHost` is the deployment's absolute HTTP(S) URL. Supply the current user's
  `Token` for that deployment. The token stays in memory for the invocation.
  An empty token permits requests to public endpoints. A workspace stamped
  with a different host is refused by commands that open it.
- With `FS`, `Dir` is the working directory inside that filesystem. It defaults
  to `.`. A leading slash in `Dir` or `--dir` means the filesystem root. Relative
  `--dir` values resolve from `Dir`. With no `FS`, set `Dir` to an existing local
  directory. The CLI opens it as both the working directory and the root of
  the disk filesystem.
- `FileConcurrency` bounds workspace filesystem calls within an invocation.
  Zero uses eight concurrent calls. Set it to one if the adapter requires
  serial calls.
- `Getenv func(string) string` supplies the command environment. Currently only
  `CREGHT_WEB_HOST` is consulted, for editor links. Authentication always uses
  the explicit options. Embedded HTTP requests use a direct connection and
  refuse redirects.
- `AllowPublish` enables production writes via `publish` and `version publish`.
  Its zero value disables both. `push` writes the remote preview workspace.

The filesystem covers site files, `.creghtignore`, state, base objects, and
backups. Implement these methods using `io/fs` types.

```go
type FileSystem interface {
    ReadFile(name string) ([]byte, error)
    WriteFile(name string, data []byte, perm fs.FileMode) error
    ReadDir(name string) ([]fs.DirEntry, error)
    Stat(name string) (fs.FileInfo, error)
    MkdirAll(name string, perm fs.FileMode) error
    Remove(name string) error
}
```

Paths are slash-separated and relative to the filesystem root, represented by
`.`. Return errors matching `fs.ErrNotExist` for missing paths. `ReadDir` lists
immediate children. `MkdirAll` succeeds for existing directories. `Remove`
deletes one file or empty directory. A successful write must be visible to
subsequent reads. Confine all operations and symlink resolution to the supplied
filesystem root. Adapters used with concurrent I/O must support overlapping
calls, including calls to `MkdirAll` for the same directory. Object stores can
treat permission bits as advisory. Use a separate filesystem scope for each
tenant. Runs can execute concurrently.
Serialize edits and sync commands that share a workspace, including runs in
different processes.

A filesystem can also implement the optional `cli.ContentHasher` interface
to avoid reading unchanged worktree files during pull, status, diff and push.

```go
type ContentHasher interface {
    ContentHash(ctx context.Context, name string) (hash string, ok bool, err error)
}
```

Use the same root-relative paths as `FileSystem`. Return `ok=true` with the
`cli.HashBytes(body)` value for the current version of a file whose contents
are known to be valid UTF-8. If the cache has no entry for that version or
UTF-8 eligibility is unknown, return `ok=false` and the CLI reads the file
and computes its hash. An error aborts the command and identifies the file.
Hash lookups share the `FileConcurrency` limit with other filesystem calls.

The hash is the Creght file hash, a URL-safe Base64 Qiniu ETag of the exact
bytes using 4 MiB blocks. `cli.HashBytes` also preserves the CLI's empty-file
value `Fg==`. A storage provider's ETag can key the cache. Store the Creght
hash and UTF-8 eligibility as the cached values. The CLI still retrieves
bodies for operations such as uploads, merges, backups and conflict-marker
checks.

| Available in embedded mode | Behavior |
| --- | --- |
| `pull`, `push`, `diff`, `status`, `resolve`, `cat`, `rm` | Whole-workspace and single-file operations where supported. `status` shows the same plan as `diff`, including `--json`. `pull --version_no` can open a read-only snapshot. |
| `url`, `preview` | Print addresses. `--open` is unavailable. |
| `project list`, `whoami` | Project discovery and token identity. |
| `version`, `version list`, `version create`, `version cat`, `version diff`, `version rollback` | Read history, snapshot the site's source or restore the preview workspace. Rollback requires `--yes` to apply or `--dry_run` to preview. |
| `publish`, `version publish` | Available with `AllowPublish: true`. Top-level `publish` takes an explicit `--site_id`. |

Other commands, including login, logout, config, update, project creation,
package import/export and the platform data commands, return `云端不支持`
(unsupported in embedded mode). The embedded CLI uses the supplied credentials
and streams without accessing the desktop config, opening a browser, prompting
for input or spawning a subprocess.

## Release

GitHub Releases are created by GitHub Actions when a tag matching `v*` is pushed.
The same workflow publishes the npm package `creght-cli`.

The release workflow builds binaries for:

- macOS: `darwin/amd64`, `darwin/arm64`
- Linux: `linux/amd64`, `linux/arm64`
- Windows: `windows/amd64`, `windows/arm64`

Create and push a release tag:

```bash
git tag v0.1.0
git push origin v0.1.0
```

Before pushing a release tag, make sure `package.json` has the same version as the
tag without the leading `v`, and configure npm Trusted Publishing for `creght-cli`
with GitHub repository `creght/creght-cli` and workflow filename `release.yml`.

If this repository is mirrored to GitHub with a different remote name, push the tag to that remote:

```bash
git remote add github git@github.com:creght-dev/creght-cli.git
git push github main
git push github v0.1.0
```

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
