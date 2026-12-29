package admin_test

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/admin"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testkey"
)

func helper(t *testing.T) (*clitest.Harness, *cli.Registry, string) {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	reg := cli.NewRegistry()
	admin.Register(reg)
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.PeerUnit = func(io.Reader) (string, error) { return "abox-web.service", nil }
	return h, reg, root
}

func line(op, args string, loginAgo time.Duration) string {
	return `{"v":1,"id":"0123456789abcdef","op":"` + op + `","args":` + args + `,"actor":{"session":"89abcdef","login_at":"` +
		clitest.Now.Add(-loginAgo).Format(time.RFC3339) + `"}}`
}

func ask(t *testing.T, h *clitest.Harness, reg *cli.Registry, request string) string {
	t.Helper()
	h.Env.In = strings.NewReader(request)
	if code := h.Run(reg, "admin", "serve"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	out := h.Out.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("not one line: %q", out)
	}
	return strings.TrimSuffix(out, "\n")
}

func TestServeRefusals(t *testing.T) {
	const notWeb = `{"id":"","ok":false,"error":{"kind":"refused","detail":"only the web server may ask"}}`
	for _, tc := range []struct {
		name, request string
		setup         func(*clitest.Harness)
		want, journal string
	}{
		{"agentd", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) {
			h.Env.PeerUnit = func(io.Reader) (string, error) { return "abox-agentd.service", nil }
		}, notWeb, `admin serve: refused a request from "abox-agentd.service"`},
		{"an agent", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) {
			h.Env.PeerUnit = func(io.Reader) (string, error) { return "abox-opencode.service", nil }
		}, notWeb, `admin serve: refused a request from "abox-opencode.service"`},
		{"a login shell", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) {
			h.Env.PeerUnit = func(io.Reader) (string, error) { return "", nil }
		}, notWeb, `admin serve: refused a request from ""`},
		{"a peer error", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) {
			h.Env.PeerUnit = func(io.Reader) (string, error) { return "", errors.New("not a socket") }
		}, notWeb, `admin serve: refused a request from ""`},
		{"no peer seam", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) { h.Env.PeerUnit = nil },
			`{"id":"","ok":false,"error":{"kind":"refused","detail":"the caller cannot be told"}}`, ""},
		{"a terminal", line("standby.on", "{}", time.Minute) + "\n", func(h *clitest.Harness) { h.Env.OutTTY = true },
			`{"id":"","ok":false,"error":{"kind":"refused","detail":"standard output is a terminal"}}`, ""},
		{"a long line", `{"pad":"` + strings.Repeat("x", 2<<20) + "\"}\n", nil,
			`{"id":"","ok":false,"error":{"kind":"bad-request","detail":"the request is too long"}}`, ""},
		{"no line feed", line("standby.on", "{}", time.Minute), nil,
			`{"id":"","ok":false,"error":{"kind":"bad-request","detail":"no request line"}}`, ""},
		{"malformed", "NEVERECHOED\n", nil,
			`{"id":"","ok":false,"error":{"kind":"bad-request","detail":"the request is not one JSON object of the helper's fields"}}`, ""},
		{"an unknown operation", line("NEVERECHOED", "{}", time.Minute) + "\n", nil,
			`{"id":"0123456789abcdef","ok":false,"error":{"kind":"refused","detail":"no such operation"}}`, ""},
		{"a command's operation", line("session.push", `{"unit":"NEVERECHOED"}`, time.Minute) + "\n", nil,
			`{"id":"0123456789abcdef","ok":false,"error":{"kind":"refused","detail":"no such operation"}}`, ""},
		{"arguments that do not fit", line("standby.on", `{"NEVERECHOED":1}`, time.Minute) + "\n", nil,
			`{"id":"0123456789abcdef","ok":false,"error":{"kind":"bad-request","detail":"the arguments do not fit: an unknown field"}}`,
			"admin serve: standby.on 0123456789abcdef for session 89abcdef"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, reg, root := helper(t)
			if tc.setup != nil {
				tc.setup(h)
			}
			if got := ask(t, h, reg, tc.request); got != tc.want {
				t.Errorf("%s", got)
			}
			if journal := strings.TrimSuffix(h.Err.String(), "\n"); journal != tc.journal {
				t.Errorf("the journal: %q", journal)
			}
			if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err == nil {
				t.Error("the box was paused")
			}
			if strings.Contains(h.Out.String()+h.Err.String(), "NEVERECHOED") {
				t.Error("the request's text was repeated")
			}
			if len(h.Runner.Calls()) != 0 {
				t.Errorf("ran %q", h.Runner.Calls())
			}
		})
	}
}

