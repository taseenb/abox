package extcmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/extflow"
)

func TestPathIsAGitURLsFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	for _, args := range [][]string{
		{"ext", "add", "--path", "hello"},
		{"ext", "update", "outside-hello", "--path", "hello"},
	} {
		if code, _, errOut := w.run(nil, args...); code != 2 || !strings.Contains(errOut, "--path needs --from URL") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
	if code, out, errOut := w.run(nil, "ext", "add", "--from", dir, "--path", "hello"); code == 0 ||
		!strings.Contains(out+errOut, "--path is a git repository's folder") {
		t.Errorf("a folder with --path: %d %q %q", code, out, errOut)
	}
}

func TestTheConsentNamesTheRepositorysFolder(t *testing.T) {
	t.Parallel()
	c := &extflow.Consent{OK: true, ID: "x", Version: "1.0.0", Name: "N",
		Source: &extflow.ConsentSource{Kind: "git", Location: "https://github.com/acme/examples", Ref: "main", Path: "hello-world"},
		Digest: "sha256:" + strings.Repeat("0", 64), AsRoot: &extflow.AsRoot{}, Agents: &extflow.ConsentAgents{}}
	var buf bytes.Buffer
	extflow.DrawConsent(&buf, c)
	if !strings.Contains(buf.String(), "Source   git https://github.com/acme/examples @ main, folder hello-world\n") {
		t.Errorf("drawn:\n%s", buf.String())
	}
}
