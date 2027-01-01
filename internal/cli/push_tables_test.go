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

	"github.com/creght-dev/creght-cli/internal/workspace"
)

const itemsTableFile = `{"name":"Items","json_schema":{"type":"object","properties":{"qty":{"type":"number"}},"required":["qty"]}}`

// fakeTableSite serves one site whose files and tables are kept in memory.
type fakeTableSite struct {
	files  map[string]string
	tables map[string]map[string]any // by key
	writes []string
}

func (f *fakeTableSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	body, _ := io.ReadAll(r.Body)
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case strings.HasSuffix(r.URL.Path, "/file_list"):
		list := []map[string]any{}
		for p, b := range f.files {
			hash, _ := workspace.QetagHash([]byte(b))
			list = append(list, map[string]any{"id": p, "path": p, "body": b, "hash": hash})
		}
		reply(map[string]any{"total": len(list), "list": list})
	case strings.HasSuffix(r.URL.Path, "/site_action"):
		var req struct {
			Changes []struct {
				Action string `json:"action"`
				File   struct {
					ID   string  `json:"id"`
					Path *string `json:"path"`
					Body *string `json:"body"`
				} `json:"file"`
			} `json:"changes"`
		}
		_ = json.Unmarshal(body, &req)
		for _, c := range req.Changes {
			p := c.File.ID
			if c.File.Path != nil {
				p = *c.File.Path
			}
			if c.Action == "file_delete" {
				delete(f.files, p)
			} else {
				f.files[p] = *c.File.Body
			}
		}
		reply(map[string]any{})
	case strings.HasSuffix(r.URL.Path, "/table_list"):
		list := []any{}
		for _, t := range f.tables {
			list = append(list, t)
		}
		reply(map[string]any{"total": len(list), "list": list})
	case strings.Contains(r.URL.Path, "/table"):
		var t map[string]any
		_ = json.Unmarshal(body, &t)
		key, _ := t["key"].(string)
		if r.Method == http.MethodPut {
			key = strings.TrimPrefix(filepath.Base(r.URL.Path), "id-")
		}
		f.writes = append(f.writes, r.Method+" "+key)
		t["id"], t["key"] = "id-"+key, key
		f.tables[key] = t
		reply(map[string]any{"id": "id-" + key})
	default:
		reply(map[string]any{})
	}
}

func newTableWorkspace(t *testing.T) (site *fakeTableSite, tableFile string, push func(args ...string) (string, error)) {
	t.Helper()
	setupTestConfig(t)
	site = &fakeTableSite{files: map[string]string{}, tables: map[string]map[string]any{}}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	t.Setenv("CREGHT_API_HOST", server.URL)
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		var err error
		out := captureStdout(t, func() { err = Run(context.Background(), append(args, "--dir="+dir)) })
		return out, err
	}
	if out, err := run("pull", "--site_id=p1/s1"); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	tableFile = filepath.Join(dir, "platform", "table", "items.json")
	if err := os.MkdirAll(filepath.Dir(tableFile), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, tableFile, itemsTableFile)
	return site, tableFile, func(args ...string) (string, error) { return run(append([]string{"push"}, args...)...) }
}

func writeTestFile(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantWrites(t *testing.T, site *fakeTableSite, want string) {
	t.Helper()
	if got := strings.Join(site.writes, ", "); got != want {
		t.Fatalf("table writes = %q, want %q", got, want)
	}
}

func TestPushCreatesThenUpdatesTables(t *testing.T) {
	site, file, push := newTableWorkspace(t)
	out, err := push()
	if err != nil || !strings.Contains(out, "created table items") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	wantWrites(t, site, "POST items")

	if _, err := push(); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, site, "POST items")

	writeTestFile(t, file, strings.Replace(itemsTableFile, `"number"`, `"integer"`, 1))
	if out, err = push(); err != nil || !strings.Contains(out, "updated table items") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	wantWrites(t, site, "POST items, PUT items")
}

// The case that started this: an older CLI pushed the file, the table is
// missing, and the file has no change left to push.
func TestPushCreatesTableForUnchangedFile(t *testing.T) {
	site, _, push := newTableWorkspace(t)
	if _, err := push(); err != nil {
		t.Fatal(err)
	}
	delete(site.tables, "items")
	if out, err := push(); err != nil || !strings.Contains(out, "created table items") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

func TestPushKeepsTableEditedElsewhere(t *testing.T) {
	site, _, push := newTableWorkspace(t)
	if _, err := push(); err != nil {
		t.Fatal(err)
	}
	site.tables["items"]["name"] = "Renamed in the editor"
	out, err := push()
	if err != nil || !strings.Contains(out, "left as is") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	wantWrites(t, site, "POST items")

	if out, err := push("platform/table/items.json"); err != nil || !strings.Contains(out, "updated table items") {
		t.Fatalf("explicit path: err = %v\n%s", err, out)
	}
	wantWrites(t, site, "POST items, PUT items")
}

func TestPushDeletingTableFileKeepsTable(t *testing.T) {
	site, file, push := newTableWorkspace(t)
	if _, err := push(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	out, err := push("--delete")
	if err != nil || !strings.Contains(out, "table kept") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	wantWrites(t, site, "POST items")
}

func TestPushReportsBadTableFile(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"syntax":   {`{`, "allowed fields"},
		"typo":     {`{"name":"Items","jsonSchema":{}}`, "jsonSchema"},
		"no name":  {`{"json_schema":{"type":"object","properties":{"a":{}}}}`, `"name" is required`},
		"required": {`{"name":"Items","json_schema":{"type":"object","properties":{"a":{}},"required":["b"]}}`, `"b"`},
	} {
		t.Run(name, func(t *testing.T) {
			site, file, push := newTableWorkspace(t)
			writeTestFile(t, file, c.body)
			_, err := push()
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "its table was not saved") {
				t.Fatalf("err = %v, want it to mention %s", err, c.want)
			}
			wantWrites(t, site, "")
		})
	}
}
