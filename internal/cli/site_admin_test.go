package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type adminRequest struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
}

// adminServer is an in-memory backend for the site admin commands. It keeps
// the redirect rules so add/remove round-trips can be checked, and records
// every request.
type adminServer struct {
	mu        sync.Mutex
	requests  []adminRequest
	redirects []map[string]any
}

func (s *adminServer) last(t *testing.T, method string, pathSuffix string) adminRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.requests) - 1; i >= 0; i-- {
		r := s.requests[i]
		if r.Method == method && strings.HasSuffix(r.Path, pathSuffix) {
			return r
		}
	}
	t.Fatalf("no %s %s request; got %+v", method, pathSuffix, s.requests)
	return adminRequest{}
}

func (s *adminServer) count(method string, pathSuffix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.requests {
		if r.Method == method && strings.HasSuffix(r.Path, pathSuffix) {
			n++
		}
	}
	return n
}

func startAdminServer(t *testing.T) *adminServer {
	t.Helper()
	useTempConfigDir(t)
	t.Chdir(t.TempDir())
	t.Setenv("CREGHT_NO_AUTO_UPDATE", "1")

	s := &adminServer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		req := adminRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()}
		if r.Body != nil && r.ContentLength != 0 {
			_ = json.NewDecoder(r.Body).Decode(&req.Body)
		}
		s.mu.Lock()
		s.requests = append(s.requests, req)
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		p := r.URL.Path
		switch {
		case p == "/api/p/project/p1/func/run_log":
			write(map[string]any{
				"retention_days": 7,
				"list": []map[string]any{
					{"func_key": "/booking", "method": "create", "source": "prod", "ok": false, "error": "boom\nstack", "duration_ms": 1520.4, "happen_at": "2026-12-04T10:00:00Z", "logs": []map[string]any{{"level": "error", "text": "bad input"}}},
					{"func_key": "/booking", "method": "main", "source": "editor", "ok": true, "duration_ms": 12, "happen_at": "2026-12-04T09:00:00Z"},
				},
			})
		case p == "/api/p/project/p1/site/s1/redirect":
			switch r.Method {
			case http.MethodGet:
				s.mu.Lock()
				rules := append([]map[string]any{}, s.redirects...)
				s.mu.Unlock()
				write(map[string]any{"site_id": "s1", "redirects": rules})
			case http.MethodPut:
				var rules []map[string]any
				for _, v := range req.Body["redirects"].([]any) {
					rules = append(rules, v.(map[string]any))
				}
				s.mu.Lock()
				s.redirects = rules
				s.mu.Unlock()
				write("ok")
			case http.MethodDelete:
				s.mu.Lock()
				s.redirects = nil
				s.mu.Unlock()
				write("ok")
			}
		case p == "/api/u/project/p1/site/s1/visit_stat/overview":
			write(map[string]any{
				"summary": map[string]any{"pv_count": 30, "uv_count": 7, "ip_count": 6},
				"trend":   []map[string]any{{"day": "20261206", "pv_count": 10, "uv_count": 3, "ip_count": 3}, {"day": "20261207", "pv_count": 20, "uv_count": 4, "ip_count": 3}},
				"breakdowns": map[string]any{
					"url":     []map[string]any{{"key": "https://a.test/", "pv_count": 25, "uv_count": 6}, {"key": "https://a.test/x", "pv_count": 5, "uv_count": 1}},
					"country": []map[string]any{{"key": "CN", "pv_count": 30, "uv_count": 7}},
				},
			})
		case p == "/api/p/project/p1/site/s1/visit_stat":
			write([]map[string]any{{"day": "20261207", "pv_count": 20, "uv_count": 4, "ip_count": 3}})
		case p == "/api/u/project/p1/site/s1/event_stat":
			write([]map[string]any{{"key": "signup", "pv_count": 9, "uv_count": 5}})
		case p == "/api/p/project/p1/visit_stat":
			write([]map[string]any{{"site_id": "s1", "name": "Main", "stat": []map[string]any{{"day": "20261206", "pv_count": 10, "uv_count": 3, "ip_count": 2}, {"day": "20261207", "pv_count": 5, "uv_count": 1, "ip_count": 1}}}})
		case p == "/api/p/project/p1/auth/user_list":
			users := []map[string]any{{"id": "u1", "account": "alice", "email": "alice@example.com", "status": "enabled", "created_at": "2026-12-01T00:00:00Z"}}
			if q := r.URL.Query().Get("search_key"); q != "" && !strings.Contains("alice@example.com", q) {
				users = nil
			}
			write(map[string]any{"total": 3, "list": users})
		case p == "/api/p/project/p1/auth/user/u1" && r.Method == http.MethodGet:
			write(map[string]any{"id": "u1", "account": "alice", "email": "alice@example.com", "status": "enabled", "profile": map[string]any{"plan": "pro"}, "created_at": "2026-12-01T00:00:00Z"})
		case p == "/api/p/project/p1/auth/user/u1/reset_password":
			write("ok")
		case p == "/api/p/project/p1/auth/user/u1/unlock_login":
			write(map[string]any{"cleared": 2})
		case p == "/api/p/project/p1" && r.Method == http.MethodPut:
			write("ok")
		case p == "/api/p/project/p1/site/s1" && r.Method == http.MethodPut:
			write("ok")
		default:
			t.Errorf("unexpected request %s %s", r.Method, p)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("CREGHT_API_HOST", server.URL)
	t.Setenv("CREGHT_TOKEN", "tok")
	return s
}

