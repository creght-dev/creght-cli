package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/internal/workspace"
	"github.com/spf13/cobra"
)

type EmbeddedOptions struct {
	APIHost         string
	Token           string
	Stdin           io.Reader
	Stdout          io.Writer
	Stderr          io.Writer
	Dir             string
	FS              workspace.FileSystem
	FileConcurrency int
	Getenv          func(string) string
	AllowPublish    bool
}

// invocation holds dependencies for the shared site command handlers. A local
// invocation without embedded options follows the standalone CLI's config.
type invocation struct {
	embedded *EmbeddedOptions
	client   *creght.Client
	store    workspace.Storage
	cwd      string
	out      io.Writer
	errOut   io.Writer
}

type invocationKey struct{}

func invocationFor(ctx context.Context) *invocation {
	if run, ok := ctx.Value(invocationKey{}).(*invocation); ok {
		return run
	}
	return &invocation{store: (workspace.Storage{}).WithContext(ctx).WithWorkspaceCache(), out: os.Stdout, errOut: os.Stderr}
}

type diskRoot struct{ *os.Root }

func (d diskRoot) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(d.FS(), name)
}

func RunEmbedded(ctx context.Context, args []string, opts EmbeddedOptions) int {
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.Stdin == nil {
		opts.Stdin = strings.NewReader("")
	}
	if err := runEmbedded(ctx, args, opts); err != nil {
		fmt.Fprintln(opts.Stderr, err)
		return 1
	}
	return 0
}

// A transport without a proxy callback keeps embedded invocations independent
// of the process environment. Go's transport can safely pool connections.
var embeddedTransport = &http.Transport{
	ForceAttemptHTTP2:   true,
	MaxIdleConns:        100,
	IdleConnTimeout:     90 * time.Second,
	TLSHandshakeTimeout: 10 * time.Second,
}

func runEmbedded(ctx context.Context, args []string, opts EmbeddedOptions) error {
	if opts.FileConcurrency < 0 {
		return errors.New("FileConcurrency must be non-negative")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if hasVersionArg(args) {
		_, err := fmt.Fprintln(opts.Stdout, version)
		return err
	}
	run := &invocation{
		embedded: &opts, out: opts.Stdout, errOut: opts.Stderr,
		store: (workspace.Storage{FileConcurrency: opts.FileConcurrency}).WithContext(ctx).WithWorkspaceCache(),
	}
	if opts.FS == nil {
		if opts.Dir == "" {
			return fmt.Errorf("embedded CLI requires Dir when FS is nil")
		}
		root, err := os.OpenRoot(opts.Dir)
		if err != nil {
			return fmt.Errorf("open workspace filesystem: %w", err)
		}
		defer root.Close()
		run.store.FS = diskRoot{root}
		run.cwd = "."
	} else {
		run.store.FS = opts.FS
		cwd, err := workspace.LocalPath(path.Clean(strings.TrimPrefix(opts.Dir, "/")))
		if err != nil {
			return fmt.Errorf("invalid embedded working directory: %w", err)
		}
		run.cwd = cwd
	}
	host := canonicalAPIHost(opts.APIHost)
	u, err := url.Parse(host)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("embedded CLI requires APIHost to be an absolute HTTP(S) URL without credentials")
	}
	opts.APIHost = host
	run.client = creght.NewEmbeddedClient(host, opts.Token, embeddedTransport)
	run.client.SetAuthHint(authHint(Config{APIHost: host, TokenSource: tokenSourceEmbedded}))
	run.client.SetClientInfo(embeddedClientInfo(args, opts.Getenv))

	ctx = context.WithValue(ctx, invocationKey{}, run)
	cmd := newRootCommand(ctx, args)
	cmd.SetArgs(append([]string{}, args...)) // An empty slice must not fall back to os.Args.
	cmd.SetIn(opts.Stdin)
	cmd.SetOut(opts.Stdout)
	cmd.SetErr(opts.Stderr)
	return cmd.ExecuteContext(ctx)
}

