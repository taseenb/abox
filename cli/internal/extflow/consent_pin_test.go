package extflow

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// An extension giving the harness a plugin, its consent pinned whole; re-record only with -update, reviewed.
func TestTheConsentOfAPluginIsPinned(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Harness: map[string]*ext.HarnessBlock{"opencode": {Plugins: []ext.Plugin{{Name: "hello",
		URL: "https://registry.test/hello-1.0.0.tgz", SHA256: strings.Repeat("a", 64), Dir: "~/.hello/runtime", Entry: "index.js"}}}}}
	c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
	var out bytes.Buffer
	DrawConsent(&out, c)
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	clitest.Golden(t, "consent-plugin.txt", out.String()+"--- json\n"+string(data)+"\n")
}
