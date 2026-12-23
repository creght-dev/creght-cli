package cli

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/creght-dev/creght-cli/internal/creght"
)

// This file works out which local coding agent (Claude Code, Codex, Cursor...)
// is running the CLI, and which app it runs inside, so the platform can count
// which agents people push with. Only the resulting labels leave the machine:
// environment values, paths and command lines are read locally and dropped.
//
// Order: an explicit CREGHT_AGENT, then variables agents are known to set for
// the commands they run, then the names of the parent processes. Hosts that
// strip the environment (Gerdr runs agents with a minimal one) leave only the
// host label; such a host can set CREGHT_AGENT for the commands it runs.

// agentInfo is the detection result.
type agentInfo struct {
	// Name is the agent ("claude-code"), empty when none was detected.
	Name string
	// Version is the sanitized version supplied by the agent or an override.
	Version string
	// Host is the app the command ran inside ("gerdr", "vscode", "iterm").
	Host string
	// Source is how Name was found: explicit, env or process.
	Source string
}

// procInfo is one ancestor process: its executable and first argument, which
// for node/bun/python agents names the script being run.
type procInfo struct {
	Exe  string
	Arg1 string
}

var agentLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// sanitizeAgentLabel lowercases a label and returns "" unless it is a short
// plain token, so a malformed CREGHT_AGENT cannot put arbitrary text in a header.
func sanitizeAgentLabel(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if !agentLabelPattern.MatchString(v) {
		return ""
	}
	return v
}

// parseExplicitAgent reads CREGHT_AGENT or AI_AGENT, "name" or "name/version".
func parseExplicitAgent(v string) (name, version string) {
	name, version, _ = strings.Cut(strings.TrimSpace(v), "/")
	return sanitizeAgentLabel(name), sanitizeAgentLabel(version)
}

// claudeEntrypointHosts maps CLAUDE_CODE_ENTRYPOINT to the app Claude Code runs in.
var claudeEntrypointHosts = map[string]string{
	"claude-desktop": "claude-desktop",
	"claude-vscode":  "vscode",
}

// agentFromEnv applies the variables agents set for the shell commands they run.
func agentFromEnv(getenv func(string) string) agentInfo {
	switch {
	// WorkBuddy also exports CodeBuddy and Claude variables.
	case getenv("WORKBUDDY_APP_NAME") != "" || getenv("WORKBUDDY_APP_VERSION") != "":
		return agentInfo{Name: "workbuddy", Host: "workbuddy", Version: sanitizeAgentLabel(getenv("WORKBUDDY_APP_VERSION"))}
	case getenv("CODEBUDDY_HOST") != "" || getenv("CODEBUDDY_PROJECT_DIR") != "":
		return agentInfo{Name: "codebuddy"}
	case getenv("ANTIGRAVITY_AGENT") != "" || getenv("ANTIGRAVITY_CONVERSATION_ID") != "":
		return agentInfo{Name: "antigravity"}
	case getenv("CLAUDECODE") != "" || getenv("CLAUDE_CODE_ENTRYPOINT") != "":
		entry := strings.ToLower(getenv("CLAUDE_CODE_ENTRYPOINT"))
		host := claudeEntrypointHosts[entry]
		if host == "" && strings.HasPrefix(entry, "sdk") {
			host = "sdk"
		}
		return agentInfo{Name: "claude-code", Host: host}
	case getenv("CODEX_SANDBOX") != "" || getenv("CODEX_SANDBOX_NETWORK_DISABLED") != "" ||
		getenv("CODEX_THREAD_ID") != "" || getenv("CODEX_MANAGED_BY_NPM") != "" || getenv("CODEX_MANAGED_BY_BUN") != "":
		return agentInfo{Name: "codex"}
	case getenv("CURSOR_AGENT") != "":
		return agentInfo{Name: "cursor"}
	case getenv("GEMINI_CLI") != "":
		return agentInfo{Name: "gemini-cli"}
	case getenv("OPENCODE") != "":
		return agentInfo{Name: "opencode"}
	}
	if name, version := parseExplicitAgent(getenv("AI_AGENT")); name != "" {
		return agentInfo{Name: name, Version: version}
	}
	if getenv("GERDR_NATIVE_SESSION_ID") != "" {
		return agentInfo{Name: "gerdr-agent"}
	}
	return agentInfo{}
}