func runCLI(t *testing.T, args ...string) string {
	t.Helper()
	var runErr error
	out := captureStdout(t, func() { runErr = Run(context.Background(), args) })
	if runErr != nil {
		t.Fatalf("creght %s: %v\n%s", strings.Join(args, " "), runErr, out)
	}
	return out
}

func runCLIErr(t *testing.T, args ...string) error {
	t.Helper()
	var runErr error
	captureStdout(t, func() { runErr = Run(context.Background(), args) })
	if runErr == nil {
		t.Fatalf("creght %s: expected an error", strings.Join(args, " "))
	}
	return runErr
}

func TestFuncLogsTableAndQuery(t *testing.T) {
	s := startAdminServer(t)
	out := runCLI(t, "func", "logs", "--site_id=p1/s1", "--key=backend/func/booking.ts", "--only_error", "--limit=2")

	q := s.last(t, http.MethodGet, "/func/run_log").Query
	if q.Get("site_id") != "s1" || q.Get("key") != "booking" || q.Get("only_error") != "true" || q.Get("limit") != "2" {
		t.Fatalf("query = %v", q)
	}
	for _, want := range []string{"TIME", "booking.create", "prod", "error", "1.52s", "boom stack", "12ms", "--before=2026-12-04T09:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}

	out = runCLI(t, "func", "logs", "--site_id=p1/s1", "--console")
	if !strings.Contains(out, "[error] bad input") {
		t.Fatalf("--console output missing console lines:\n%s", out)
	}

	out = runCLI(t, "func", "logs", "--site_id=p1/s1", "--json")
	if !strings.Contains(out, `"retention_days": 7`) {
		t.Fatalf("--json is not the raw response:\n%s", out)
	}

	// func run keeps working next to the new subcommand.
	root := newRootCommand(context.Background(), nil)
	for _, name := range []string{"run", "logs"} {
		if sub, _, err := root.Find([]string{"func", name}); err != nil || sub.Name() != name {
			t.Fatalf("func %s not registered: %v", name, err)
		}
	}
}

func TestRedirectAddReplaceRemove(t *testing.T) {
	s := startAdminServer(t)

	runCLI(t, "redirect", "add", "/old", "/new", "--site_id=p1/s1")
	runCLI(t, "redirect", "add", "--site_id=p1/s1", "/blog/*", "https://news.test/*", "--type", "302")
	out := runCLI(t, "redirect", "add", "/old", "/newer", "--site_id=p1/s1")
	if !strings.Contains(out, "Updated redirect /old -> /newer") {
		t.Fatalf("replacing a rule should say Updated: %q", out)
	}
	put := s.last(t, http.MethodPut, "/redirect").Body["redirects"].([]any)
	if len(put) != 2 {
		t.Fatalf("PUT carried %d rules, want 2: %v", len(put), put)
	}
	first := put[0].(map[string]any)
	if first["from"] != "/old" || first["to"] != "/newer" || first["type"] != float64(301) {
		t.Fatalf("first rule = %v", first)
	}
	if second := put[1].(map[string]any); second["type"] != float64(302) {
		t.Fatalf("second rule = %v", second)
	}

	out = runCLI(t, "redirect", "list", "--site_id=p1/s1")
	if !strings.Contains(out, "/blog/*") || !strings.Contains(out, "302") {
		t.Fatalf("list output:\n%s", out)
	}

	runCLI(t, "redirect", "remove", "/old", "--site_id=p1/s1")
	if got := s.last(t, http.MethodPut, "/redirect").Body["redirects"].([]any); len(got) != 1 {
		t.Fatalf("after remove PUT carried %v", got)
	}
	runCLI(t, "redirect", "remove", "/blog/*", "--site_id=p1/s1")
	if s.count(http.MethodDelete, "/redirect") != 1 {
		t.Fatalf("removing the last rule should DELETE the rule set")
	}
	if err := runCLIErr(t, "redirect", "remove", "/missing", "--site_id=p1/s1"); !strings.Contains(err.Error(), "no redirect from /missing") {
		t.Fatalf("err = %v", err)
	}
}

func TestRedirectValidation(t *testing.T) {
	s := startAdminServer(t)
	cases := map[string][]string{
		"must be a path":     {"old", "/new"},
		"would loop":         {"/a/*", "/a/b/*"},
		"trailing /*":        {"/a*b", "/x"},
		"--type must be 301": {"/a", "/b", "--type=307"},
	}
	for want, args := range cases {
		err := runCLIErr(t, append([]string{"redirect", "add", "--site_id=p1/s1"}, args...)...)
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: err = %v, want %q", args, err, want)
		}
	}
	if n := s.count(http.MethodPut, "/redirect"); n != 0 {
		t.Fatalf("invalid rules must not be saved, got %d PUTs", n)
	}
}

