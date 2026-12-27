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
