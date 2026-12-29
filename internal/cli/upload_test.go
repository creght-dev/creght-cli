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
	"testing"
)

// --private must never touch the public asset endpoints: a mix-up would publish the file.
func TestUploadPrivate(t *testing.T) {
	for _, existed := range []bool{false, true} {
		var calls []string
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, r.Method+" "+r.URL.Path)
			body, _ := io.ReadAll(r.Body)
			switch r.URL.Path {
			case "/api/u/project/p1/site/s1/private_file/pre_upload":
				var req map[string]any
				_ = json.Unmarshal(body, &req)
				if req["file_name"] != "a.pdf" || req["mimetype"] != "application/pdf" || req["size"] != float64(3) || req["hash"] == "" {
					t.Errorf("pre_upload body = %s", body)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "file1", "existed": existed, "presigned_url": server.URL + "/bucket/a.pdf"})
			case "/bucket/a.pdf":
				if string(body) != "pdf" || r.Header.Get("Content-Type") != "application/pdf" || r.Header.Get("Authorization") != "" {
					t.Errorf("PUT = %q %v", body, r.Header)
				}
			case "/api/u/project/p1/site/s1/private_file/ack":
				if strings.TrimSpace(string(body)) != `{"id":"file1"}` {
					t.Errorf("ack body = %s", body)
				}
				_, _ = w.Write([]byte(`{"ok":true}`))
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
		}))
		t.Setenv("HOME", t.TempDir())
		t.Setenv("CREGHT_API_HOST", server.URL)
		t.Setenv("CREGHT_TOKEN", "test-token")
		file := filepath.Join(t.TempDir(), "a.pdf")
		if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := runUpload(context.Background(), []string{"--site_id=p1/s1", "--file=" + file, "--private"})
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := 3
		if existed {
			want = 1
		}
		if len(calls) != want {
			t.Fatalf("existed=%v calls = %v", existed, calls)
		}
	}
	if err := runUpload(context.Background(), []string{"--site_id=p1/s1", "--file=x", "--private", "--cache-control=public"}); err == nil {
		t.Fatal("--cache-control with --private should be rejected")
	}
}

func TestParseDeleteAfter(t *testing.T) {
	for in, want := range map[string]int{"": 0, "30s": 30, "5m": 300, "24h": 86400, "7d": 604800, " 1m30s ": 90} {
		if got, err := parseDeleteAfter(in); err != nil || got != want {
			t.Errorf("parseDeleteAfter(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"300", "x", "-5m", "0s", "-1d", "d", "99999999999d", "0.5s"} {
		if got, err := parseDeleteAfter(in); err == nil {
			t.Errorf("parseDeleteAfter(%q) = %d, want error", in, got)
		}
	}
}

// A server that ignores delete_after must not receive the file: it would keep it forever.
func TestUploadDeleteAfter(t *testing.T) {
	for _, private := range []bool{false, true} {
		for _, supported := range []bool{true, false} {
			puts, acks := 0, 0
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				switch {
				case strings.HasSuffix(r.URL.Path, "pre_upload"):
					var req map[string]any
					_ = json.Unmarshal(body, &req)
					if req["delete_after"] != float64(300) {
						t.Errorf("delete_after = %v", req["delete_after"])
					}
					resp := map[string]any{"id": 7, "presigned_url": server.URL + "/bucket/a", "file_url": "https://cdn.test/a"}
					if private {
						resp["id"] = "file1"
					}
					if supported {
						resp["delete_after"] = 300
						if !private {
							resp["put_headers"] = map[string]string{"Cache-Control": "public, max-age=60"}
						}
					}
					_ = json.NewEncoder(w).Encode(resp)
				case r.URL.Path == "/bucket/a":
					puts++
					if !private && r.Header.Get("Cache-Control") != "public, max-age=60" {
						t.Errorf("Cache-Control = %q", r.Header.Get("Cache-Control"))
					}
				default:
					acks++
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			t.Setenv("HOME", t.TempDir())
			t.Setenv("CREGHT_API_HOST", server.URL)
			t.Setenv("CREGHT_TOKEN", "test-token")
			file := filepath.Join(t.TempDir(), "a.pdf")
			if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--site_id=p1/s1", "--file=" + file, "--delete-after=5m"}
			if private {
				args = append(args, "--private")
			}
			err := runUpload(context.Background(), args)
			server.Close()
			if (err == nil) != supported {
				t.Errorf("private=%v supported=%v err=%v", private, supported, err)
			}
			want := 0
			if supported {
				want = 1
			}
			if puts != want || acks != want {
				t.Errorf("private=%v supported=%v puts=%d acks=%d", private, supported, puts, acks)
			}
		}
	}
}
