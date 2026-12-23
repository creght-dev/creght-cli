package cli

import (
	"testing"
)

// envOf returns a getenv backed by a map.
func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectAgent(t *testing.T) {
	noProcs := func() []procInfo { return nil }
	cases := []struct {
		name  string
		env   map[string]string
		procs []procInfo
		want  agentInfo
	}{
		{"explicit wins", map[string]string{"CREGHT_AGENT": "WorkBuddy/1.2.0", "CLAUDECODE": "1"}, nil,
			agentInfo{Name: "workbuddy", Version: "1.2.0", Source: "explicit"}},
		{"explicit garbage ignored", map[string]string{"CREGHT_AGENT": "a b; rm", "CLAUDECODE": "1"}, nil,
			agentInfo{Name: "claude-code", Source: "env"}},
		{"claude code in desktop", map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_ENTRYPOINT": "claude-desktop"}, nil,
			agentInfo{Name: "claude-code", Host: "claude-desktop", Source: "env"}},
		{"claude code in iterm", map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_ENTRYPOINT": "cli", "TERM_PROGRAM": "iTerm.app"}, nil,
			agentInfo{Name: "claude-code", Host: "iterm", Source: "env"}},
		{"codex sandbox", map[string]string{"CODEX_SANDBOX": "seatbelt"}, nil,
			agentInfo{Name: "codex", Source: "env"}},
		{"cursor terminal is not vscode", map[string]string{"TERM_PROGRAM": "vscode", "CURSOR_TRACE_ID": "x"}, nil,
			agentInfo{Host: "cursor-ide"}},
		{"gerdr strips env, agent unknown", map[string]string{"GERDR_ENV": "1", "XPC_SERVICE_NAME": "io.github.zbysir.gerdr"},
			[]procInfo{{Exe: "/Users/me/Library/Application Support/Gerdr Shell/backend/gerdr"}},
			agentInfo{Host: "gerdr"}},
		{"native claude binary in process tree", map[string]string{"TERM_PROGRAM": "Apple_Terminal"},
			[]procInfo{{Exe: "/bin/zsh"}, {Exe: "/Users/me/.local/bin/claude"}, {Exe: "-zsh"}},
			agentInfo{Name: "claude-code", Host: "terminal", Source: "process"}},
		{"gemini via node", map[string]string{},
			[]procInfo{{Exe: "/bin/bash"}, {Exe: "/opt/homebrew/bin/node", Arg1: "/opt/homebrew/lib/node_modules/@google/gemini-cli/dist/index.js"}},
			agentInfo{Name: "gemini-cli", Source: "process"}},
		{"codex platform binary inside vscode", map[string]string{},
			[]procInfo{{Exe: "codex-aarch64-apple-darwin"}, {Exe: "/Applications/Visual Studio Code.app/Contents/MacOS/Electron"}},
			agentInfo{Name: "codex", Host: "vscode", Source: "process"}},
		{"nothing", map[string]string{}, nil, agentInfo{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			procs := noProcs
			if c.procs != nil {
				procs = func() []procInfo { return c.procs }
			}
			got := detectAgent(envOf(c.env), procs)
			if got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestDetectAgentSkipsProcessesWhenEnvKnows(t *testing.T) {
	called := false
	detectAgent(envOf(map[string]string{"CLAUDECODE": "1"}), func() []procInfo { called = true; return nil })
	if called {
		t.Fatal("listed processes although the environment named the agent")
	}
}

func TestAncestorsFromPS(t *testing.T) {
	out := []byte(`    1     0 /sbin/launchd
  100     1 /Users/me/Library/Application Support/Gerdr Shell/backend/gerdr
  200   100 /bin/zsh
  300   200 creght
  999     1 /usr/bin/unrelated
`)
	list, pids := ancestorsFromPS(out, 200)
	if len(list) != 2 || pids[0] != 200 || pids[1] != 100 {
		t.Fatalf("unexpected walk: %+v %v", list, pids)
	}
	if list[1].Exe != "/Users/me/Library/Application Support/Gerdr Shell/backend/gerdr" {
		t.Fatalf("path with spaces split: %q", list[1].Exe)
	}
}

func TestScriptArgsFromPS(t *testing.T) {
	got := scriptArgsFromPS([]byte("  42 node --no-warnings /x/@openai/codex/bin/codex.js exec\n"))
	if got[42] != "/x/@openai/codex/bin/codex.js" {
		t.Fatalf("got %q", got[42])
	}
}

func TestCommandName(t *testing.T) {
	if got := commandName([]string{"--dir=.", "push", "--force"}); got != "push" {
		t.Fatalf("got %q", got)
	}
	if got := commandName(nil); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestEmbeddedClientInfoUsesOnlyHostEnv(t *testing.T) {
	t.Setenv("CREGHT_AGENT", "should-not-leak")
	info := embeddedClientInfo([]string{"push"}, envOf(map[string]string{"CREGHT_AGENT": "workbuddy"}))
	if info.Agent != "workbuddy" || info.AgentHost != "embedded" || info.Command != "push" || info.Invocation == "" {
		t.Fatalf("unexpected info: %+v", info)
	}
	info = embeddedClientInfo([]string{"pull"}, nil)
	if info.Agent != "" {
		t.Fatalf("read the process env: %+v", info)
	}
}
