package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// A box answers when an SSH server speaks on the address that ssh itself would use. Nothing logs in.
func TestReachAllAsksEachBoxsAddressAndLogsInNowhere(t *testing.T) {
	r := newRig(nil)
	config := map[string]string{
		"on.example":     "user tester\nhostname 10.0.0.1\nport 2222\n",
		"silent.example": "hostname 10.0.0.2\nport 22\n",
		"other.example":  "hostname 10.0.0.3\nport 22\n",
		"jump.example":   "hostname 10.0.0.4\nport 22\nproxyjump gate\n",
		"proxy.example":  "hostname 10.0.0.5\nport 22\nproxycommand nc %h %p\n",
		"none.example":   "hostname fe80::1\nport 22\nproxycommand none\n",
	}
	var boxes []Box
	for host, says := range config {
		r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && c.Args[0] == "-G" && c.Args[len(c.Args)-1] == host }).Prints(says)
		boxes = append(boxes, Box{Name: strings.TrimSuffix(host, ".example"), Dest: host})
	}
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Args[len(c.Args)-1] == "broken.example" }).Exits(255)
	boxes = append(boxes, Box{Name: "broken", Dest: "broken.example"})
	r.sess.Net = &systest.FakeNet{Hellos: map[string]string{"10.0.0.1:2222": "SSH-2.0-OpenSSH_9.6", "10.0.0.3:22": "HTTP/1.1 400", "[fe80::1]:22": "SSH-2.0-x"}}
	got := ReachAll(context.Background(), r.sess, boxes)
	want := map[string]Reach{"on": ReachYes, "silent": ReachNo, "other": ReachNo, "jump": ReachUnknown, "proxy": ReachUnknown, "none": ReachYes, "broken": ReachUnknown}
	for name, reach := range want {
		if got[name] != reach {
			t.Errorf("%s: %v, want %v", name, got[name], reach)
		}
	}
	if calls := r.runner.Calls(); len(got) != len(want) || len(calls) != len(want) {
		t.Fatalf("%v, one question of ssh's configuration for each box: %v", got, calls)
	}
}

// Where a box is: what its person wrote, else by the address that ssh connects to, and nothing where ssh goes through another host.
func TestPlaceOfIsWhatThePersonSaidElseTheAddress(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && c.Args[len(c.Args)-1] == "vm.example" }).Prints("hostname 192.0.2.4\nport 22\n")
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && c.Args[len(c.Args)-1] == "jump.example" }).Prints("hostname 192.0.2.4\nport 22\nproxyjump gate\n")
	r.sess.Net = &systest.FakeNet{Places: map[string]string{"192.0.2.4": sys.WhereHere}}
	for _, c := range []struct{ dest, says, want string }{
		{"vm.example", "", sys.WhereHere},
		{"vm.example", sys.WhereCloud, sys.WhereCloud},
		{"vm.example", "the moon", sys.WhereHere},
		{"jump.example", "", ""},
		{"jump.example", sys.WhereNetwork, sys.WhereNetwork},
	} {
		if got := PlaceOf(context.Background(), r.sess, Box{Name: "a", Dest: c.dest, Place: c.says}); got != c.want {
			t.Errorf("%s, said %q: %q, want %q", c.dest, c.says, got, c.want)
		}
	}
}

func TestPurgeKeptDeletesOneBoxsFolderAndNothingElse(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".abox", "state")
	for _, dir := range []string{"vm", "old", "Not-A-Box"} {
		if err := os.MkdirAll(filepath.Join(state, dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, dir, "config.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(state, "vm"), filepath.Join(state, "linked")); err != nil {
		t.Fatal(err)
	}
	s := newRig(nil).sess
	s.FS = sys.OSFS{NoSync: true}
	s.Getenv = func(k string) string { return map[string]string{"HOME": home, "XDG_RUNTIME_DIR": t.TempDir()}[k] }
	if got := strings.Join(Kept(s), " "); got != "old vm" {
		t.Fatalf("kept %q", got)
	}
	for _, name := range []string{"..", "", "../..", "a/b", "Not-A-Box", "linked"} {
		if _, err := PurgeKept(s, name); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	if deleted, err := PurgeKept(s, "old"); err != nil || !deleted {
		t.Fatal(deleted, err)
	}
	if deleted, err := PurgeKept(s, "old"); err != nil || deleted {
		t.Fatalf("nothing is left the second time: %v %v", deleted, err)
	}
	if got := strings.Join(Kept(s), " "); got != "vm" {
		t.Fatalf("kept %q", got)
	}
	if _, err := os.Stat(filepath.Join(state, "vm", "config.json")); err != nil {
		t.Fatal(err)
	}
}

// A long command changes the registry as it is now, not as it was when the command began.
func TestChangeKeepsWhatAnotherTerminalAdded(t *testing.T) {
	cfg := t.TempDir()
	res := NewResolver(sys.OSFS{NoSync: true}, func(k string) string { return map[string]string{"XDG_CONFIG_HOME": cfg}[k] })
	add := func(r *Registry, name string) error { return r.Add(Box{Name: name, Dest: name + ".example"}, nil) }
	if err := res.Change(func(r *Registry) error { return errors.Join(add(r, "one"), add(r, "two")) }); err != nil {
		t.Fatal(err)
	}
	before, _ := res.Registry()
	other, err := Load(sys.OSFS{NoSync: true}, before.Path())
	if err != nil || add(other, "three") != nil || other.Save() != nil {
		t.Fatal(err)
	}
	if err := res.Change(func(r *Registry) error { return r.Remove("one") }); err != nil {
		t.Fatal(err)
	}
	if names, _ := res.Names(); strings.Join(names, " ") != "three two" {
		t.Fatalf("%v", names)
	}
	if len(before.Boxes()) != 2 {
		t.Fatal("a registry that somebody reads was written to")
	}
	if err := res.Change(func(r *Registry) error { return r.Remove("nope") }); err == nil {
		t.Fatal("a change that failed says so")
	}
	if names, _ := res.Names(); len(names) != 2 {
		t.Fatalf("a change that failed changes nothing: %v", names)
	}
}
