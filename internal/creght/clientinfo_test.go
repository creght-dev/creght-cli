package creght

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientSendsClientInfoHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	SetDefaultClientInfo(ClientInfo{Client: "cli/1.2.3", Version: "1.2.3", Agent: "codex", AgentHost: "vscode", AgentSource: "env", Command: "push", Invocation: "abc"})
	defer SetDefaultClientInfo(ClientInfo{})
	c := NewClient(srv.URL, "tok")
	var out map[string]any
	if err := c.do(context.Background(), http.MethodGet, "/x", nil, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Get("User-Agent"), "creght-cli/1.2.3 (") {
		t.Fatalf("User-Agent = %q", got.Get("User-Agent"))
	}
	for k, v := range map[string]string{
		"X-Creght-Client": "cli/1.2.3", "X-Creght-Agent": "codex", "X-Creght-Agent-Host": "vscode",
		"X-Creght-Agent-Source": "env", "X-Creght-Command": "push", "X-Creght-Invocation": "abc", "X-Creght-Tty": "0",
	} {
		if got.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
}

func TestClientWithoutInfoSendsNoAgentHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "")
	var out map[string]any
	if err := c.do(context.Background(), http.MethodGet, "/x", nil, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Creght-Client") != "" || got.Get("X-Creght-Tty") != "" {
		t.Fatalf("library client sent CLI headers: %v", got)
	}
}