// Runs as the web session (audited with it, never a user); a second line is never read.
func TestServeAnswersOneRequest(t *testing.T) {
	h, reg, root := helper(t)
	got := ask(t, h, reg, line("standby.on", "{}", 2*time.Hour)+"\n"+line("standby.off", "{}", time.Minute)+"\n")
	paused := filepath.Join(root, "etc", "abox", "STANDBY")
	if !regexp.MustCompile(`^\{"id":"0123456789abcdef","ok":true,"result":\{"standby":true,"file":"` + regexp.QuoteMeta(paused) + `","since":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"\}\}$`).MatchString(got) {
		t.Fatalf("%s", got)
	}
	if _, err := os.Stat(paused); err != nil {
		t.Errorf("not paused: %v", err)
	}
	if journal := h.Err.String(); journal != "admin serve: standby.on 0123456789abcdef for session 89abcdef\n" {
		t.Errorf("the journal: %q", journal)
	}
	audit, err := os.ReadFile(filepath.Join(root, "var", "log", "abox", "admin.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		ID, Op, Via, Outcome string
		Actor                map[string]string
	}
	if err := json.Unmarshal(audit, &entry); err != nil || strings.Count(string(audit), "\n") != 1 {
		t.Fatalf("%q %v", audit, err)
	}
	if entry.ID != "0123456789abcdef" || entry.Op != "standby.on" || entry.Via != "web" || entry.Outcome != "ok" ||
		entry.Actor["session"] != "89abcdef" || entry.Actor["user"] != "" {
		t.Errorf("%+v", entry)
	}
}

func TestServeTakesNoArguments(t *testing.T) {
	h, reg, _ := helper(t)
	if code := h.Run(reg, "admin", "serve", "standby.on"); code != 2 || h.Out.String() != "" {
		t.Errorf("exit %d %q %q", code, h.Out.String(), h.Err.String())
	}
}

func TestServeSealsAProvidersKeyAndSaysOnlyTheAnswer(t *testing.T) {
	h, reg, root := helper(t)
	key := testkey.Of("openai", "S1fixtureKey012345")
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"),
		[]byte(`{"providers": {"acme": {"env": ["ACME_API_KEY"]}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var sealed string
	h.Runner.On("systemd-creds", "has-tpm2").Exits(1)
	h.Runner.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	h.Runner.On("systemctl").Exits(1)
	h.Prompt.Fail = errors.New("the helper asked")
	got := ask(t, h, reg, line("provider.login", `{"id":"acme","key":"`+key+`","test":false}`, time.Minute)+"\n")
	if got != `{"id":"0123456789abcdef","ok":true,"result":{"sealed":true,"applied":false,"restarted":[]}}` {
		t.Fatalf("%s", got)
	}
	for _, c := range h.Runner.Recorded() {
		if strings.HasPrefix(c.Cmd.Describe(), "systemd-creds encrypt") {
			sealed = c.Stdin.Text()
		}
	}
	if sealed != key {
		t.Errorf("sealed %d bytes, not the key", len(sealed))
	}
	if journal := h.Err.String(); journal != "admin serve: provider.login 0123456789abcdef for session 89abcdef\n" {
		t.Errorf("the journal: %q", journal)
	}
	if strings.Contains(h.Out.String()+h.Err.String(), "S1fixture") {
		t.Error("the key was repeated")
	}
}

type writeFails struct{ err error }

func (w writeFails) Write([]byte) (int, error) { return 0, w.err }

// Exit 0, so no failed abox-admin@ unit is left for the doctor.
func TestACallerGoneBeforeItsAnswerEndsCleanly(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{"EPIPE", &fs.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}, 0},
		{"ECONNRESET", &fs.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.ECONNRESET}, 0},
		{"no space", &fs.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.ENOSPC}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, reg, _ := helper(t)
			h.Env.PeerUnit = func(io.Reader) (string, error) { return "", nil }
			h.Env.In = strings.NewReader(line("standby.on", "{}", time.Minute) + "\n")
			h.Env.Out = writeFails{tc.err}
			if code := h.Run(reg, "admin", "serve"); code != tc.code {
				t.Fatalf("exit %d, want %d: %s", code, tc.code, h.Err.String())
			}
			journal := h.Err.String()
			if !strings.Contains(journal, `admin serve: refused a request from ""`) {
				t.Errorf("the journal: %q", journal)
			}
			if gone := strings.Contains(journal, "admin serve: the caller went before its answer"); gone != (tc.code == 0) {
				t.Errorf("the journal: %q", journal)
			}
		})
	}
}
