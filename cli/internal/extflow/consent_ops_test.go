package extflow_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
)

// One line per admin operation: kind, what it seals and sets, where a hand-off sends the browser.
func TestTheConsentShowsTheOps(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/optest/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{ext.ManifestFile: data, "bin/op": []byte("#!/bin/sh\n"), "icon.png": ext.PlaceholderIcon()}
	m, problems := ext.LoadOutside(ext.FilesReader("/x/optest", files), "/x/optest", nil)
	if problems != nil {
		t.Fatal(problems)
	}
	c := extflow.ConsentOf(m, files, extflow.ConsentSource{Kind: "dir", Location: "optest"}, "", nil, nil)
	var out bytes.Buffer
	extflow.DrawConsent(&out, c)
	want := `Admin operations (asked by an admin from the CLI, the web or this extension's page; each runs as the extension):
  optest.begin         write    Fill a form on forms.example   sends your browser to https://forms.example; network
  optest.echo          read     Echo the request
  optest.finish        callback Finish the form's flow   seals optest_key; network
  optest.seal          write    Seal the key and turn the mode on   credentials: optest_key; seals optest_key; sets mode
`
	if !strings.Contains(out.String(), want) {
		t.Errorf("the consent lacks the ops:\n%s", out.String())
	}
	if bare := extflow.ConsentOf(&ext.Manifest{ID: "bare", Version: "1.0.0"}, nil, extflow.ConsentSource{Kind: "dir", Location: "bare"}, "", nil, nil); bare.Ops != nil {
		t.Errorf("no ops, no lines: %q", bare.Ops)
	}
}
