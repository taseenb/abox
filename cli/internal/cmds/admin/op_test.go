package admin_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/admin"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testkey"
)

func opBox(t *testing.T) (*clitest.Harness, *cli.Registry, string) {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	reg := cli.NewRegistry()
	admin.Register(reg)
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "SUDO_USER": "tester"})
	h.Env.IsRoot = func() bool { return true }
	return h, reg, root
}

func op(t *testing.T, h *clitest.Harness, reg *cli.Registry, name, args string) (int, string) {
	t.Helper()
	h.Out.Reset()
	h.Err.Reset()
	h.Env.In = strings.NewReader(args)
	code := h.Run(reg, "admin", "op", name)
	out := h.Out.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("not one line: %q (exit %d, %s)", out, code, h.Err.String())
	}
	return code, strings.TrimSuffix(out, "\n")
}

func TestInternalOpRunsTheOperationAsTheCLI(t *testing.T) {
	h, reg, root := opBox(t)
	paused := filepath.Join(root, "etc", "abox", "STANDBY")
	code, got := op(t, h, reg, "standby.on", "{}\n")
	if code != 0 || !regexp.MustCompile(`^\{"id":"","ok":true,"result":\{"standby":true,"file":"`+regexp.QuoteMeta(paused)+`","since":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"\}\}$`).MatchString(got) {
		t.Fatalf("exit %d: %s", code, got)
	}
	if _, err := os.Stat(paused); err != nil {
		t.Errorf("not paused: %v", err)
	}
	audit, err := os.ReadFile(filepath.Join(root, "var", "log", "abox", "admin.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Op, Via, Outcome string
		Actor            map[string]string
	}
	if err := json.Unmarshal(audit, &entry); err != nil {
		t.Fatalf("%q %v", audit, err)
	}
	if entry.Op != "standby.on" || entry.Via != "cli" || entry.Outcome != "ok" || entry.Actor["user"] != "tester" {
		t.Errorf("%+v", entry)
	}
}

// A refusal never repeats what was sent.
func TestInternalOpRefusals(t *testing.T) {
	for _, tc := range []struct{ name, op, args, want string }{
		{"an unknown operation", "NEVERECHOED", "{}\n", `{"id":"","ok":false,"error":{"kind":"bad-request","detail":"no operation NEVERECHOED"}}`},
		{"a test operation", "test.sensitive", "{}\n", `{"id":"","ok":false,"error":{"kind":"bad-request","detail":"no operation test.sensitive"}}`},
		{"the callback operation", "github_app.convert", `{"code":"NEVERECHOED","state":"NEVERECHOED"}` + "\n",
			`{"id":"","ok":false,"error":{"kind":"bad-request","detail":"no operation github_app.convert"}}`},
		{"no line", "standby.on", "{}", `{"id":"","ok":false,"error":{"kind":"bad-request","detail":"no request line"}}`},
		{"arguments that do not fit", "standby.on", `{"NEVERECHOED":1}` + "\n", `{"id":"","ok":false,"error":{"kind":"bad-request","detail":"the arguments do not fit: an unknown field"}}`},
		{"a run not in flight", "stop", `{"run":"r9"}` + "\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, reg, _ := opBox(t)
			code, got := op(t, h, reg, tc.op, tc.args)
			if code != 1 {
				t.Errorf("exit %d", code)
			}
			if tc.want != "" && got != tc.want {
				t.Errorf("%s", got)
			}
			if !strings.Contains(got, `"ok":false`) {
				t.Errorf("%s", got)
			}
			if strings.Contains(h.Err.String(), "NEVERECHOED") || (tc.op != "NEVERECHOED" && strings.Contains(got, "NEVERECHOED")) {
				t.Errorf("the request's text was repeated: %s %s", got, h.Err.String())
			}
		})
	}
}

