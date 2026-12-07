package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeSiteAdmin is an in-memory backend for the domain and env endpoints of
// site p1/s1. It records every write so tests can check what was sent.
type fakeSiteAdmin struct {
	mu        sync.Mutex
	domains   []map[string]any
	env       []map[string]any
	validate  string // "ok" or "error"
	writes    []string
	lastBody  map[string]any
	certAsked []float64
}

func newFakeSiteAdmin(t *testing.T) (*fakeSiteAdmin, *httptest.Server) {
	t.Helper()
	f := &fakeSiteAdmin{validate: "error"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var body map[string]any
		if r.Body != nil {
			bs, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(bs, &body)
		}
		if r.Method != http.MethodGet {
			f.writes = append(f.writes, r.Method+" "+r.URL.Path)
			f.lastBody = body
		}
		site := "/api/u/project/p1/site/s1"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == site:
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "s1", "free_domain": "s1.site.example.net"})
		case r.Method == http.MethodGet && r.URL.Path == site+"/domain_list":
			_ = json.NewEncoder(w).Encode(f.domains)
		case r.Method == http.MethodPost && r.URL.Path == site+"/domain":
			f.domains = append(f.domains, map[string]any{
				"id": float64(len(f.domains) + 10), "domain": body["domain"], "is_primary": body["is_primary"],
				"is_enable": 1, "ssl_config": map[string]any{},
			})
			_, _ = w.Write([]byte(`"ok"`))
		case r.Method == http.MethodPost && r.URL.Path == site+"/domain_validate":
			if f.validate == "ok" {
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			} else {
				_, _ = w.Write([]byte(`{"status":"error","error_msg":"no CNAME record"}`))
			}
		case r.Method == http.MethodPost && r.URL.Path == site+"/domain_ssl":
			f.certAsked = append(f.certAsked, body["id"].(float64))
			_, _ = w.Write([]byte(`"ok"`))
		case r.Method == http.MethodPut && r.URL.Path == site+"/domain",
			r.Method == http.MethodDelete && r.URL.Path == site+"/domain":
			_, _ = w.Write([]byte(`"ok"`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/u/project/p1/env":
			_ = json.NewEncoder(w).Encode(map[string]any{"total": len(f.env), "list": f.env})
		case r.URL.Path == "/api/u/project/p1/env" || strings.HasPrefix(r.URL.Path, "/api/u/project/p1/env/"):
			_, _ = w.Write([]byte(`"ok"`))
		default:
			http.Error(w, `{"message":"unexpected `+r.Method+" "+r.URL.Path+`"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return f, server
}

func runAgainst(t *testing.T, server *httptest.Server, args ...string) (string, error) {
	t.Helper()
	var err error
	out := captureStdout(t, func() {
		err = Run(context.Background(), args)
	})
	return out, err
}

func setupAdminTest(t *testing.T) (*fakeSiteAdmin, *httptest.Server) {
	useTempConfigDir(t)
	t.Chdir(t.TempDir())
	t.Setenv("CREGHT_NO_AUTO_UPDATE", "1")
	f, server := newFakeSiteAdmin(t)
	t.Setenv("CREGHT_API_HOST", server.URL)
	t.Setenv("CREGHT_TOKEN", "tok")
	origTerminal, origStdin := stdinIsTerminal, envStdin
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminal, envStdin = origTerminal, origStdin })
	return f, server
}

func TestDomainListNeverPrintsKeyMaterial(t *testing.T) {
	f, server := setupAdminTest(t)
	f.domains = []map[string]any{{
		"id": 1, "domain": "www.example.com", "is_primary": 1, "is_enable": 1, "is_validate": 1,
		"ssl_config": map[string]any{
			"enable_type": "user",
			"user_cert":   map[string]any{"cert": "CERT-PEM", "key": "PRIVATE-KEY-PEM", "expired_at": "2099-01-01T00:00:00Z"},
		},
	}}
	for _, args := range [][]string{
		{"domain", "list", "--site_id=p1/s1"},
		{"domain", "list", "--site_id=p1/s1", "--json"},
	} {
		out, err := runAgainst(t, server, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.Contains(out, "PRIVATE-KEY-PEM") || strings.Contains(out, "CERT-PEM") {
			t.Fatalf("%v leaked certificate material:\n%s", args, out)
		}
		if !strings.Contains(out, "www.example.com") || !strings.Contains(out, "2099-01-01") {
			t.Fatalf("%v output missing domain or expiry:\n%s", args, out)
		}
	}
}

func TestDomainAddWaitsForDNS(t *testing.T) {
	f, server := setupAdminTest(t)
	out, err := runAgainst(t, server, "domain", "add", "https://WWW.Example.com/", "--site_id=p1/s1")
	if err != nil {
		t.Fatal(err)
	}
	if f.domains[0]["domain"] != "www.example.com" || f.domains[0]["is_primary"] != float64(2) {
		t.Fatalf("bound %+v, want www.example.com as non-primary (2)", f.domains[0])
	}
	if !strings.Contains(out, "www.example.com  CNAME  s1.site.example.net") {
		t.Fatalf("output does not give the CNAME record:\n%s", out)
	}
	if len(f.certAsked) != 0 {
		t.Fatalf("requested a certificate before DNS was ready")
	}
}

func TestDomainAddWithReadyDNSGetsCertificate(t *testing.T) {
	f, server := setupAdminTest(t)
	f.validate = "ok"
	out, err := runAgainst(t, server, "domain", "add", "www.example.com", "--primary", "--site_id=p1/s1")
	if err != nil {
		t.Fatal(err)
	}
	if f.domains[0]["is_primary"] != float64(1) {
		t.Fatalf("--primary sent is_primary %v, want 1", f.domains[0]["is_primary"])
	}
	if len(f.certAsked) != 1 || f.certAsked[0] != 10 {
		t.Fatalf("certificate requests %v, want one for domain id 10", f.certAsked)
	}
	if !strings.Contains(out, "certificate issued") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestDomainRemoveNeedsYesOutsideATerminal(t *testing.T) {
	f, server := setupAdminTest(t)
	f.domains = []map[string]any{{"id": 1, "domain": "old.example.com", "is_enable": 1}}
	if _, err := runAgainst(t, server, "domain", "remove", "old.example.com", "--site_id=p1/s1"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("remove without --yes: err %v, want a request for --yes", err)
	}
	if len(f.writes) != 0 {
		t.Fatalf("writes without confirmation: %v", f.writes)
	}
	if _, err := runAgainst(t, server, "domain", "remove", "old.example.com", "--yes", "--site_id=p1/s1"); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 1 || f.writes[0] != "DELETE /api/u/project/p1/site/s1/domain" || f.lastBody["domain"] != "old.example.com" {
		t.Fatalf("writes %v body %v", f.writes, f.lastBody)
	}
}

func TestDomainStatusUnknownDomain(t *testing.T) {
	f, server := setupAdminTest(t)
	if _, err := runAgainst(t, server, "domain", "status", "nope.example.com", "--site_id=p1/s1"); err == nil {
		t.Fatal("status of an unbound domain succeeded")
	}
	if len(f.writes) != 0 {
		t.Fatalf("status of an unbound domain wrote: %v", f.writes)
	}
}

func TestEnvSetNewSecretFromStdin(t *testing.T) {
	f, server := setupAdminTest(t)
	envStdin = strings.NewReader("s3cret\n")

	out, err := runAgainst(t, server, "env", "set", "API_KEY", "--site_id=p1/s1")
	if err != nil {
		t.Fatal(err)
	}
	if f.writes[0] != "POST /api/u/project/p1/env" {
		t.Fatalf("writes %v", f.writes)
	}
	if f.lastBody["key"] != "API_KEY" || f.lastBody["value"] != "s3cret" || f.lastBody["type"] != "secret" {
		t.Fatalf("body %v, want secret API_KEY=s3cret without the trailing newline", f.lastBody)
	}
	if strings.Contains(out, "s3cret") {
		t.Fatalf("value echoed:\n%s", out)
	}
}

func TestEnvSetExistingKeepsTypeAndDescription(t *testing.T) {
	f, server := setupAdminTest(t)
	f.env = []map[string]any{{"key": "API_KEY", "type": "secret", "desc": "keep me", "has_value": true}}

	if _, err := runAgainst(t, server, "env", "set", "API_KEY", "--body", "v2", "--site_id=p1/s1"); err != nil {
		t.Fatal(err)
	}
	if f.writes[0] != "PUT /api/u/project/p1/env/API_KEY" {
		t.Fatalf("writes %v, want a PUT so the description survives", f.writes)
	}
	if len(f.lastBody) != 1 || f.lastBody["value"] != "v2" {
		t.Fatalf("body %v, want only the value", f.lastBody)
	}

	if _, err := runAgainst(t, server, "env", "set", "API_KEY", "--body=v3", "--type=variable", "--site_id=p1/s1"); err != nil {
		t.Fatal(err)
	}
	if f.lastBody["type"] != "variable" || f.lastBody["value"] != "v3" {
		t.Fatalf("body %v, want type and value", f.lastBody)
	}
}

func TestEnvSetRefusesNameEqualsValue(t *testing.T) {
	f, server := setupAdminTest(t)
	if _, err := runAgainst(t, server, "env", "set", "API_KEY=oops", "--site_id=p1/s1"); err == nil {
		t.Fatal("NAME=VALUE accepted")
	}
	if len(f.writes) != 0 {
		t.Fatalf("writes %v", f.writes)
	}
}

func TestEnvSetFromDotenvFile(t *testing.T) {
	f, server := setupAdminTest(t)
	path := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(path, []byte("A=1\nB=\"two words\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgainst(t, server, "env", "set", "-f", path, "--site_id=p1/s1"); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 2 || f.lastBody["key"] != "B" || f.lastBody["value"] != "two words" {
		t.Fatalf("writes %v last body %v", f.writes, f.lastBody)
	}
}

func TestEnvUnsetMissingKey(t *testing.T) {
	f, server := setupAdminTest(t)
	if _, err := runAgainst(t, server, "env", "unset", "NOPE", "--site_id=p1/s1"); err == nil {
		t.Fatal("unset of a missing key succeeded")
	}
	if len(f.writes) != 0 {
		t.Fatalf("writes %v", f.writes)
	}
}

func TestEnvListMasksSecrets(t *testing.T) {
	f, server := setupAdminTest(t)
	f.env = []map[string]any{
		{"key": "API_KEY", "type": "secret", "has_value": true},
		{"key": "SITE_NAME", "type": "variable", "value": "Hello", "has_value": true},
	}
	out, err := runAgainst(t, server, "env", "list", "--site_id=p1/s1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "******") || !strings.Contains(out, "Hello") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestParseDotenv(t *testing.T) {
	in := `# comment

export A=1
B = "x\ny"
C='literal $HOME'
D=plain # trailing comment
A=override
`
	got, err := parseDotenv(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []dotenvEntry{{"A", "override"}, {"B", "x\ny"}, {"C", "literal $HOME"}, {"D", "plain"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, err := parseDotenv(strings.NewReader("1BAD=x\n")); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestNormalizeDomain(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM":                    "example.com",
		"https://www.example.com/path?x": "www.example.com",
		"www.example.com.":               "www.example.com",
	} {
		got, err := normalizeDomain(in)
		if err != nil || got != want {
			t.Fatalf("normalizeDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "localhost", "a b.com", "user@x.com"} {
		if _, err := normalizeDomain(bad); err == nil {
			t.Fatalf("normalizeDomain(%q) accepted", bad)
		}
	}
}
