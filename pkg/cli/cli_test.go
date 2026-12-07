package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/pkg/cli"
)

type memoryFS struct {
	mu    sync.RWMutex
	files fstest.MapFS
}

func (m *memoryFS) ReadFile(name string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.files.ReadFile(name)
}

func (m *memoryFS) ReadDir(name string) ([]fs.DirEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.files.ReadDir(name)
}

func (m *memoryFS) Stat(name string) (fs.FileInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.files.Stat(name)
}

func (m *memoryFS) MkdirAll(name string, perm fs.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mkdirAll(name, perm)
}

func (m *memoryFS) mkdirAll(name string, perm fs.FileMode) error {
	if name == "." {
		return nil
	}
	if entry := m.files[name]; entry != nil {
		if !entry.Mode.IsDir() {
			return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrExist}
		}
		return nil
	}
	if err := m.mkdirAll(path.Dir(name), perm); err != nil {
		return err
	}
	m.files[name] = &fstest.MapFile{Mode: perm | fs.ModeDir}
	return nil
}

func (m *memoryFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if info, err := m.files.Stat(path.Dir(name)); err != nil {
		return err
	} else if !info.IsDir() {
		return &fs.PathError{Op: "write", Path: name, Err: fs.ErrInvalid}
	}
	m.files[name] = &fstest.MapFile{Data: bytes.Clone(data), Mode: perm}
	return nil
}

func (m *memoryFS) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.files.Stat(name); err != nil {
		return err
	}
	if entries, err := m.files.ReadDir(name); err == nil && len(entries) != 0 {
		return &fs.PathError{Op: "remove", Path: name, Err: fs.ErrInvalid}
	}
	delete(m.files, name)
	return nil
}

const (
	siteFile = "/page/index.tsx"
	sitePath = "/api/u/project/project/site/site"
)

type fakeSite struct {
	token      string
	body       string
	mu         sync.Mutex
	publishes  int
	beforeRead func(context.Context) error
}

func (s *fakeSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if auth := r.Header.Get("Authorization"); auth != "Bearer "+s.token {
		http.Error(w, `{"message":"unexpected token"}`, http.StatusUnauthorized)
		return
	}
	if r.URL.Path == sitePath+"/file_list" && s.beforeRead != nil {
		if err := s.beforeRead(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET " + sitePath + "/file_list":
		body := s.body
		if r.URL.Query().Get("version") == "1" {
			body = "published version\n"
		}
		_ = json.NewEncoder(w).Encode(creght.FileListResponse{List: []creght.File{
			{ID: "file1", Path: siteFile, Body: body},
		}})
	case "POST " + sitePath + "/site_action":
		var req struct {
			Changes []creght.SiteActionChange
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil ||
			len(req.Changes) != 1 || req.Changes[0].File.ID != "file1" ||
			req.Changes[0].Action != "file_update" || req.Changes[0].File.Body == nil {
			http.Error(w, "expected one update of file1", http.StatusBadRequest)
			return
		}
		s.body = *req.Changes[0].File.Body
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"total":1,"success":1}}`)
	case "GET /api/u/system/info":
		_, _ = fmt.Fprint(w, `{"self_api_host":"https://cluster.example"}`)
	case "GET " + sitePath + "/publish/state":
		_, _ = fmt.Fprint(w, `{"versions":[{"id":71,"version_no":1}]}`)
	case "POST " + sitePath + "/publish/version":
		var req struct {
			CreateOnly bool `json:"create_only"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid publish request", http.StatusBadRequest)
			return
		}
		if !req.CreateOnly {
			s.publishes++
		}
		_, _ = fmt.Fprint(w, `{"version_id":71,"version_no":1,"changed":true}`)
	default:
		http.NotFound(w, r)
	}
}

func (s *fakeSite) getBody() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body
}

func (s *fakeSite) publishCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishes
}

func (s *fakeSite) edit(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.body = body
}

