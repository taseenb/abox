//go:build aboxtesthooks

package box

import (
	"strings"
	"testing"
)

// The overrides: only the test build reads them (paths_release_test.go).
func TestRootPrefixesTheWholeTree(t *testing.T) {
	p := resolve(t, map[string]string{"ABOX_ROOT": "/tmp/r"}, nil)
	for _, got := range []string{p.Tree, p.Etc, p.Instance, p.StateDir, p.Credstore, p.Systemd, p.LocalBin, p.Home, p.LogDir} {
		if !strings.HasPrefix(got, "/tmp/r/") {
			t.Errorf("%q is not under the root", got)
		}
	}
}

func TestAnOverrideOfAParentCarriesToWhatDependsOnIt(t *testing.T) {
	p := resolve(t, map[string]string{"ABOX_ETC": "/x/etc", "ABOX_STATE_DIR": "/x/state", "ABOX_HOME": "/h/me"}, nil)
	for name, got := range map[string][2]string{
		"Instance":       {p.Instance, "/x/etc/instance.json"},
		"ConfigDeployed": {p.ConfigDeployed, "/x/etc/config.json"},
		"Paused":         {p.Paused, "/x/etc/STANDBY"},
		"Retained":       {p.Retained, "/x/state/retained.json"},
		"Home":           {p.Home, "/h/me"},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %q, want %q", name, got[0], got[1])
		}
	}
}

func TestEmptyMeansUnsetAndDerivedValuesIgnoreTheEnvironment(t *testing.T) {
	p := resolve(t, map[string]string{"ABOX_ETC": "", "ABOX_ROOT": "", "ABOX_BIN": "/evil"}, nil)
	if p.Etc != "/etc/abox" || p.Bin != "/opt/abox/bin" {
		t.Fatalf("%q %q", p.Etc, p.Bin)
	}
}

func TestANumberThatIsNotANumberIsAnError(t *testing.T) {
	if _, err := PathsFromEnv(env(map[string]string{"ABOX_WEB_PORT": "http"}), nil); err == nil || !strings.Contains(err.Error(), "ABOX_WEB_PORT must be a number") {
		t.Fatalf("%v", err)
	}
}

func TestTheServiceAccountComesFromThePasswdDatabaseUnlessTheEnvironmentSays(t *testing.T) {
	lookup := func(name string) (Account, bool) {
		if name == "abox-2" {
			return Account{Group: "abox-2g", UID: "1002", Home: "/srv/abox-2"}, true
		}
		return Account{}, false
	}
	p := resolve(t, map[string]string{"ABOX_USER": "abox-2"}, lookup)
	if p.Group != "abox-2g" || p.UID != "1002" || p.Home != "/srv/abox-2" {
		t.Fatalf("%+v", p)
	}
	p = resolve(t, map[string]string{"ABOX_USER": "abox-2", "ABOX_HOME": "/h", "ABOX_GROUP": "g"}, lookup)
	if p.Home != "/h" || p.Group != "g" || p.UID != "1002" {
		t.Fatalf("the environment wins over passwd: %+v", p)
	}
	p = resolve(t, map[string]string{"ABOX_USER": "nobody-here", "ABOX_ROOT": "/r"}, lookup)
	if p.Group != "nobody-here" || p.Home != "/r/home/nobody-here" || p.UID != "" {
		t.Fatalf("an unknown account has the defaults: %+v", p)
	}
}