func configureEmbeddedCommands(root *cobra.Command, run *invocation) {
	root.CompletionOptions.DisableDefaultCmd = true
	for _, cmd := range root.Commands() {
		switch cmd.Name() {
		case "pull", "push", "diff", "status", "resolve", "url", "preview", "cat", "rm", "whoami":
		case "project":
			cmd.Args = cobra.NoArgs
			for _, sub := range cmd.Commands() {
				if sub.Name() != "list" {
					blockEmbeddedCommand(sub, "command unavailable")
				}
			}
		case "version":
			cmd.Args = cobra.NoArgs
			for _, sub := range cmd.Commands() {
				switch sub.Name() {
				case "cat", "create", "diff", "list", "rollback":
				case "publish":
					if !run.embedded.AllowPublish {
						blockEmbeddedCommand(sub, "publishing is disabled by the host")
					}
				default:
					blockEmbeddedCommand(sub, "command unavailable")
				}
			}
		case "publish":
			if !run.embedded.AllowPublish {
				blockEmbeddedCommand(cmd, "publishing is disabled by the host")
			}
		default:
			blockEmbeddedCommand(cmd, "command unavailable")
		}
	}
}

func blockEmbeddedCommand(cmd *cobra.Command, reason string) {
	cmd.Hidden = true
	cmd.DisableFlagParsing = true
	cmd.Run = nil
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return embeddedUnsupported(cmd.CommandPath(), reason)
	}
	cmd.RemoveCommand(cmd.Commands()...)
}

func embeddedUnsupported(command, reason string) error {
	return fmt.Errorf("%s: 云端不支持 (unsupported in embedded mode): %s", command, reason)
}

func (r *invocation) clientFromConfig() (*creght.Client, Config, error) {
	if r.embedded == nil {
		return clientFromConfig()
	}
	return r.client, Config{APIHost: r.embedded.APIHost, TokenSource: tokenSourceEmbedded}, nil
}

func (r *invocation) webHost(apiHost string) string {
	if r.embedded == nil {
		return defaultWebHost(apiHost)
	}
	if r.embedded.Getenv != nil {
		if host := strings.TrimSpace(r.embedded.Getenv("CREGHT_WEB_HOST")); host != "" {
			return host
		}
	}
	return webHostFromAPIHost(apiHost)
}

func (r *invocation) flags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(r.errOut)
	return flags
}

func (r *invocation) printJSON(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(r.out, string(data))
	return err
}

func (r *invocation) directory(dir string) (string, error) {
	if r.embedded == nil {
		return dir, nil
	}
	if strings.HasPrefix(dir, "/") {
		dir = path.Clean(strings.TrimPrefix(dir, "/"))
	} else {
		dir = path.Join(filepath.ToSlash(r.cwd), dir)
	}
	local, err := workspace.LocalPath(dir)
	if err != nil {
		return "", fmt.Errorf("workspace directory must stay inside the filesystem root: %w", err)
	}
	return local, nil
}

func (r *invocation) resolveSiteWorkspace(dir, siteID string, discover, requireState bool) (string, string, error) {
	if r.embedded == nil {
		return resolveSiteWorkspace(dir, siteID, discover, requireState)
	}
	dir, err := r.directory(dir)
	if err != nil {
		return "", "", err
	}
	root, site, err := r.store.ResolveSiteWorkspace(dir, siteID, discover, requireState)
	if err != nil {
		return "", "", err
	}
	state, _, err := r.store.LoadWorkspaceState(root)
	if err != nil {
		return "", "", err
	}
	if host := canonicalAPIHost(state.APIHost); host != "" && host != r.embedded.APIHost {
		return "", "", errors.New("workspace API host differs from the APIHost supplied by the host program")
	}
	return root, site, nil
}

func (r *invocation) getwd() (string, error) {
	if r.embedded != nil {
		return r.cwd, nil
	}
	return os.Getwd()
}

func (r *invocation) evalSymlinks(name string) (string, error) {
	if r.embedded != nil {
		return name, nil
	}
	return filepath.EvalSymlinks(name)
}
