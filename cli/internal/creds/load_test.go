package creds

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

func TestTheSecretsOfStandardInputAreRead(t *testing.T) {
	h := clitest.New(map[string]string{})
	h.Env.In = strings.NewReader("github_token=from-stdin\n")
	w := &World{e: &h.Env.Env}
	if err := w.load("-"); err != nil || !w.src.Loaded() {
		t.Fatalf("standard input: %v", err)
	}
	if v, ok := w.src.Lookup("github_token"); !ok || v.Len() != len("from-stdin") {
		t.Error("standard input's secrets were not read")
	}
}
