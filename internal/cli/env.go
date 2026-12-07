package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/creght-dev/creght-cli/internal/creght"
	"golang.org/x/term"
)

// runEnv manages a project's environment variables, which Func backend code
// reads at run time. They belong to the project, so every site in it sees the
// same set.
//
// Two types share one list: a secret's value is write-only (the API never
// returns it), a variable's value is readable. Values are taken the way
// `gh secret set` takes them — a hidden prompt, stdin, --body, or a dotenv
// file — and never as NAME=VALUE, so they stay out of shell history.
func runEnv(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printEnvUsage()
		return nil
	}
	switch args[0] {
	case "list", "ls":
		return runEnvList(ctx, args[1:])
	case "set":
		return runEnvSet(ctx, args[1:])
	case "unset", "delete", "rm":
		return runEnvUnset(ctx, args[1:])
	case "help", "-h", "--help":
		printEnvUsage()
		return nil
	default:
		return fmt.Errorf("unknown env command: %s", args[0])
	}
}

func printEnvUsage() {
	fmt.Println(`creght env

Usage:
  creght env list [--json]
  creght env set <NAME> [--body=<value>] [--type=secret|variable] [--desc=<text>]
  creght env set -f <file.env> [--type=secret|variable]
  creght env unset <NAME>

Without --body, set reads the value from stdin, or prompts for it without
echoing when stdin is a terminal. Inside a pulled workspace --site_id is
optional; the variables belong to the site's project.`)
}

var envKeyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validEnvKey(key string) error {
	if !envKeyRE.MatchString(key) {
		return fmt.Errorf("invalid name %q: use letters, digits and underscores, starting with a letter or underscore", key)
	}
	return nil
}

func normalizeEnvType(t string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "secret":
		return "secret", nil
	case "variable", "var":
		return "variable", nil
	}
	return "", fmt.Errorf("--type must be secret or variable")
}

// stdinIsTerminal is a variable so tests can pretend to be a terminal or a pipe.
var stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// readHidden reads one line from the terminal without echoing it.
var readHidden = func(prompt string, out io.Writer) (string, error) {
	fmt.Fprint(out, prompt)
	bs, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(out)
	return string(bs), err
}

// envStdin is where set reads a piped value from.
var envStdin io.Reader = os.Stdin

func (r *invocation) envProject(fsName string, args []string, extra func(fs *flag.FlagSet)) (*creght.Client, string, []string, error) {
	client, projectID, positionals, _, err := r.envProjectFlags(fsName, args, extra)
	return client, projectID, positionals, err
}

func (r *invocation) envProjectFlags(fsName string, args []string, extra func(fs *flag.FlagSet)) (*creght.Client, string, []string, *flag.FlagSet, error) {
	fs := r.flags(fsName)
	siteID, dir := siteTargetFlags(fs)
	if extra != nil {
		extra(fs)
	}
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return nil, "", nil, nil, err
	}
	projectID, _, _, err := r.resolveSiteTarget(fs, *siteID, *dir, true)
	if err != nil {
		return nil, "", nil, nil, err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return nil, "", nil, nil, err
	}
	return client, projectID, positionals, fs, nil
}

