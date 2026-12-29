package box_test

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func TestTheAdminUsersRule(t *testing.T) {
	deployed := []byte(`{"admin_user":"alice"}`)
	current := func() string { return "me" }
	for _, c := range []struct {
		vars     map[string]string
		root     bool
		manifest []byte
		deployed []byte
		want     string
	}{
		{map[string]string{"ABOX_ADMIN_USER": "set"}, true, nil, deployed, "set"},
		{map[string]string{"SUDO_USER": "bob"}, false, nil, deployed, "me"},
		{map[string]string{"SUDO_USER": "bob"}, true, nil, deployed, "bob"},
		{map[string]string{"SUDO_USER": "root"}, true, nil, deployed, "alice"},
		{map[string]string{}, true, nil, deployed, "alice"},
		{map[string]string{}, true, nil, nil, ""},
		{map[string]string{}, true, nil, []byte(`{"admin_user":5}`), ""},
		{map[string]string{}, true, nil, []byte(`not json`), ""},
		// the manifest's admin (the helper has no SUDO_USER): before the deployed config's, after SUDO_USER
		{map[string]string{}, true, []byte(`{"admin":{"name":"carol","home":"/home/carol"}}`), deployed, "carol"},
		{map[string]string{"SUDO_USER": "bob"}, true, []byte(`{"admin":{"name":"carol"}}`), deployed, "bob"},
		{map[string]string{}, true, []byte(`{"admin":{"name":"root"}}`), deployed, "alice"},
		{map[string]string{}, true, []byte(`{"admin":{}}`), nil, ""},
	} {
		got := box.AdminUser(func(k string) string { return c.vars[k] }, c.root, func() []byte { return c.manifest }, func() []byte { return c.deployed }, current)
		if got != c.want {
			t.Errorf("%v root=%v %s: %q, want %q", c.vars, c.root, c.deployed, got, c.want)
		}
	}
}
