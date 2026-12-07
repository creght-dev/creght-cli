package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/creght-dev/creght-cli/internal/creght"
)

func TestPrintSSRCheck(t *testing.T) {
	var buf bytes.Buffer
	printSSRCheck(&buf, nil)
	printSSRCheck(&buf, &creght.SSRCheckResult{Checked: true})
	if buf.Len() != 0 {
		t.Fatalf("no issues should print nothing, got %q", buf.String())
	}
	printSSRCheck(&buf, &creght.SSRCheckResult{Checked: true, Issues: []creght.SSRCheckIssue{
		{Kind: "missing_package", File: "pages/admin.tsx", Package: "xlsx"},
		{Kind: "bundle_error", File: "pages/a.tsx", Line: 3, Message: "Expected \"}\""},
	}})
	out := buf.String()
	for _, want := range []string{"Warning:", `pages/admin.tsx: package "xlsx"`, "pages/a.tsx:3: Expected"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}
