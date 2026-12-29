//go:build !aboxtesthooks

package apply

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A release reads none of the installer's variables from its environment: only the bootstrap's ABOX_SRC (SourceTree),
// and no seed beyond what the installer passes.
func TestAReleaseReadsNoInstallerVariable(t *testing.T) {
	env := map[string]string{"ABOX_SRC": "/x", "ABOX_SEED_CONFIG": `{"model":"groq/y"}`, "ABOX_SERVER_READY_TIMEOUT": "0"}
	getenv := func(k string) string { return env[k] }
	p := box.Paths{Tree: "/opt/abox", ConfigDeployed: "/nonexistent/config.json"}
	b := New(context.Background(), sys.Session{Getenv: getenv, FS: sys.OSFS{}}, p, false)
	if b.Src != p.Tree {
		t.Errorf("Src = %q, want the box's tree %q", b.Src, p.Tree)
	}
	if got := SourceTree(getenv, p); got != "/x" {
		t.Errorf("SourceTree = %q, want the bootstrap's /x", got)
	}
	if m, _ := box.FieldOf(box.FieldOf(ProviderConfig(sys.OSFS{}, getenv, p, nil, nil), "opencode"), "model").(string); m != "" {
		t.Errorf("a release seeded the model %q from ABOX_SEED_CONFIG", m)
	}
}
