package creght

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The admin endpoints live under different prefixes (most only under /api/p),
// and the writes must send only the fields they mean to change.
func TestSiteAdminEndpoints(t *testing.T) {
	type call struct{ method, path, body string }
	var got []call
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bs, _ := io.ReadAll(r.Body)
		got = append(got, call{r.Method, r.URL.Path, string(bs)})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cleared":1}`))
	}))
	defer server.Close()
	c := NewClient(server.URL, "tok")
	ctx := context.Background()

	if err := c.PutSiteRedirects(ctx, "p", "s", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.RenameProject(ctx, "p", "N"); err != nil {
		t.Fatal(err)
	}
	if err := c.RenameSite(ctx, "p", "s", "N"); err != nil {
		t.Fatal(err)
	}
	if n, err := c.UnlockAuthUserLogin(ctx, "p", "u1"); err != nil || n != 1 {
		t.Fatalf("unlock = %d, %v", n, err)
	}

	want := []call{
		{"PUT", "/api/p/project/p/site/s/redirect", `{"redirects":[]}`},
		{"PUT", "/api/p/project/p", `{"name":"N"}`},
		{"PUT", "/api/p/project/p/site/s", `{"name":"N"}`},
		{"POST", "/api/p/project/p/auth/user/u1/unlock_login", `{}`},
	}
	if len(got) != len(want) {
		t.Fatalf("calls = %+v", got)
	}
	for i := range want {
		var a, b any
		_ = json.Unmarshal([]byte(got[i].body), &a)
		_ = json.Unmarshal([]byte(want[i].body), &b)
		ab, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		if got[i].method != want[i].method || got[i].path != want[i].path || string(ab) != string(bb) {
			t.Fatalf("call %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
