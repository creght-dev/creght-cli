package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/creght-dev/creght-cli/internal/workspace"
	"github.com/creght-dev/creght-cli/pkg/cli"
)

func TestEmbeddedPullFileConcurrency(t *testing.T) {
	for _, tc := range []struct{ limit, want int }{{0, 8}, {1, 1}, {3, 3}} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			_, server := siteFixture(t, 16)
			defer server.Close()

			var active, peak atomic.Int32
			mem := seededWorkspace(t, server.URL, nil, false)
			fsys := observedFS{FileSystem: mem, before: func(_, _ string) error {
				n := active.Add(1)
				defer active.Add(-1)
				for prev := peak.Load(); n > prev && !peak.CompareAndSwap(prev, n); prev = peak.Load() {
				}
				time.Sleep(5 * time.Millisecond)
				return nil
			}}
			opts := cli.Options{
				APIHost: server.URL, Dir: "site", FS: fsys, FileConcurrency: tc.limit,
			}
			run(t, opts, 0, "pull", "--site_id="+benchSiteRef)
			if got := int(peak.Load()); got != tc.want {
				t.Fatalf("peak filesystem calls = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestEmbeddedPullWorkFileFailureKeepsPreviousBase(t *testing.T) {
	files, server := siteFixture(t, 16)
	defer server.Close()
	oldFiles := slices.Clone(files)
	for i := range oldFiles {
		oldFiles[i].Body += "// old\n"
		hash, err := workspace.QetagHash([]byte(oldFiles[i].Body))
		if err != nil {
			t.Fatal(err)
		}
		oldFiles[i].Hash = hash
	}
	mem := seededWorkspace(t, server.URL, oldFiles, false)
	const statePath = "site/.creght/state.json"
	before, err := mem.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var baseWrites atomic.Int32
	failPath := "site" + files[2].Path
	fsys := observedFS{FileSystem: mem, before: func(op, name string) error {
		if op == "write" && name == failPath {
			return errors.New("injected work file failure")
		}
		if op == "write" && strings.HasPrefix(name, "site/.creght/base/") {
			baseWrites.Add(1)
		}
		return nil
	}}
	opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}
	_, stderr := run(t, opts, 1, "pull")
	contains(t, stderr, files[2].Path)
	contains(t, stderr, "injected work file failure")
	after, err := mem.ReadFile(statePath)
	if err != nil || !bytes.Equal(before, after) || baseWrites.Load() != 0 {
		t.Fatalf("work file failure advanced state or base: state error %v, base writes %d", err, baseWrites.Load())
	}

	// Retrying completes any partially written work files and records the new base.
	opts.FS = mem
	run(t, opts, 0, "pull")
	body, err := mem.ReadFile(failPath)
	if err != nil || string(body) != files[2].Body {
		t.Fatalf("retried file = %q, %v", body, err)
	}
}

func TestEmbeddedPullBaseFailureNamesSiteFile(t *testing.T) {
	files, server := siteFixture(t, 16)
	defer server.Close()
	mem := seededWorkspace(t, server.URL, nil, false)
	failed := files[2]
	fsys := observedFS{FileSystem: mem, before: func(op, name string) error {
		if op == "write" && name == "site/.creght/base/"+failed.Hash {
			return errors.New("injected base failure")
		}
		return nil
	}}
	opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}
	_, stderr := run(t, opts, 1, "pull", "--site_id="+benchSiteRef)
	contains(t, stderr, failed.Path)
	contains(t, stderr, "injected base failure")
	for _, file := range files {
		body, err := mem.ReadFile("site" + file.Path)
		if err != nil || string(body) != file.Body {
			t.Fatalf("base phase started before %s was written: %q, %v", file.Path, body, err)
		}
	}
	opts.FS = mem
	run(t, opts, 0, "pull")
	if body, err := mem.ReadFile("site/.creght/base/" + failed.Hash); err != nil || string(body) != failed.Body {
		t.Fatalf("retried base object = %q, %v", body, err)
	}
}

func TestEmbeddedPullCancelStopsFurtherFileOperations(t *testing.T) {
	_, server := siteFixture(t, 16)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const workers = 3
	started, release := make(chan struct{}, workers), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var workWrites, metadataWrites, mkdirs atomic.Int32
	mem := seededWorkspace(t, server.URL, nil, false)
	fsys := observedFS{FileSystem: mem, before: func(op, name string) error {
		if op == "mkdir" && name == "site/page" {
			mkdirs.Add(1)
		}
		if op == "write" {
			if strings.HasPrefix(name, "site/page/") {
				if workWrites.Add(1) <= workers {
					started <- struct{}{}
				}
				<-release
			} else {
				metadataWrites.Add(1)
			}
		}
		return nil
	}}
	var stderr bytes.Buffer
	opts := cli.Options{
		APIHost: server.URL, Dir: "site", FS: fsys, FileConcurrency: workers, Stderr: &stderr,
	}
	done := make(chan int, 1)
	go func() {
		done <- cli.Run(ctx, []string{"pull", "--site_id=" + benchSiteRef}, opts)
	}()
	for range workers {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("workers did not reach the filesystem")
		}
	}
	cancel()
	unblock()
	select {
	case code := <-done:
		if code != 1 {
			t.Fatalf("canceled pull returned %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled pull did not finish after in-flight calls returned")
	}
	contains(t, stderr.String(), "context canceled")
	if got, meta := workWrites.Load(), metadataWrites.Load(); got != workers || meta != 0 {
		t.Fatalf("filesystem calls continued after cancellation: worktree writes %d, metadata writes %d", got, meta)
	}
	if got := mkdirs.Load(); got != 1 {
		t.Fatalf("workers created the shared parent directory %d times, want 1", got)
	}
	if _, err := mem.Stat("site/.creght/state.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("canceled pull left workspace state: %v", err)
	}
}

func TestWorkspaceWritesSharedBaseObjectOnce(t *testing.T) {
	const body = "shared content\n"
	hash, err := workspace.QetagHash([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	mem := seededWorkspace(t, "https://cluster.example", nil, false)
	var writes atomic.Int32
	fsys := observedFS{FileSystem: mem, before: func(op, name string) error {
		if op == "write" && name == "site/.creght/base/"+hash {
			writes.Add(1)
		}
		return nil
	}}
	store := workspace.Storage{FS: fsys}
	entries := map[string]workspace.SnapshotEntry{
		"/a.ts": {Hash: hash, Body: body},
		"/b.ts": {Hash: hash},
		"/c.ts": {Hash: hash, Body: body},
	}
	if err := store.SaveWorkspaceState("site", benchSiteRef, "", entries); err != nil {
		t.Fatal(err)
	}
	if got := writes.Load(); got != 1 {
		t.Fatalf("shared base object writes = %d, want 1", got)
	}
	if got, err := mem.ReadFile("site/.creght/base/" + hash); err != nil || string(got) != body {
		t.Fatalf("shared base object = %q, %v", got, err)
	}
}