func TestInternalOpNeedsRoot(t *testing.T) {
	h, reg, root := opBox(t)
	h.Env.IsRoot = func() bool { return false }
	h.Env.Getenv = func(k string) string {
		return map[string]string{"ABOX_ROOT": root, "SUDO_USER": "tester"}[k] // not the test mode, which stands for root
	}
	h.Env.In = strings.NewReader("{}\n")
	if code := h.Run(reg, "admin", "op", "standby.on"); code == 0 || h.Out.String() != "" {
		t.Errorf("exit %d %q", code, h.Out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err == nil {
		t.Error("paused without root")
	}
}

func TestInternalOpSealsAKeyWithoutSayingIt(t *testing.T) {
	h, reg, root := opBox(t)
	key := testkey.Of("openai", "S3fixtureKey012345")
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
	h.Prompt.Fail = errors.New("the verb asked")
	code, got := op(t, h, reg, "provider.login", `{"id":"acme","key":"`+key+`","test":false}`+"\n")
	if code != 0 || got != `{"id":"","ok":true,"result":{"sealed":true,"applied":false,"restarted":[]}}` {
		t.Fatalf("exit %d: %s", code, got)
	}
	for _, c := range h.Runner.Recorded() {
		if strings.HasPrefix(c.Cmd.Describe(), "systemd-creds encrypt") {
			sealed = c.Stdin.Text()
		}
	}
	if sealed != key {
		t.Errorf("sealed %q", sealed)
	}
	if strings.Contains(h.Out.String()+h.Err.String(), key) {
		t.Error("the key was said")
	}
}

// Writes to a gone client's pipes fail instead of killing the operation, so it ends and is audited.
func TestAnOperationOutlivesTheClientThatRanIt(t *testing.T) {
	if dir := os.Getenv("ABOX_TEST_OP_CHILD"); dir != "" {
		h, reg, root := opBox(t)
		h.Env.Out, h.Env.Err = os.Stdout, os.Stderr
		h.Env.In = strings.NewReader("{}\n")
		code := h.Run(reg, "admin", "op", "standby.on")
		audit, _ := os.ReadFile(filepath.Join(root, "var", "log", "abox", "admin.jsonl"))
		_ = os.WriteFile(filepath.Join(dir, "survived"), append([]byte(strconv.Itoa(code)+"\n"), audit...), 0o600)
		return
	}
	dir := t.TempDir()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestAnOperationOutlivesTheClientThatRanIt$")
	child.Env = append(os.Environ(), "ABOX_TEST_OP_CHILD="+dir)
	child.Stdout, child.Stderr = w, w
	_ = child.Run() // its own end (the test framework's last line) may still meet the closed pipe
	_ = w.Close()
	got, err := os.ReadFile(filepath.Join(dir, "survived"))
	if err != nil {
		t.Fatalf("the operation was killed by its write to the closed pipe: %v", err)
	}
	if !strings.Contains(string(got), `"op":"standby.on"`) || !strings.Contains(string(got), `"outcome":"ok"`) {
		t.Errorf("not audited: %s", got)
	}
}

// --ask: a client applying an answer's proposal; the audit line says via "ask", the admin still its actor. Only an
// operation a proposal may name takes it: pause is refused, unrun, its refusal audited so.
func TestInternalOpAppliesAProposalViaAsk(t *testing.T) {
	h, reg, root := opBox(t)
	h.Out.Reset()
	h.Env.In = strings.NewReader("{}\n")
	if code := h.Run(reg, "admin", "op", "--ask", "standby.on"); code != 1 || !strings.Contains(h.Out.String(), `"detail":"standby.on is not a change an answer may propose"`) {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	audit, err := os.ReadFile(filepath.Join(root, "var", "log", "abox", "admin.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Op, Via, Outcome string
		Actor            map[string]string
	}
	if err := json.Unmarshal(audit, &entry); err != nil || entry.Op != "standby.on" || entry.Via != "ask" || entry.Outcome != "refused" || entry.Actor["user"] != "tester" {
		t.Fatalf("%s %v", audit, err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); !os.IsNotExist(err) {
		t.Errorf("paused: %v", err)
	}
}
