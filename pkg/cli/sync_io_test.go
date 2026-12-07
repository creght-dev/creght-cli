package cli_test

import (
	"errors"
	"io/fs"
	"maps"
	"sync"
	"testing"

	"github.com/creght-dev/creght-cli/pkg/cli"
)

func TestEmbeddedCachedSyncFilesystemCalls(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    map[string]int
	}{
		{"status", map[string]int{"read": 2, "list": 2}},
		{"pull", map[string]int{"read": 2, "list": 3, "write": 3, "remove": 1}},
		{"push", map[string]int{"read": 3, "list": 3, "write": 2, "remove": 1}},
		{"push-path", map[string]int{"read": 3, "list": 3, "write": 2}},
	} {
		t.Run(tc.command, func(t *testing.T) {
			files, server, mem, args := hashCacheSyncFixture(t, tc.command)
			defer server.Close()
			var mu sync.Mutex
			counts := make(map[string]int)
			fsys := &hashLookupFS{
				FileSystem: observedFS{FileSystem: mem, before: func(op, _ string) error {
					mu.Lock()
					defer mu.Unlock()
					counts[op]++
					return nil
				}},
				hashes: fileHashes(files),
			}
			run(t, cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}, 0, args...)
			if !maps.Equal(counts, tc.want) {
				t.Fatalf("filesystem method counts = %v, want %v", counts, tc.want)
			}
		})
	}
}

func TestEmbeddedWarmPullRepairsMissingBaseObject(t *testing.T) {
	files, server := siteFixture(t, 12)
	defer server.Close()
	mem := seededWorkspace(t, server.URL, files, false)
	blob := "site/.creght/base/" + files[0].Hash
	if err := mem.Remove(blob); err != nil {
		t.Fatal(err)
	}
	fsys := &hashLookupFS{
		FileSystem: observedFS{FileSystem: mem, before: func(op, _ string) error {
			if op == "stat" {
				return errors.New("unexpected per-file stat")
			}
			return nil
		}},
		hashes: fileHashes(files),
	}
	if _, err := mem.Stat(blob); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("base object removal failed: %v", err)
	}
	run(t, cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}, 0, "pull")
	if body, err := mem.ReadFile(blob); err != nil || string(body) != files[0].Body {
		t.Fatalf("repaired base object = %q, %v", body, err)
	}
	if n := fsys.reads.Load(); n != 0 {
		t.Fatalf("repaired base object read %d worktree files, want 0", n)
	}
}