// bundleHosts maps macOS bundle ids (from __CFBundleIdentifier or
// XPC_SERVICE_NAME) to host labels. Matched as substrings.
var bundleHosts = []struct{ id, host string }{
	{"io.github.zbysir.gerdr", "gerdr"},
	{"com.todesktop.230313mzl4w4u92", "cursor-ide"},
	{"com.microsoft.vscode", "vscode"},
	{"com.anthropic.claudefordesktop", "claude-desktop"},
	{"com.openai.codex", "codex-app"},
	{"com.exafunction.windsurf", "windsurf"},
	{"com.trae", "trae"},
	{"dev.kiro", "kiro-ide"},
	{"dev.zed", "zed"},
	{"com.jetbrains", "jetbrains"},
	{"com.googlecode.iterm2", "iterm"},
	{"com.apple.terminal", "terminal"},
	{"dev.warp", "warp"},
	{"com.mitchellh.ghostty", "ghostty"},
}

// termProgramHosts maps TERM_PROGRAM to host labels.
var termProgramHosts = map[string]string{
	"vscode":         "vscode",
	"iterm.app":      "iterm",
	"apple_terminal": "terminal",
	"warpterminal":   "warp",
	"ghostty":        "ghostty",
	"wezterm":        "wezterm",
	"zed":            "zed",
	"tmux":           "tmux",
}

// hostFromEnv works out the app the command runs inside from the environment.
func hostFromEnv(getenv func(string) string) string {
	if getenv("GERDR_ENV") != "" {
		return "gerdr"
	}
	// Cursor's terminal also says TERM_PROGRAM=vscode, so it goes first.
	if getenv("CURSOR_TRACE_ID") != "" {
		return "cursor-ide"
	}
	if getenv("CI") != "" || getenv("GITHUB_ACTIONS") != "" || getenv("GITLAB_CI") != "" {
		return "ci"
	}
	for _, key := range []string{"__CFBundleIdentifier", "XPC_SERVICE_NAME"} {
		id := strings.ToLower(getenv(key))
		if id == "" {
			continue
		}
		for _, b := range bundleHosts {
			if strings.Contains(id, b.id) {
				return b.host
			}
		}
	}
	if strings.Contains(getenv("TERMINAL_EMULATOR"), "JetBrains") {
		return "jetbrains"
	}
	return termProgramHosts[strings.ToLower(getenv("TERM_PROGRAM"))]
}

// processAgents maps an executable's base name to an agent.
var processAgents = map[string]string{
	"agy":          "antigravity",
	"antigravity":  "antigravity",
	"claude":       "claude-code",
	"codex":        "codex",
	"cursor-agent": "cursor",
	"gemini":       "gemini-cli",
	"opencode":     "opencode",
	"aider":        "aider",
	"goose":        "goose",
	"qwen":         "qwen-code",
	"codebuddy":    "codebuddy",
	"kiro-cli":     "kiro",
	"amp":          "amp",
	"droid":        "droid",
	"crush":        "crush",
	"copilot":      "copilot",
	"kimi":         "kimi-cli",
}

// scriptAgents maps package paths in a node/bun/python script argument to an agent.
var scriptAgents = []struct{ marker, agent string }{
	{"@anthropic-ai/claude-code", "claude-code"},
	{"@openai/codex", "codex"},
	{"@google/gemini-cli", "gemini-cli"},
	{"opencode-ai", "opencode"},
	{"@qwen-code/", "qwen-code"},
	{"@tencent-ai/codebuddy", "codebuddy"},
	{"@github/copilot", "copilot"},
	{"@sourcegraph/amp", "amp"},
}

// appHosts maps a macOS app bundle in an executable path to a host label.
var appHosts = []struct{ marker, host string }{
	{"/gerdr", "gerdr"},
	{"/cursor.app/", "cursor-ide"},
	{"/visual studio code.app/", "vscode"},
	{"/claude.app/", "claude-desktop"},
	{"/codex.app/", "codex-app"},
	{"/workbuddy.app/", "workbuddy"},
	{"/codebuddy.app/", "codebuddy-ide"},
	{"/trae.app/", "trae"},
	{"/trae cn.app/", "trae"},
	{"/windsurf.app/", "windsurf"},
	{"/kiro.app/", "kiro-ide"},
	{"/zed.app/", "zed"},
	{"/iterm.app/", "iterm"},
	{"/terminal.app/", "terminal"},
	{"/warp.app/", "warp"},
	{"/ghostty.app/", "ghostty"},
}

