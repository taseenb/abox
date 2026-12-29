//go:build aboxtesthooks

package ops

import (
	"context"
	"flag"
	"os"
	"strings"
	"time"
)

// ProposalFlags: each proposal verb's words and the flags a proposal of it may carry (cmds/askcmd's test holds them to
// the verbs').
func ProposalFlags() map[string][]string {
	out := map[string][]string{}
	for _, v := range proposalVerbs {
		fs := flag.NewFlagSet(strings.Join(v.path, " "), flag.ContinueOnError)
		v.declare(fs)
		names := []string{}
		fs.VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })
		out[strings.Join(v.path, " ")] = names
	}
	return out
}

// test.sensitive is the test build's sensitive operation; a release has none.
func init() {
	register(&Op{Name: "test.sensitive", Root: true, Sensitive: true, Timeout: 10 * time.Second, Decode: strict[NoArgs],
		Run: typed(func(context.Context, Deps, NoArgs) (map[string]bool, error) {
			return map[string]bool{"fresh": true}, nil
		})})
}

// ABOX_TEST_CONTROL_SOCKET points the test build's task ops at another control socket: the runner's
// tests name a missing one (runner/test/isolate-host.ts), so a test on a box never reaches the box's own agentd. A
// release dials box.ControlSocket alone.
func init() {
	if socket := os.Getenv("ABOX_TEST_CONTROL_SOCKET"); socket != "" {
		controlSocket = socket
	}
}

// SetControlSocket points the task ops at a test's socket; the returned func puts it back.
func SetControlSocket(path string) func() {
	old := controlSocket
	controlSocket = path
	return func() { controlSocket = old }
}
