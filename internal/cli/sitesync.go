package cli

import (
	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/internal/workspace"
)

// syncClient uses the same canonical deployment and lazy token lookup that
// pkg/sitesync uses. The sync implementation itself lives in internal/workspace.
func (r *invocation) syncClient() (*creght.Client, Config, error) {
	if r.embedded != nil {
		return r.clientFromConfig()
	}
	cfg, err := loadConfig()
	if err != nil {
		return nil, Config{}, err
	}
	host, err := workspace.SyncAPIHost(cfg.APIHost)
	if err != nil {
		return nil, cfg, err
	}
	client := creght.NewClientWithTokenFunc(host, cfg.tokenFunc())
	client.SetAuthHint(authHint(cfg))
	return client, cfg, nil
}
