package life

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// A credential its extension's op sets is sealed with that op's command (its word's verb, as GitHub's manifest declares
// them); one the options leave unused is not named.
func TestTheSealHintNamesTheOpsCommand(t *testing.T) {
	m := &ext.Manifest{ID: "github", Credentials: map[string]ext.Credential{
		"github_token":   {Supplied: true, SetBy: "set_token", When: map[string]string{"auth": "token"}},
		"github_app_key": {Supplied: true, SetBy: "set_app", When: map[string]string{"auth": "app"}},
	}, Commands: &ext.Commands{Word: "github", Verbs: map[string]ext.Verb{"app": {Op: "set_app"}, "token": {Op: "set_token"}}}}
	for _, c := range []struct {
		auth, short, hint string
	}{
		{"app", "sudo abox github app", "sudo abox github app"},
		{"token", "sudo abox github token", "sudo abox github token"},
	} {
		options := map[string]any{"auth": c.auth}
		if got := sealShort(m, options); got != c.short {
			t.Errorf("auth %s: sealShort %q, want %q", c.auth, got, c.short)
		}
		if got := sealHint(m, options); got != c.hint {
			t.Errorf("auth %s: sealHint %q, want %q", c.auth, got, c.hint)
		}
	}
	forge := &ext.Manifest{ID: "forge", Credentials: map[string]ext.Credential{
		"forge_key": {Supplied: true}, "forge_token": {Supplied: true}, "forge_app": {Supplied: true, SetBy: "set_app"},
	}}
	if got := sealShort(forge, nil); got != "sudo abox ext op forge set_app (or sudo abox auth set forge_key, sudo abox auth set forge_token)" {
		t.Errorf("forge: sealShort %q", got)
	}
}
