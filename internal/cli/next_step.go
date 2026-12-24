package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/creght-dev/creght-cli/internal/creght"
)

// After the first publish of a project the CLI says, once, what the free
// subdomain can't do: a custom domain and the Hong Kong / US nodes. Agents
// relay this to the person, who otherwise never sees the editor where these
// live. Only creght.cn and creght.com have these plans; other deployments and
// embedded runs (the host app owns its own UI) print nothing. A site already
// served on a custom domain has upgraded, so it gets nothing either.

const publishNextStepHint = "publish_next_step"

func hintsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "creght", "hints.json"), nil
}

// hintShown records that hint was shown for key and reports whether it had
// been already. When the file can't be read or written the hint is shown
// (better twice than never) but the error isn't surfaced: it's a nicety.
func hintShown(path, hint, key string) bool {
	seen := map[string]map[string]bool{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	if seen[hint][key] {
		return true
	}
	if seen[hint] == nil {
		seen[hint] = map[string]bool{}
	}
	seen[hint][key] = true
	if b, err := json.MarshalIndent(seen, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, b, 0o600)
	}
	return false
}

// creghtSiteOrigin is the marketing site for an API host, or "" when the host
// isn't creght.cn / creght.com.
func creghtSiteOrigin(apiHost string) string {
	u, err := url.Parse(strings.TrimSpace(apiHost))
	if err != nil {
		return ""
	}
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "creght.cn":
		return "https://www.creght.cn"
	case "creght.com":
		return "https://www.creght.com"
	}
	return ""
}

func onlySystemDomains(targets []string) bool {
	for _, t := range targets {
		host := strings.ToLower(strings.TrimSpace(t))
		if i := strings.Index(host, "://"); i >= 0 {
			host = host[i+3:]
		}
		host = strings.TrimRight(host, "/")
		if host != "" && !strings.Contains(host, ".site.creght.") {
			return false
		}
	}
	return true
}

func printPublishNextSteps(out io.Writer, hints string, apiHost, projectID string, targets []string, agent string) {
	origin := creghtSiteOrigin(apiHost)
	if origin == "" || !onlySystemDomains(targets) || hintShown(hints, publishNextStepHint, projectID) {
		return
	}
	agent, _, _ = strings.Cut(agent, "/")
	if agent == "" {
		agent = "unknown"
	}
	q := url.Values{"utm_source": {"creght-cli"}, "utm_medium": {agent}, "utm_campaign": {"publish_next_step"}}
	fmt.Fprintln(out, "\nNext steps (shown once for this project):")
	fmt.Fprintln(out, "  Use your own domain:   creght domain add www.example.com   (Pro plan)")
	fmt.Fprintln(out, "  Open fast in China and abroad: switch to the Hong Kong or US node in the editor, Settings → Server node   (Pro plan)")
	fmt.Fprintf(out, "  Plans: %s/price?%s\n", origin, q.Encode())
}

func defaultAgentName() string {
	return creght.DefaultClientInfo().Agent
}