func TestParseStatWindow(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 30, 0, 0, time.Local)
	w, err := parseStatWindow("", "", 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if w.String() != "2026-12-01 to 2026-12-07" {
		t.Fatalf("default window = %s", w)
	}
	rg := w.rangeFor(3)
	if time.Unix(rg.EndAt, 0).Format("2006-01-02 15:04:05") != "2026-12-07 23:59:59" || rg.Limit != 3 {
		t.Fatalf("range = %+v", rg)
	}
	if w, _ = parseStatWindow("2026-11-01", "2026-11-30", 7, now); w.String() != "2026-11-01 to 2026-11-30" {
		t.Fatalf("explicit window = %s", w)
	}
	for _, bad := range [][2]string{{"2026-12-05", "2026-12-01"}, {"12/01", ""}} {
		if _, err := parseStatWindow(bad[0], bad[1], 7, now); err == nil {
			t.Fatalf("%v: expected an error", bad)
		}
	}
}

func TestStatsCommands(t *testing.T) {
	s := startAdminServer(t)

	out := runCLI(t, "stats", "--site_id=p1/s1", "--from=2026-12-01", "--to=2026-12-07", "--limit=1")
	q := s.last(t, http.MethodGet, "/visit_stat/overview").Query
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local).Unix()
	if q.Get("start_at") != itoa(start) || q.Get("limit") != "1" {
		t.Fatalf("overview query = %v", q)
	}
	for _, want := range []string{"Page views 30   Visitors 7", "2026-12-07", "Top pages", "https://a.test/", "Countries"} {
		if !strings.Contains(out, want) {
			t.Fatalf("overview missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "https://a.test/x") {
		t.Fatalf("--limit=1 should cut breakdowns:\n%s", out)
	}

	out = runCLI(t, "stats", "visits", "--site_id=p1/s1")
	if !strings.Contains(out, "2026-12-07  20") {
		t.Fatalf("visits output:\n%s", out)
	}
	if s.last(t, http.MethodGet, "/site/s1/visit_stat").Query.Get("limit") != "" {
		t.Fatalf("visit_stat takes no limit")
	}

	out = runCLI(t, "stats", "events", "--site_id=p1/s1", "--days=30")
	if !strings.Contains(out, "signup") || s.last(t, http.MethodGet, "/event_stat").Query.Get("limit") != "50" {
		t.Fatalf("events output:\n%s", out)
	}

	out = runCLI(t, "stats", "project", "--project_id=p1")
	if !strings.Contains(out, "p1/s1") || !strings.Contains(out, "15") {
		t.Fatalf("project output:\n%s", out)
	}

	out = runCLI(t, "stats", "events", "--site_id=p1/s1", "--json")
	if !strings.Contains(out, `"key": "signup"`) {
		t.Fatalf("events --json:\n%s", out)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestAuthUsersCommands(t *testing.T) {
	s := startAdminServer(t)

	out := runCLI(t, "auth", "users", "list", "--site_id=p1/s1", "--search=ali", "--limit=1")
	if q := s.last(t, http.MethodGet, "/auth/user_list").Query; q.Get("search_key") != "ali" || q.Get("limit") != "1" {
		t.Fatalf("list query = %v", q)
	}
	if !strings.Contains(out, "alice@example.com") || !strings.Contains(out, "next page: --offset=1") {
		t.Fatalf("list output:\n%s", out)
	}

	out = runCLI(t, "auth", "users", "get", "alice@example.com", "--project_id=p1")
	if !strings.Contains(out, "u1") || !strings.Contains(out, `"plan":"pro"`) {
		t.Fatalf("get output:\n%s", out)
	}

	// A supplied password is sent but never echoed.
	passwordStdin = strings.NewReader("s3cret-pass\n")
	t.Cleanup(func() { passwordStdin = os.Stdin })
	out = runCLI(t, "auth", "users", "reset-password", "u1", "--project_id=p1", "--password-stdin")
	if got := s.last(t, http.MethodPost, "/reset_password").Body["password"]; got != "s3cret-pass" {
		t.Fatalf("password sent = %v", got)
	}
	if strings.Contains(out, "s3cret-pass") {
		t.Fatalf("a supplied password must not be echoed: %q", out)
	}

	// Without one, a generated password is set and printed once.
	out = runCLI(t, "auth", "users", "reset-password", "u1", "--project_id=p1")
	sent, _ := s.last(t, http.MethodPost, "/reset_password").Body["password"].(string)
	if len(sent) != 16 || strings.Count(out, sent) != 1 {
		t.Fatalf("generated password %q not printed exactly once:\n%s", sent, out)
	}

	out = runCLI(t, "auth", "users", "unlock", "u1", "--project_id=p1")
	if !strings.Contains(out, "Cleared 2 login lock(s)") {
		t.Fatalf("unlock output: %q", out)
	}

	if err := runCLIErr(t, "auth", "users", "get", "bob@example.com", "--project_id=p1"); !strings.Contains(err.Error(), "no site user") {
		t.Fatalf("err = %v", err)
	}
}

func TestRenameCommandsSendOnlyName(t *testing.T) {
	s := startAdminServer(t)

	out := runCLI(t, "project", "rename", "New Name", "--project_id=p1")
	body := s.last(t, http.MethodPut, "/api/p/project/p1").Body
	if len(body) != 1 || body["name"] != "New Name" {
		t.Fatalf("project rename body = %v", body)
	}
	if !strings.Contains(out, `Renamed project p1 to "New Name"`) {
		t.Fatalf("output: %q", out)
	}

	runCLI(t, "site", "rename", "--site_id=p1/s1", "Landing")
	body = s.last(t, http.MethodPut, "/api/p/project/p1/site/s1").Body
	if len(body) != 1 || body["name"] != "Landing" {
		t.Fatalf("site rename body = %v", body)
	}

	// project list still works alongside the new subcommand.
	root := newRootCommand(context.Background(), nil)
	for _, name := range []string{"list", "create", "rename"} {
		if sub, _, err := root.Find([]string{"project", name}); err != nil || sub.Name() != name {
			t.Fatalf("project %s not registered: %v", name, err)
		}
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := invocationFor(context.Background()).flags("t")
	typ := fs.Int("type", 0, "")
	pos, err := parseInterspersed(fs, []string{"/a", "--type", "302", "/b", "--", "--c"})
	if err != nil {
		t.Fatal(err)
	}
	if *typ != 302 || strings.Join(pos, " ") != "/a /b --c" {
		t.Fatalf("type=%d pos=%v", *typ, pos)
	}
}
