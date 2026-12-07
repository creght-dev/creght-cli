package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/internal/workspace"
	"github.com/creght-dev/creght-cli/pkg/cli"
)

// observedFS can model a remote round trip, inject failures or observe overlap.
type observedFS struct {
	cli.FileSystem
	before func(op, name string) error
}

func (f observedFS) ReadFile(name string) ([]byte, error) {
	if err := f.before("read", name); err != nil {
		return nil, err
	}
	return f.FileSystem.ReadFile(name)
}

func (f observedFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if err := f.before("write", name); err != nil {
		return err
	}
	return f.FileSystem.WriteFile(name, data, perm)
}

func (f observedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := f.before("list", name); err != nil {
		return nil, err
	}
	return f.FileSystem.ReadDir(name)
}

func (f observedFS) Stat(name string) (fs.FileInfo, error) {
	if err := f.before("stat", name); err != nil {
		return nil, err
	}
	return f.FileSystem.Stat(name)
}

func (f observedFS) MkdirAll(name string, perm fs.FileMode) error {
	if err := f.before("mkdir", name); err != nil {
		return err
	}
	return f.FileSystem.MkdirAll(name, perm)
}

func (f observedFS) Remove(name string) error {
	if err := f.before("remove", name); err != nil {
		return err
	}
	return f.FileSystem.Remove(name)
}

const benchmarkFiles = 104
const benchSiteRef = "project/site"

func siteFixture(tb testing.TB, size int) ([]creght.File, *httptest.Server) {
	tb.Helper()
	files := make([]creght.File, size)
	for i := range files {
		body := fmt.Sprintf("export const value = %d;\n", i)
		hash, err := workspace.QetagHash([]byte(body))
		if err != nil {
			tb.Fatal(err)
		}
		files[i] = creght.File{ID: fmt.Sprint(i), Path: fmt.Sprintf("/page/file%03d.ts", i), Body: body, Hash: hash}
	}
	remote := append([]creght.File(nil), files...)
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET " + sitePath + "/file_list":
			_ = json.NewEncoder(w).Encode(creght.FileListResponse{List: remote})
		case "POST " + sitePath + "/site_action":
			var req struct {
				Changes []creght.SiteActionChange `json:"changes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for _, change := range req.Changes {
				found := false
				for i := range remote {
					if remote[i].ID == change.File.ID && change.Action == "file_update" && change.File.Body != nil {
						remote[i].Body, remote[i].Hash = *change.File.Body, ""
						found = true
						break
					}
				}
				if !found {
					http.Error(w, "unexpected site action", http.StatusBadRequest)
					return
				}
			}
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		case "GET /api/u/system/info":
			_, _ = fmt.Fprint(w, `{"self_api_host":"https://cluster.example"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	return files, server
}

func seededWorkspace(tb testing.TB, host string, files []creght.File, edit bool) *memoryFS {
	tb.Helper()
	entries := fstest.MapFS{"site/.creghtignore": {Data: []byte("AGENTS.md\n")}}
	if files != nil {
		state := workspace.WorkspaceState{SiteID: benchSiteRef, APIHost: host, Files: map[string]workspace.StateEntry{}}
		for _, file := range files {
			state.Files[file.Path] = workspace.StateEntry{Hash: file.Hash}
			entries["site/.creght/base/"+file.Hash] = &fstest.MapFile{Data: []byte(file.Body)}
			body := file.Body
			if edit {
				body += "// edited locally\n"
			}
			entries["site"+file.Path] = &fstest.MapFile{Data: []byte(body)}
		}
		body, err := json.Marshal(state)
		if err != nil {
			tb.Fatal(err)
		}
		entries["site/.creght/state.json"] = &fstest.MapFile{Data: body}
	}
	return &memoryFS{files: entries}
}

func BenchmarkEmbeddedSync104(b *testing.B) {
	for _, command := range []string{"pull", "status", "push"} {
		b.Run(command, func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				files, server := siteFixture(b, benchmarkFiles)
				var args []string
				if command == "pull" {
					args = []string{"pull", "--site_id=" + benchSiteRef}
					files = nil // measure a cold pull
				} else {
					args = []string{command}
				}
				mem := seededWorkspace(b, server.URL, files, command == "push")
				var stderr bytes.Buffer
				opts := cli.Options{
					APIHost: server.URL, Token: "token", Dir: "site", Stderr: &stderr,
					FS: observedFS{FileSystem: mem, before: func(_, _ string) error {
						time.Sleep(50 * time.Millisecond)
						return nil
					}},
				}
				b.StartTimer()
				code := cli.Run(context.Background(), args, opts)
				b.StopTimer()
				server.Close()
				if code != 0 {
					b.Fatal(strings.TrimSpace(stderr.String()))
				}
				b.StartTimer()
			}
		})
	}
}

func hashCacheSyncFixture(tb testing.TB, command string) ([]creght.File, *httptest.Server, *memoryFS, []string) {
	tb.Helper()
	files, server := siteFixture(tb, benchmarkFiles)
	if command == "pull" {
		// Measure an incremental pull with one remote edit.
		files[0] = fileWithBody(tb, files[0], "// older version\n")
	}
	mem := seededWorkspace(tb, server.URL, files, false)
	if command == "push" || command == "push-path" {
		// Measure a push with one edited file and 103 unchanged.
		files[0] = fileWithBody(tb, files[0], files[0].Body+"// edited locally\n")
		if err := mem.WriteFile("site"+files[0].Path, []byte(files[0].Body), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	args := []string{command}
	if command == "push-path" {
		args = []string{"push", files[0].Path}
	}
	return files, server, mem, args
}

// BenchmarkEmbeddedHashCache104 models an adapter that already knows the
// current object version. Hash lookup is local, while each FS call costs 50 ms.
func BenchmarkEmbeddedHashCache104(b *testing.B) {
	for _, command := range []string{"pull", "status", "push", "push-path"} {
		for _, hit := range []bool{false, true} {
			mode := "miss"
			if hit {
				mode = "hit"
			}
			b.Run(command+"/"+mode, func(b *testing.B) {
				var reads, lookups int64
				operations := map[string]*atomic.Int64{
					"stat": {}, "list": {}, "read": {}, "write": {}, "mkdir": {}, "remove": {},
				}
				for b.Loop() {
					b.StopTimer()
					files, server, mem, args := hashCacheSyncFixture(b, command)
					fsys := &hashLookupFS{FileSystem: observedFS{FileSystem: mem, before: func(op, _ string) error {
						operations[op].Add(1)
						time.Sleep(50 * time.Millisecond)
						return nil
					}}}
					if hit {
						fsys.hashes = fileHashes(files)
					}
					var stderr bytes.Buffer
					opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys, Stderr: &stderr}
					b.StartTimer()
					code := cli.Run(context.Background(), args, opts)
					b.StopTimer()
					reads += int64(fsys.reads.Load())
					lookups += int64(fsys.lookups.Load())
					server.Close()
					if code != 0 {
						b.Fatal(strings.TrimSpace(stderr.String()))
					}
					b.StartTimer()
				}
				for op, count := range operations {
					b.ReportMetric(float64(count.Load())/float64(b.N), "fs-"+op+"/op")
				}
				b.ReportMetric(float64(reads)/float64(b.N), "worktree-reads/op")
				b.ReportMetric(float64(lookups)/float64(b.N), "content-hashes/op")
			})
		}
	}
}