func runEnvList(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var jsonOut *bool
	client, projectID, positionals, err := r.envProject("env list", args, func(fs *flag.FlagSet) {
		jsonOut = fs.Bool("json", false, "output the variables as JSON (secret values are never included)")
	})
	if err != nil {
		return err
	}
	if len(positionals) != 0 {
		return fmt.Errorf("env list takes no arguments")
	}
	list, err := client.ListEnv(ctx, projectID)
	if err != nil {
		return err
	}
	if *jsonOut {
		if list.List == nil {
			list.List = []creght.ProjectEnv{}
		}
		return r.printJSON(list.List)
	}
	if len(list.List) == 0 {
		fmt.Fprintln(r.out, "No environment variables. Add one with: creght env set <NAME>")
		return nil
	}
	tw := tabwriter.NewWriter(r.out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPE\tVALUE\tDESCRIPTION\tUPDATED")
	for _, e := range list.List {
		value := e.Value
		if e.Type != "variable" {
			value = "******"
			if !e.HasValue {
				value = "(empty)"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.Key, e.Type, oneLine(value, 40), oneLine(e.Desc, 40), e.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	return tw.Flush()
}

// oneLine keeps a table cell on one line and within width runes.
func oneLine(s string, width int) string {
	s = strings.Join(strings.Fields(s), " ")
	rs := []rune(s)
	if len(rs) > width {
		return string(rs[:width-1]) + "…"
	}
	return s
}

func runEnvSet(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	args = expandEnvFileShorthand(args)
	var body, typ, desc, file *string
	client, projectID, positionals, fs, err := r.envProjectFlags("env set", args, func(fs *flag.FlagSet) {
		body = fs.String("body", "", "the value (read from stdin, or a hidden prompt, when omitted)")
		typ = fs.String("type", "", "secret (default for new variables; value is write-only) or variable (value is readable)")
		desc = fs.String("desc", "", "description")
		file = fs.String("env-file", "", "set every NAME=VALUE in a dotenv file")
	})
	if err != nil {
		return err
	}
	bodySet := flagWasSet(fs, "body")
	typeSet := flagWasSet(fs, "type")
	descSet := flagWasSet(fs, "desc")
	if typeSet {
		if _, err := normalizeEnvType(*typ); err != nil {
			return err
		}
	}

	existing, err := client.ListEnv(ctx, projectID)
	if err != nil {
		return err
	}
	current := map[string]creght.ProjectEnv{}
	for _, e := range existing.List {
		current[e.Key] = e
	}

	if *file != "" {
		if len(positionals) != 0 || bodySet || descSet {
			return fmt.Errorf("-f takes the names and values from the file; do not pass a NAME, --body or --desc")
		}
		entries, err := readDotenv(*file)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return fmt.Errorf("%s has no NAME=VALUE lines", *file)
		}
		for _, e := range entries {
			if err := setOneEnv(ctx, r, client, projectID, current, e.key, e.value, *typ, typeSet, "", false); err != nil {
				return fmt.Errorf("%s: %w", e.key, err)
			}
		}
		return nil
	}

	if len(positionals) != 1 {
		return fmt.Errorf("usage: creght env set <NAME> [--body=<value>]  (NAME=VALUE is not accepted, to keep values out of shell history)")
	}
	key := positionals[0]
	if strings.Contains(key, "=") {
		return fmt.Errorf("pass the value with --body, stdin or the prompt, not as NAME=VALUE (it would stay in your shell history)")
	}
	if err := validEnvKey(key); err != nil {
		return err
	}

	value := *body
	if !bodySet {
		if stdinIsTerminal() {
			value, err = readHidden(fmt.Sprintf("Value for %s: ", key), r.out)
			if err != nil {
				return fmt.Errorf("read value: %w", err)
			}
		} else {
			bs, err := io.ReadAll(envStdin)
			if err != nil {
				return fmt.Errorf("read value from stdin: %w", err)
			}
			// A trailing newline comes from echo / the file's last line, not the value.
			value = strings.TrimRight(string(bs), "\r\n")
		}
	}
	if value == "" {
		return fmt.Errorf("the value is empty; nothing set")
	}
	return setOneEnv(ctx, r, client, projectID, current, key, value, *typ, typeSet, *desc, descSet)
}

// setOneEnv creates a variable, or changes only what was asked on an existing
// one: the backend's create replaces the whole row, which would wipe the
// description and reset the type of a variable that is only getting a new value.
func setOneEnv(ctx context.Context, r *invocation, client *creght.Client, projectID string, current map[string]creght.ProjectEnv, key, value, typ string, typeSet bool, desc string, descSet bool) error {
	if err := validEnvKey(key); err != nil {
		return err
	}
	envType, _ := normalizeEnvType(typ)
	old, exists := current[key]
	if !exists {
		if err := client.CreateEnv(ctx, projectID, creght.ProjectEnv{Key: key, Value: value, Type: envType, Desc: desc}); err != nil {
			return err
		}
		fmt.Fprintf(r.out, "Created %s %s.\n", envType, key)
		current[key] = creght.ProjectEnv{Key: key, Type: envType}
		return nil
	}
	update := creght.EnvUpdate{Value: &value}
	if typeSet {
		update.Type = &envType
	} else {
		envType = old.Type
	}
	if descSet {
		update.Desc = &desc
	}
	if err := client.UpdateEnv(ctx, projectID, key, update); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Updated %s %s.\n", envType, key)
	return nil
}

func runEnvUnset(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	client, projectID, positionals, err := r.envProject("env unset", args, nil)
	if err != nil {
		return err
	}
	if len(positionals) != 1 {
		return fmt.Errorf("usage: creght env unset <NAME>")
	}
	key := positionals[0]
	if err := validEnvKey(key); err != nil {
		return err
	}
	list, err := client.ListEnv(ctx, projectID)
	if err != nil {
		return err
	}
	found := false
	for _, e := range list.List {
		if e.Key == key {
			found = true
			break
		}
	}
	if !found {
		// The backend deletes nothing without complaint; say so instead.
		return fmt.Errorf("%s is not set in this project", key)
	}
	if err := client.DeleteEnv(ctx, projectID, key); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Deleted %s.\n", key)
	return nil
}

// expandEnvFileShorthand turns gh's -f into --env-file before the runner's
// own flag set, which only knows the long name, parses the arguments.
func expandEnvFileShorthand(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		switch {
		case a == "-f":
			a = "--env-file"
		case strings.HasPrefix(a, "-f="):
			a = "--env-file=" + strings.TrimPrefix(a, "-f=")
		}
		out = append(out, a)
	}
	return out
}

// parseInterspersed parses flags that may come before, between or after the
// positional arguments (creght env set NAME --body x, creght domain add d
// --primary), which the standard flag package stops at the first positional
// for. It returns the positionals in order.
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
		positionals = append(positionals, rest[0])
		args = rest[1:]
	}
}

type dotenvEntry struct {
	key   string
	value string
}

// readDotenv parses NAME=VALUE lines: blank lines and # comments are skipped,
// an optional leading "export " is dropped, and a value in double quotes is
// unquoted with Go escapes (\n, \"), one in single quotes taken literally.
func readDotenv(path string) ([]dotenvEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseDotenv(f)
}

func parseDotenv(rd io.Reader) ([]dotenvEntry, error) {
	var out []dotenvEntry
	seen := map[string]int{}
	sc := bufio.NewScanner(rd)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		text = strings.TrimPrefix(text, "export ")
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected NAME=VALUE", line)
		}
		key = strings.TrimSpace(key)
		if err := validEnvKey(key); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		value = strings.TrimSpace(value)
		switch {
		case len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"':
			unq, err := strconv.Unquote(value)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			value = unq
		case len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'':
			value = value[1 : len(value)-1]
		default:
			if i := strings.Index(value, " #"); i >= 0 {
				value = strings.TrimSpace(value[:i])
			}
		}
		if i, dup := seen[key]; dup {
			out[i].value = value // the last one wins, as in a shell
			continue
		}
		seen[key] = len(out)
		out = append(out, dotenvEntry{key: key, value: value})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
