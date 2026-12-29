package box

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func resolve(t *testing.T, m map[string]string, lookup AccountLookup) Paths {
	t.Helper()
	p, err := PathsFromEnv(env(m), lookup)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	p := resolve(t, nil, nil)
	for name, got := range map[string][2]string{
		"Tree":           {p.Tree, "/opt/abox"},
		"Bin":            {p.Bin, "/opt/abox/bin"},
		"Etc":            {p.Etc, "/etc/abox"},
		"Instance":       {p.Instance, "/etc/abox/instance.json"},
		"ConfigDeployed": {p.ConfigDeployed, "/etc/abox/config.json"},
		"Paused":         {p.Paused, "/etc/abox/STANDBY"},
		"StateDir":       {p.StateDir, "/var/lib/abox"},
		"Credstore":      {p.Credstore, "/etc/credstore.encrypted"},
		"Systemd":        {p.Systemd, "/etc/systemd/system"},
		"Home":           {p.Home, "/home/abox"},
		"Group":          {p.Group, "abox"},
		"HarnessURL":     {p.HarnessURL, "http://127.0.0.1:49380"},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %q, want %q", name, got[0], got[1])
		}
	}
	if p.WebPort != 49381 || p.HarnessPort != 49380 || p.User != "abox" || p.UID != "" {
		t.Errorf("%+v", p)
	}
}

// A quote in a value stays one word for the shell.
func TestAQuoteInAnAssignmentStaysOneWord(t *testing.T) {
	if a := (Paths{Root: "/r'x"}).Assignments(); !strings.Contains(a, "\nROOT='/r'\\''x'\n") {
		t.Errorf("%s", a)
	}
}
