//go:build !aboxtesthooks

package box

import "testing"

// A release reads no path override: ABOX_ROOT, ABOX_ETC and the others give the box's own paths.
func TestAReleaseIgnoresThePathOverrides(t *testing.T) {
	p := resolve(t, map[string]string{"ABOX_ROOT": "/tmp/r", "ABOX_ETC": "/x/etc", "ABOX_TREE": "/x/tree", "ABOX_WEB_PORT": "1"}, nil)
	if p != resolve(t, nil, nil) || p.Etc != "/etc/abox" || p.Tree != "/opt/abox" || p.WebPort != 49381 {
		t.Errorf("%+v", p)
	}
}
