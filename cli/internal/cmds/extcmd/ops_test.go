package extcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
)

// Each word is a declared argument, typed; a secret is never a word (--secret KEY=PATH|- only).
func TestExtOpsWordsAreItsArguments(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../engine/testdata/optest/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "optest")
	if err != nil {
		t.Fatal(err)
	}
	o := m.Ops["echo"]
	v, err := opValues("optest.echo", o, []string{"word=hi"})
	if err != nil || v["word"] != "hi" {
		t.Fatalf("%v %v", v, err)
	}
	for words, want := range map[string]string{
		"token=tok-s3cr3t": "token is a secret, so it never goes on the command line. Pass it with --secret",
		"other=x":          "takes no argument other",
		"word":             "is not KEY=VALUE",
	} {
		_, err := opValues("optest.echo", o, strings.Fields(words))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", words, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("the refusal echoes the secret: %v", err)
		}
	}
	s := secretFlags{}
	if err := s.Set("token=-"); err != nil || s["token"] != "-" {
		t.Errorf("--secret token=-: %v", err)
	}
	if err := s.Set("token"); err == nil {
		t.Error("--secret without a source")
	}
}

// A refusal is printed (JSON under --json) and exits 1.
func TestARefusedOpExitsOne(t *testing.T) {
	t.Parallel()
	for _, asJSON := range []bool{false, true} {
		var out bytes.Buffer
		e := &cli.Env{JSON: asJSON}
		e.Out = &out
		res, err := answerOf(e, "github.use", json.RawMessage(`{"error":"the token is not sealed"}`))
		var exit *flow.ExitError
		if res != nil || !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out.String(), "the token is not sealed") {
			t.Errorf("json %v: %v %v %q", asJSON, res, err, out.String())
		}
	}
	e := &cli.Env{}
	if res, err := answerOf(e, "github.use", json.RawMessage(`{"mode":"app"}`)); err != nil || res == nil {
		t.Errorf("an answer: %v %v", res, err)
	}
}
