package extflow

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

func TestTheConsentNamesThePlugins(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Harness: map[string]*ext.HarnessBlock{"opencode": {Plugins: []ext.Plugin{{Name: "hello",
		URL: "https://registry.test/hello-1.0.0.tgz", SHA256: strings.Repeat("a", 64), Dir: "~/.hello/runtime", Entry: "index.js"}}}}}
	c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
	want := "hello for opencode from https://registry.test/hello-1.0.0.tgz (pinned by its sha256) in ~/.hello/runtime"
	if len(c.Agents.Plugins) != 1 || c.Agents.Plugins[0] != want {
		t.Errorf("plugins: %q", c.Agents.Plugins)
	}
	if c.Risk.Level != ext.RiskElevated {
		t.Errorf("risk: %+v", c.Risk)
	}
	var out bytes.Buffer
	DrawConsent(&out, c)
	if line := "harness plugin: " + want + "  (the harness runs it as the agents, with what it holds, the model providers' keys included)"; !strings.Contains(out.String(), line) {
		t.Errorf("drawn without %q:\n%s", line, out.String())
	}
	bare := ConsentOf(&ext.Manifest{ID: "bare", Version: "1.0.0"}, nil, ConsentSource{Kind: "dir", Location: "bare"}, "", nil, nil)
	if data, _ := json.Marshal(bare.Agents); strings.Contains(string(data), "plugins") {
		t.Errorf("an extension without plugins: %s", data)
	}
}
