package cli_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/pkg/cli"
)

type hashLookupFS struct {
	cli.FileSystem
	hashes   map[string]string
	failPath string
	lookups  atomic.Int32
	reads    atomic.Int32
}

var _ cli.ContentHasher = (*hashLookupFS)(nil)

func (f *hashLookupFS) ContentHash(ctx context.Context, name string) (string, bool, error) {
	f.lookups.Add(1)
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if name == f.failPath {
		return "", false, errors.New("content hash cache unavailable")
	}
	hash, ok := f.hashes[name]
	return hash, ok, nil
}

func (f *hashLookupFS) ReadFile(name string) ([]byte, error) {
	if strings.HasPrefix(name, "site/page/") {
		f.reads.Add(1)
	}
	return f.FileSystem.ReadFile(name)
}

func fileHashes(files []creght.File) map[string]string {
	hashes := make(map[string]string, len(files))
	for _, file := range files {
		hashes["site"+file.Path] = file.Hash
	}
	return hashes
}

func fileWithBody(tb testing.TB, file creght.File, body string) creght.File {
	tb.Helper()
	hash, err := cli.HashBytes([]byte(body))
	if err != nil {
		tb.Fatal(err)
	}
	file.Body, file.Hash = body, hash
	return file
}

func TestEmbeddedContentHashHitMissAndError(t *testing.T) {
	for _, command := range [][]string{{"status", "--json"}, {"pull"}, {"push"}, {"push", "--force"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			for _, mode := range []string{"hit", "miss", "error"} {
				t.Run(mode, func(t *testing.T) {
					const count = 12
					files, server := siteFixture(t, count)
					defer server.Close()
					if command[0] == "pull" {
						files[0] = fileWithBody(t, files[0], "// older version\n")
					}
					mem := seededWorkspace(t, server.URL, files, false)
					fsys := &hashLookupFS{FileSystem: mem}
					switch mode {
					case "hit":
						fsys.hashes = fileHashes(files)
					case "error":
						fsys.failPath = "site" + files[0].Path
					}
					opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}
					if mode == "error" {
						_, stderr := run(t, opts, 1, command...)
						contains(t, stderr, "get content hash for "+fsys.failPath)
						contains(t, stderr, "content hash cache unavailable")
						return
					}
					run(t, opts, 0, command...)
					if command[0] == "pull" {
						body, err := mem.ReadFile("site" + files[0].Path)
						if err != nil || string(body) == files[0].Body {
							t.Fatalf("incremental pull did not apply the remote update: %q, %v", body, err)
						}
					}
					if got := fsys.lookups.Load(); got != count {
						t.Fatalf("content hash calls = %d, want %d", got, count)
					}
					want := int32(0)
					if mode == "miss" {
						want = count
					}
					if got := fsys.reads.Load(); got != want {
						t.Fatalf("working file reads = %d, want %d", got, want)
					}
				})
			}
		})
	}
}

func TestEmbeddedPushReadsOnlyEditedFile(t *testing.T) {
	files, server := siteFixture(t, 12)
	defer server.Close()
	mem := seededWorkspace(t, server.URL, files, false)
	path := "site" + files[0].Path
	const edit = "export const value = 42;\n"
	if err := mem.WriteFile(path, []byte(edit), 0o644); err != nil {
		t.Fatal(err)
	}
	fsys := &hashLookupFS{FileSystem: mem, hashes: fileHashes(files)}
	fsys.hashes[path] = files[1].Hash
	opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}

	_, stderr := run(t, opts, 1, "push", files[0].Path)
	contains(t, stderr, "content hash differs from cached hash")

	fsys.hashes[path] = fileWithBody(t, files[0], edit).Hash
	fsys.reads.Store(0)
	run(t, opts, 0, "push")
	if got := fsys.reads.Load(); got != 1 {
		t.Fatalf("working file reads = %d, want 1", got)
	}
	out, _ := run(t, opts, 0, "cat", files[0].Path)
	if out != edit {
		t.Fatalf("remote file = %q, want %q", out, edit)
	}
}

