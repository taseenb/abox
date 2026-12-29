package creds

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// An extension's model makes it a user of its provider's key: provider list says so, provider logout refuses.
func TestAnExtensionsModelIsAUserOfItsProvidersKey(t *testing.T) {
	w := newBox(t)
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(w.root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/abox/instance.json", `{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"notes": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "installed",
    "manifest": {"id": "notes", "version": "1.0.0", "name": "Notes", "description": "d",
      "options": {"llm": {"type": "object", "description": "d", "required": ["provider", "model"], "properties": {
        "provider": {"type": "string", "format": "provider-id", "description": "d"}, "model": {"type": "string", "description": "d"}}}},
      "models": {"llm": {"option": "llm", "apis": ["openai"]}}}}}}`)
	write("etc/abox/config.json", `{
	  "schema_version": 4,
	  "providers": {
	    "deep": {
	      "env": [
	        "DEEP_KEY"
	      ],
	      "settings": {
	        "baseURL": "https://deep.test/v1"
	      }
	    },
	    "mine": {
	      "env": [
	        "MINE_KEY"
	      ],
	      "settings": {
	        "baseURL": "https://mine.test/v1"
	      }
	    }
	  },
	  "extensions": {
	    "notes": {
	      "llm": {
	        "provider": "mine",
	        "model": "m1"
	      }
	    },
	    "opencode": {
	      "models": {
	        "default": "deep/flash"
	      }
	    }
	  }
	}`)
	write("etc/credstore.encrypted/"+box.CredentialFile("provider_mine"), "sealed\n")
	code, out, errOut := w.run("provider", "list")
	if code != 0 || !strings.Contains(out, "  mine                   key sealed   Notes ") {
		t.Errorf("provider list: %d %q %q", code, out, errOut)
	}
	code, _, errOut = w.run("provider", "logout", "mine")
	if code != 1 || !strings.Contains(errOut, "provider mine is still used by Notes.") {
		t.Errorf("provider logout: %d %q", code, errOut)
	}
	if _, err := os.Stat(w.cred(box.CredentialFile("provider_mine"))); err != nil {
		t.Errorf("the key was removed: %v", err)
	}
}

// Claude's Anthropic models run on the key or the sign-in: the key may go, and Claude runs on its sign-in (no owners
// asked).
func TestClaudeAgentsKeyCanGoForTheSignIn(t *testing.T) {
	w := newBox(t)
	path := filepath.Join(w.root, "etc/abox/config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"schema_version": 4, "extensions": {"claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5",
	  "roles": {"builder": "anthropic/claude-opus-5-5"}}}}}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(w.cred(box.CredentialFile("provider_anthropic"))), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.cred(box.CredentialFile("provider_anthropic")), []byte("sealed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("provider", "logout", "anthropic")
	_, statErr := os.Stat(w.cred(box.CredentialFile("provider_anthropic")))
	if code != 0 || !strings.Contains(out, "sign-in") || strings.Contains(out+errOut, "owners") || !os.IsNotExist(statErr) {
		t.Errorf("%d %q %q %v", code, out, errOut, statErr)
	}
}
