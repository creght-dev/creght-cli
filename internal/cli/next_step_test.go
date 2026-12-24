package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishNextStepsOncePerProject(t *testing.T) {
	hints := filepath.Join(t.TempDir(), "hints.json")
	var out bytes.Buffer
	printPublishNextSteps(&out, hints, "https://creght.cn", "p1", []string{"abc.site.creght.cn"}, "codex/0.77.0")
	got := out.String()
	for _, want := range []string{"Next steps", "creght domain add", "Hong Kong or US node", "https://www.creght.cn/price?utm_campaign=publish_next_step&utm_medium=codex&utm_source=creght-cli"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}

	out.Reset()
	printPublishNextSteps(&out, hints, "https://creght.cn", "p1", []string{"abc.site.creght.cn"}, "codex")
	if out.Len() != 0 {
		t.Fatalf("second publish of the same project printed:\n%s", out.String())
	}

	printPublishNextSteps(&out, hints, "https://creght.cn", "p2", []string{"def.site.creght.cn"}, "")
	if !strings.Contains(out.String(), "utm_medium=unknown") {
		t.Fatalf("another project should get the hint once:\n%s", out.String())
	}
}

func TestPublishNextStepsSkipped(t *testing.T) {
	cases := map[string]struct {
		host    string
		targets []string
	}{
		"custom domain": {"https://creght.cn", []string{"abc.site.creght.cn", "www.brand.com"}},
		"talizen":       {"https://talizen.com", []string{"abc.talizen.site"}},
		"self-hosted":   {"https://sites.example.org", []string{"abc.example.org"}},
	}
	for name, c := range cases {
		var out bytes.Buffer
		printPublishNextSteps(&out, filepath.Join(t.TempDir(), "hints.json"), c.host, "p1", c.targets, "codex")
		if out.Len() != 0 {
			t.Errorf("%s: printed\n%s", name, out.String())
		}
	}
	var out bytes.Buffer
	printPublishNextSteps(&out, filepath.Join(t.TempDir(), "hints.json"), "https://creght.com", "p1", nil, "codex")
	if !strings.Contains(out.String(), "https://www.creght.com/price?") {
		t.Fatalf("creght.com should link the international site:\n%s", out.String())
	}
}
