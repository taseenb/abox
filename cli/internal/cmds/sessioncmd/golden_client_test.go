package sessioncmd

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// muxPath: ssh's connection-sharing socket (its name a hash the client keeps), not the session's.
var muxPath = regexp.MustCompile(`ControlPath=<RUNTIME>/\S+`)

// The client's side of the person's sessions: the commands a client runs for each harness's verb, and what
// session.prefs reads on its standard input: OpenCode's tui.json carried from the client, Claude Code's identity alone.
func TestGoldenTheClientCarriesTheTUIPrefsThenOpensTheSessionOverSSH(t *testing.T) {
	w := newSSHWorld(t)
	w.tui(t, `{"theme":"tokyonight"}`)
	w.run(t, "opencode", "acme/web", "-c")
	w.run(t, "claude", "shop")
	var b strings.Builder
	for i, c := range w.h.Runner.Recorded() {
		fmt.Fprintf(&b, "\n## command %d\n%s", i+1, commandText(c.Cmd))
	}
	var prefs []string
	for _, line := range w.prefs {
		prefs = append(prefs, strings.TrimSpace(line))
	}
	section(&b, "session.prefs's standard input", prefs)
	out := b.String()
	for ph, dir := range map[string]string{"<CONFIG>": w.h.Env.Getenv("XDG_CONFIG_HOME"),
		"<RUNTIME>": w.h.Env.Getenv("XDG_RUNTIME_DIR"), "<HOME>": w.home} {
		out = strings.ReplaceAll(out, dir, ph)
	}
	out = muxPath.ReplaceAllString(out, "ControlPath=<RUNTIME>/<MUX>")
	if tmp := os.TempDir(); strings.Contains(out, tmp) {
		t.Errorf("a temporary path is in the golden: %s", tmp)
	}
	goldenSession(t, "client-prefs-then-session.golden", out)
}