func TestEmbeddedCachedHashReadsBodiesForDiffAndPullMerge(t *testing.T) {
	const original = "base\n"
	const local = "changed locally\n"
	const remote = "changed remotely\n"
	site := &fakeSite{token: "token", body: remote}
	server := httptest.NewServer(site)
	defer server.Close()
	originalHash, err := cli.HashBytes([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	mem := seededWorkspace(t, server.URL, []creght.File{{Path: siteFile, Hash: originalHash, Body: original}}, false)
	path := "site" + siteFile
	if err := mem.WriteFile(path, []byte(local), 0o644); err != nil {
		t.Fatal(err)
	}
	localHash, err := cli.HashBytes([]byte(local))
	if err != nil {
		t.Fatal(err)
	}
	fsys := &hashLookupFS{FileSystem: mem, hashes: map[string]string{path: localHash}}
	opts := cli.Options{APIHost: server.URL, Token: site.token, Dir: "site", FS: fsys}

	out, _ := run(t, opts, 0, "status", "--json")
	contains(t, out, "base_to_local_diff")
	contains(t, out, "changed locally")
	if got := fsys.reads.Load(); got != 1 {
		t.Fatalf("conflict diff read %d working files, want 1", got)
	}

	fsys.reads.Store(0)
	out, _ = run(t, opts, 1, "pull")
	contains(t, out, "wrote conflict markers")
	if got := fsys.reads.Load(); got != 1 {
		t.Fatalf("merge read %d working files, want 1", got)
	}
	body, err := mem.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, string(body), "<<<<<<< local")
	contains(t, string(body), local)
	contains(t, string(body), remote)
}

func TestEmbeddedHashMissStillSkipsBinaryFiles(t *testing.T) {
	const count = 4
	files, server := siteFixture(t, count)
	defer server.Close()
	mem := seededWorkspace(t, server.URL, files, false)
	if err := mem.WriteFile("site/page/binary.dat", []byte{0xff, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	fsys := &hashLookupFS{FileSystem: mem, hashes: fileHashes(files)}
	opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}
	out, _ := run(t, opts, 0, "status", "--json")
	if strings.Contains(out, "binary.dat") {
		t.Fatalf("status included a non-UTF-8 file: %s", out)
	}
	if got := fsys.reads.Load(); got != 1 {
		t.Fatalf("working file reads = %d, want 1", got)
	}
}

func TestHashBytesFormat(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"", "Fg=="},
		{"hello", "Fqr0xh3cxeii2r7eDztILNmuqUNN"},
	} {
		t.Run(fmt.Sprintf("%q", tc.body), func(t *testing.T) {
			got, err := cli.HashBytes([]byte(tc.body))
			if err != nil || got != tc.want {
				t.Fatalf("HashBytes = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestEmbeddedCachedHashForcePullBacksUpLocalEdit(t *testing.T) {
	files, server := siteFixture(t, 12)
	defer server.Close()
	mem := seededWorkspace(t, server.URL, files, false)
	const localEdit = "// only on this workspace\n"
	edit := fileWithBody(t, files[0], localEdit)
	path := "site" + edit.Path
	if err := mem.WriteFile(path, []byte(edit.Body), 0o644); err != nil {
		t.Fatal(err)
	}
	fsys := &hashLookupFS{FileSystem: mem, hashes: fileHashes(files)}
	fsys.hashes[path] = edit.Hash
	opts := cli.Options{APIHost: server.URL, Dir: "site", FS: fsys}
	run(t, opts, 0, "pull", "--force")
	if got := fsys.reads.Load(); got != 1 {
		t.Fatalf("force pull read %d working files, want 1", got)
	}
	dirs, err := mem.ReadDir("site/.creght/backup")
	if err != nil || len(dirs) != 1 {
		t.Fatalf("backup directories = %v, %v", dirs, err)
	}
	body, err := mem.ReadFile("site/.creght/backup/" + dirs[0].Name() + edit.Path)
	if err != nil || string(body) != localEdit {
		t.Fatalf("backed up body = %q, %v, want %q", body, err, localEdit)
	}
}