func run(t *testing.T, opts cli.Options, want int, args ...string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts.Stdout, opts.Stderr = &stdout, &stderr
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if code := cli.Run(ctx, args, opts); code != want {
		t.Fatalf("creght %v returned %d, want %d\nstdout: %s\nstderr: %s", args, code, want, &stdout, &stderr)
	}
	return stdout.String(), stderr.String()
}

func contains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("output %q does not contain %q", got, want)
	}
}

func TestEmbeddedWorkspace(t *testing.T) {
	t.Setenv("CREGHT_API_HOST", "https://wrong.example")
	t.Setenv("CREGHT_WEB_HOST", "https://wrong-editor.example")
	t.Setenv("CREGHT_TOKEN", "wrong-token")
	t.Setenv("CREGHT_TOKEN_COMMAND", "nonexistent-credential-helper")

	remote := &fakeSite{token: "conversation-token", body: "base\n"}
	server := httptest.NewServer(remote)
	defer server.Close()
	mem := &memoryFS{files: fstest.MapFS{
		"sites/mine/.creghtignore": {Data: []byte("AGENTS.md\n")},
	}}
	opts := cli.Options{
		APIHost: server.URL, Token: remote.token, Dir: "sites", FS: mem,
		Getenv: func(name string) string {
			if name == "CREGHT_WEB_HOST" {
				return "https://editor.example"
			}
			return ""
		},
	}
	out, _ := run(t, opts, 0, "pull", "--site_id=project/site", "--dir", "mine")
	contains(t, out, "https://editor.example/teditor/")
	const file = "sites/mine" + siteFile
	body, err := mem.ReadFile(file)
	if err != nil || string(body) != "base\n" {
		t.Fatalf("pulled file = %q, %v", body, err)
	}
	if err := mem.WriteFile(file, []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts.Dir = "/sites/mine/page"
	out, stderr := run(t, opts, 0, "status", "--json")
	if !json.Valid([]byte(out)) || stderr != "" {
		t.Fatalf("status streams: %q, %q", out, stderr)
	}
	contains(t, out, "local-change")
	out, _ = run(t, opts, 0, "diff", "index.tsx")
	contains(t, out, "+local")
	out, _ = run(t, opts, 0, "cat", "index.tsx", "--ref=local")
	if out != "local\n" {
		t.Fatalf("cat output = %q", out)
	}

	remote.edit("remote\n")
	out, _ = run(t, opts, 0, "diff", "--json")
	contains(t, out, "base_to_local_diff")
	contains(t, out, "base_to_remote_diff")
	out, stderr = run(t, opts, 1, "pull")
	contains(t, out, "wrote conflict markers")
	contains(t, stderr, "conflicted file")
	out, _ = run(t, opts, 0, "resolve", "--list")
	contains(t, out, siteFile)
	run(t, opts, 0, "resolve", "index.tsx", "--ours")
	out, _ = run(t, opts, 0, "push")
	contains(t, out, "https://site.preview.cluster.example/")
	if got := remote.getBody(); got != "local\n" {
		t.Fatalf("pushed body = %q", got)
	}

	out, _ = run(t, opts, 0, "preview", "--json")
	contains(t, out, "https://site.preview.cluster.example/")
	contains(t, out, "https://editor.example/")
	run(t, opts, 0, "version", "list", "--json")
	run(t, opts, 0, "version", "create", "--note=Preview checkpoint")
	out, _ = run(t, opts, 0, "version", "cat", "1", siteFile)
	contains(t, out, "published version")
	out, _ = run(t, opts, 0, "version", "diff", "1")
	contains(t, out, "changed  "+siteFile)
	out, _ = run(t, opts, 0, "version", "rollback", "1", "--dry_run")
	contains(t, out, "revert   "+siteFile)
	if body := remote.getBody(); body != "local\n" {
		t.Fatalf("dry run changed the remote workspace: %q", body)
	}
	run(t, opts, 0, "pull", "--version_no=1", "--site_id=project/site", "--dir=/snapshot")
	body, err = mem.ReadFile("snapshot" + siteFile)
	if err != nil || string(body) != "published version\n" {
		t.Fatalf("snapshot file = %q, %v", body, err)
	}

	otherHost := opts
	otherHost.APIHost = "https://wrong.example"
	_, stderr = run(t, otherHost, 1, "push")
	contains(t, stderr, "workspace API host differs")
	_, stderr = run(t, opts, 1, "pull", "--dir=../../../../outside", "--site_id=project/site")
	contains(t, stderr, "inside the filesystem root")
	for _, args := range [][]string{
		{"login"}, {"logout"}, {"config", "set", "api_host=https://wrong.example"},
		{"update", "--auto"}, {"preview", "--open"}, {"project", "create", "--name=x"},
		{"version", "rollback", "1"}, {"publish", "--site_id=project/site"},
		{"version", "publish", "1"}, {"upload", "file"},
	} {
		out, stderr = run(t, opts, 1, args...)
		if out != "" {
			t.Fatalf("%v unexpectedly wrote stdout: %s", args, out)
		}
		contains(t, stderr, "云端不支持")
	}
	if n := remote.publishCount(); n != 0 {
		t.Fatalf("unexpected publish requests: %d", n)
	}
	opts.AllowPublish = true
	run(t, opts, 0, "publish", "--site_id=project/site")
	run(t, opts, 0, "version", "publish", "1")
	if n := remote.publishCount(); n != 2 {
		t.Fatalf("publish requests = %d, want 2", n)
	}
}

func TestConcurrentEmbeddedInvocations(t *testing.T) {
	var started atomic.Int32
	bothStarted := make(chan struct{})
	sites := make(map[string]*fakeSite)
	for _, token := range []string{"alice", "bob"} {
		var firstRead atomic.Bool
		sites[token] = &fakeSite{token: token, body: token + " original\n", beforeRead: func(ctx context.Context) error {
			if firstRead.Swap(true) {
				return nil
			}
			if started.Add(1) == 2 {
				close(bothStarted)
			}
			select {
			case <-bothStarted:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := sites[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if site == nil {
			http.Error(w, "unknown tenant", http.StatusUnauthorized)
			return
		}
		site.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	for tenant, remote := range sites {
		t.Run(tenant, func(t *testing.T) {
			t.Parallel()
			const file = "site" + siteFile
			mem := &memoryFS{files: fstest.MapFS{"site/.creghtignore": {Data: []byte("AGENTS.md\n")}}}
			opts := cli.Options{APIHost: server.URL, Token: tenant, FS: mem, Dir: "site"}
			run(t, opts, 0, "pull", "--site_id=project/site")
			body, err := mem.ReadFile(file)
			if err != nil || string(body) != tenant+" original\n" {
				t.Fatalf("pulled file = %q, %v", body, err)
			}
			want := tenant + " edit\n"
			if err := mem.WriteFile(file, []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			run(t, opts, 0, "push", "page/index.tsx")
			if got := remote.getBody(); got != want {
				t.Fatalf("pushed body = %q, want %q", got, want)
			}
		})
	}
}

func TestEmbeddedDiskRoot(t *testing.T) {
	remote := &fakeSite{token: "token", body: "on disk\n"}
	server := httptest.NewServer(remote)
	defer server.Close()
	root, outside := t.TempDir(), t.TempDir()
	opts := cli.Options{APIHost: server.URL, Token: remote.token, Dir: root}
	run(t, opts, 0, "pull", "--dir=site", "--site_id=project/site")
	body, err := os.ReadFile(filepath.Join(root, "site", "page", "index.tsx"))
	if err != nil || string(body) != "on disk\n" {
		t.Fatalf("disk file = %q, %v", body, err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	run(t, opts, 1, "pull", "--dir=outside", "--site_id=project/site", "--force")
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside directory was touched: %v, %v", entries, err)
	}
}