// exeBase returns the lowercased base name of an executable, without .exe and
// without a platform suffix like codex-aarch64-apple-darwin.
func exeBase(exe string) string {
	base := strings.ToLower(path.Base(strings.ReplaceAll(exe, `\`, "/")))
	base = strings.TrimSuffix(base, ".exe")
	if strings.HasPrefix(base, "codex-") {
		return "codex"
	}
	return base
}

// isScriptRuntime reports whether an executable runs agent scripts.
func isScriptRuntime(base string) bool {
	return base == "node" || base == "bun" || base == "deno" || strings.HasPrefix(base, "python")
}

// agentFromProcesses walks the ancestors nearest first and returns the first
// agent and the first host found.
func agentFromProcesses(ancestors []procInfo) (name, host string) {
	for _, p := range ancestors {
		exe := strings.ToLower(p.Exe)
		base := exeBase(p.Exe)
		if name == "" {
			if a, ok := processAgents[base]; ok {
				name = a
			} else if isScriptRuntime(base) {
				arg := strings.ToLower(p.Arg1)
				for _, s := range scriptAgents {
					if strings.Contains(arg, s.marker) {
						name = s.agent
						break
					}
				}
			}
		}
		if host == "" {
			for _, a := range appHosts {
				if strings.Contains(exe, a.marker) {
					host = a.host
					break
				}
			}
		}
		if name != "" && host != "" {
			break
		}
	}
	return name, host
}

// detectAgent runs the detection. ancestors is only called when the
// environment did not name the agent, since listing processes costs a fork.
func detectAgent(getenv func(string) string, ancestors func() []procInfo) agentInfo {
	info := agentInfo{Host: hostFromEnv(getenv)}
	if name, version := parseExplicitAgent(getenv("CREGHT_AGENT")); name != "" {
		info.Name, info.Version, info.Source = name, version, "explicit"
		return info
	}
	if env := agentFromEnv(getenv); env.Name != "" {
		env.Source = "env"
		if env.Host == "" {
			env.Host = info.Host
		}
		return env
	}
	if ancestors == nil {
		return info
	}
	name, host := agentFromProcesses(ancestors())
	if name != "" {
		info.Name, info.Source = name, "process"
	}
	if info.Host == "" {
		info.Host = host
	}
	return info
}

// newInvocationID returns a random id for one command run.
func newInvocationID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// commandName returns the first argument that is not a flag: the top-level
// command, e.g. "push".
func commandName(args []string) string {
	for _, a := range args {
		if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		return sanitizeAgentLabel(a)
	}
	return ""
}

// standaloneClientInfo builds the client info for the standalone binary.
func standaloneClientInfo(args []string) creght.ClientInfo {
	agent := detectAgent(os.Getenv, listAncestorProcesses)
	label := agent.Name
	if label != "" && agent.Version != "" {
		label += "/" + agent.Version
	}
	return creght.ClientInfo{
		Client:      "cli/" + version,
		Version:     version,
		Agent:       label,
		AgentHost:   agent.Host,
		AgentSource: agent.Source,
		TTY:         isTerminal(os.Stdin),
		Command:     commandName(args),
		Invocation:  newInvocationID(),
	}
}

// setStandaloneClientInfo makes every client this run creates send the
// standalone client info.
func setStandaloneClientInfo(args []string) {
	creght.SetDefaultClientInfo(standaloneClientInfo(args))
}

// embeddedClientInfo builds the client info for an embedded run. It reads
// only the host program's supplied environment, never the process's, and
// does not inspect processes: the host program is the app.
func embeddedClientInfo(args []string, getenv func(string) string) creght.ClientInfo {
	info := creght.ClientInfo{
		Client:     "cli-embedded/" + version,
		Version:    version,
		AgentHost:  "embedded",
		Command:    commandName(args),
		Invocation: newInvocationID(),
	}
	if getenv != nil {
		if name, ver := parseExplicitAgent(getenv("CREGHT_AGENT")); name != "" {
			info.Agent, info.AgentSource = name, "explicit"
			if ver != "" {
				info.Agent += "/" + ver
			}
		}
		if host := sanitizeAgentLabel(getenv("CREGHT_AGENT_HOST")); host != "" {
			info.AgentHost = host
		}
	}
	return info
}
