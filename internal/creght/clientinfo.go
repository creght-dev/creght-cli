package creght

import (
	"net/http"
	"runtime"
	"strings"
	"sync"
)

// ClientInfo says which program sent a request, so the platform can tell a
// CLI push from an editor save and count which local coding agent (Claude
// Code, Codex, Cursor...) drove it. It carries labels only: never environment
// values, paths or command lines.
type ClientInfo struct {
	// Client is "cli/<version>" for the standalone binary and
	// "cli-embedded/<version>" for pkg/cli inside a host program.
	Client string
	// Version is the CLI version, used for the User-Agent.
	Version string
	// Agent is the detected agent, "name" or "name/version"; empty when none
	// was detected.
	Agent string
	// AgentHost is the app the command ran inside (gerdr, vscode, iterm...).
	AgentHost string
	// AgentSource says how Agent was found: explicit, env, process, or empty.
	AgentSource string
	// TTY reports whether stdin was a terminal, the best hint left for
	// "a person typed this" when no agent was detected.
	TTY bool
	// Command is the top-level command (push, pull, publish...).
	Command string
	// Invocation is a random id shared by every request of one command run,
	// so the backend counts one push once even though it sends several
	// site_action requests.
	Invocation string
}

var (
	defaultClientInfoMu sync.RWMutex
	defaultClientInfo   ClientInfo
)

// SetDefaultClientInfo sets the info every client created afterwards starts
// with. The standalone CLI calls it once per process; embedded runs set their
// own per client with SetClientInfo instead, since a host process may run
// several invocations at once.
func SetDefaultClientInfo(info ClientInfo) {
	defaultClientInfoMu.Lock()
	defaultClientInfo = info
	defaultClientInfoMu.Unlock()
}

func currentDefaultClientInfo() ClientInfo {
	defaultClientInfoMu.RLock()
	defer defaultClientInfoMu.RUnlock()
	return defaultClientInfo
}

// SetClientInfo replaces the info this client sends with every request.
func (c *Client) SetClientInfo(info ClientInfo) {
	c.info = info
}

// setClientHeaders adds the User-Agent and the X-Creght-* client headers.
// Empty fields are left out rather than sent blank.
func (c *Client) setClientHeaders(req *http.Request) {
	info := c.info
	version := info.Version
	if version == "" {
		version = "dev"
	}
	req.Header.Set("User-Agent", "creght-cli/"+version+" ("+runtime.GOOS+"; "+runtime.GOARCH+")")
	set := func(name, value string) {
		if value = strings.TrimSpace(value); value != "" {
			req.Header.Set(name, value)
		}
	}
	set("X-Creght-Client", info.Client)
	set("X-Creght-Agent", info.Agent)
	set("X-Creght-Agent-Host", info.AgentHost)
	set("X-Creght-Agent-Source", info.AgentSource)
	set("X-Creght-Command", info.Command)
	set("X-Creght-Invocation", info.Invocation)
	if info.Client != "" {
		if info.TTY {
			req.Header.Set("X-Creght-Tty", "1")
		} else {
			req.Header.Set("X-Creght-Tty", "0")
		}
	}
}

// DefaultClientInfo is what SetDefaultClientInfo set for this process: the
// detected agent and so on. Embedded runs carry their own per client instead.
func DefaultClientInfo() ClientInfo {
	return currentDefaultClientInfo()
}
