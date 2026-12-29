package box

import (
	"reflect"
	"testing"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

func TestWebAccountOf(t *testing.T) {
	p := Paths{User: "abox-2"}
	if got := WebAccountOf(p, nil, nil); got != (WebAccount{User: "abox-2-web", Group: "abox-2-web"}) {
		t.Errorf("defaults: %+v", got)
	}
	lookup := func(name string) (Account, bool) {
		if name == "abox-2-web" {
			return Account{Group: "webgroup", UID: "998", Home: WebHome}, true
		}
		return Account{}, false
	}
	if got := WebAccountOf(p, nil, lookup); got != (WebAccount{User: "abox-2-web", Group: "webgroup", UID: "998"}) {
		t.Errorf("looked up: %+v", got)
	}
	env := map[string]string{WebUserEnv: " w ", WebGroupEnv: "g", WebUIDEnv: "5"}
	if !testhooks.On {
		return // a release reads no variable (accounts_release_test.go)
	}
	if got := WebAccountOf(p, func(k string) string { return env[k] }, lookup); got != (WebAccount{User: "w", Group: "g", UID: "5"}) {
		t.Errorf("environment: %+v", got)
	}
}

// Only agentd's state and trails directories change (0750); the outside catalog follows its state directory.
func TestOwnedRowsOverrideOnlyTheTwoReadDirectories(t *testing.T) {
	p := Paths{Root: "/r", User: "abox", Group: "abox", Home: "/r/home/abox", Tree: "/r/opt/abox", Bin: "/r/opt/abox/bin",
		Etc: "/r/etc/abox", Systemd: "/r/etc/systemd/system", LogDir: "/r/var/log/abox", StateDir: "/r/var/lib/abox"}
	for _, phase2 := range []bool{false, true} {
		frozen := ManifestRows(p, phase2, "adm")
		owned := OwnedRows(p, phase2, "adm")
		if len(owned) != len(frozen)+1 || owned[len(frozen)] != (ManifestRow{"/r/var/lib/abox/extensions", "root", "root", 0o700}) {
			t.Fatalf("phase2 %v: %d rows, want %d and the outside catalog: %+v", phase2, len(owned), len(frozen)+1, owned[len(owned)-1])
		}
		owned = owned[:len(frozen)]
		changed := map[string]ManifestRow{}
		for i := range owned {
			if owned[i] != frozen[i] {
				changed[owned[i].Path] = owned[i]
			}
		}
		want := map[string]ManifestRow{}
		if phase2 {
			want = map[string]ManifestRow{
				"/r/home/abox/.local/state/abox":        {"/r/home/abox/.local/state/abox", "abox", "abox", 0o750},
				"/r/home/abox/.local/state/abox/trails": {"/r/home/abox/.local/state/abox/trails", "abox", "abox", 0o750},
			}
		}
		if !reflect.DeepEqual(changed, want) {
			t.Errorf("phase2 %v: changed %+v, want %+v", phase2, changed, want)
		}
	}
}
