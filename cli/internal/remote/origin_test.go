package remote

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

type origin struct{ asked []string }

func (o *origin) ToBox(s sys.Session, verb []string, box string, tty bool) ([]string, sys.Session, func()) {
	o.asked = append(o.asked, fmt.Sprintf("%s %s %v", strings.Join(verb, " "), box, tty))
	s.Out = &bytes.Buffer{}
	return []string{"-v", "--client-box=" + box}, s, func() { o.asked = append(o.asked, "done") }
}

// A request's origin puts its options before the verb, once, and shows the answer in its session; the box has a terminal
// only in an interactive request with one. A program, or a request with no origin, is left as it is.
func TestARequestsOriginPutsItsOptionsBeforeTheVerb(t *testing.T) {
	b := Box{Name: "prod", Dest: "admin@box"}
	o := &origin{}
	var out bytes.Buffer
	s := sys.Session{Out: &out}
	for _, c := range []struct {
		req   Request
		words string
		asked string
	}{
		{Request{From: o, Box: b, Verb: []string{"config", "state"}, Mode: ModeDecode}, "-v --client-box=prod config state --json",
			"config state prod false"},
		{Request{From: o, Box: b, Verb: []string{"ext", "add"}, Args: []string{"x"}, Mode: ModeInteractive}, "-v --client-box=prod ext add x",
			"ext add prod true"},
		{Request{From: o, Box: b, Verb: []string{"ext", "add"}, Mode: ModeInteractive, NoTerminal: true}, "-v --client-box=prod ext add",
			"ext add prod false"},
		{Request{Box: b, Verb: []string{"status"}, Mode: ModePassthrough}, "status", ""},
		{Request{From: o, Box: b, Program: []string{"bash", "install.sh"}, Args: []string{"--check"}}, "bash install.sh --check", ""},
	} {
		o.asked = nil
		req, shown, done := c.req.fromOrigin(s)
		done()
		asked := ""
		if len(o.asked) > 0 {
			asked = o.asked[0]
			if shown.Out == s.Out || len(o.asked) != 2 || o.asked[1] != "done" {
				t.Errorf("%s: the origin's session is not the one shown, or not ended: %v", c.words, o.asked)
			}
		}
		if got := strings.Join(req.words(), " "); got != c.words || asked != c.asked {
			t.Errorf("got %q (asked %q), want %q (%q)", got, asked, c.words, c.asked)
		}
	}
}
