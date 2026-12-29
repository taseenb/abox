package extflow

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// Each model is named with its source, APIs and who reads its provider key; a model is a provider key on the risk.
func TestTheConsentNamesTheModels(t *testing.T) {
	m := &ext.Manifest{ID: "notes", Version: "1.0.0", Name: "Notes",
		Models: map[string]ext.Model{"llm": {Option: "llm", APIs: []string{"openai", "anthropic"}},
			"fast": {Option: "llm", APIs: []string{"gemini"}}},
		Services: map[string]ext.Service{"ask": {Run: []string{"/usr/bin/ask"}, Models: []string{"llm"}}}}
	c := ConsentOf(m, map[string][]byte{}, ConsentSource{Kind: "dir", Location: "notes"}, "", nil, nil)
	want := []string{"fast (extensions.notes.llm, else the small model, else the default model) on gemini. Its key is read by no service (its hooks get the model)",
		"llm (extensions.notes.llm, else the small model, else the default model) on openai, anthropic. Its key is read by ask"}
	if strings.Join(c.AsRoot.Models, "\n") != strings.Join(want, "\n") {
		t.Errorf("models: %q", c.AsRoot.Models)
	}
	if c.Risk.Level != ext.RiskElevated || !strings.HasPrefix(c.Risk.Reasons[0].Text, "a provider key: model fast") {
		t.Errorf("risk: %+v", c.Risk)
	}
	var out bytes.Buffer
	DrawConsent(&out, c)
	if line := "models (each uses the sealed API key of the provider it runs on): " + strings.Join(want, "; "); !strings.Contains(out.String(), line) {
		t.Errorf("drawn without %q:\n%s", line, out.String())
	}
	bare := ConsentOf(&ext.Manifest{ID: "bare", Version: "1.0.0"}, nil, ConsentSource{Kind: "dir", Location: "bare"}, "", nil, nil)
	if data, _ := json.Marshal(bare.AsRoot); strings.Contains(string(data), "models") {
		t.Errorf("an extension without models: %s", data)
	}
}
