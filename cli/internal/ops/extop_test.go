package ops

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

func optest(t *testing.T) *ext.Manifest {
	t.Helper()
	data, err := os.ReadFile("../engine/testdata/optest/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "optest")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Every namespace of the core's catalog is reserved: the plan's list, and whatever a new operation adds.
func TestTheCoreNamespacesAreTheCatalogs(t *testing.T) {
	t.Parallel()
	got := CoreNamespaces()
	for _, ns := range []string{"audit", "auth", "backup", "catalog", "config", "doctor", "ext", "journal", "limits", "logs",
		"harness", "model", "prompts", "provider", "repos", "secret", "standby", "task"} {
		if !slices.Contains(got, ns) {
			t.Errorf("no %s in %v", ns, got)
		}
	}
	for name := range catalog {
		ns, _, _ := strings.Cut(name, ".")
		if !slices.Contains(ext.CoreNamespaces(), ns) {
			t.Errorf("%s's namespace is not reserved", name)
		}
	}
}

func decoded(t *testing.T, o ext.AdminOp, raw string) *ExtOpArgs {
	t.Helper()
	a, err := decodeExtOp(o, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return a.(*ExtOpArgs)
}

// The arguments: strictly the declared ones; a callback's are code and kept only; a hand-off's origin a loopback one.
func TestAnExtOpsArgumentsAreItsOwn(t *testing.T) {
	t.Parallel()
	m := optest(t)
	for raw, o := range map[string]ext.AdminOp{
		`{"other": "x"}`:              m.Ops["echo"],
		`{"word": "UPPER"}`:           m.Ops["echo"],
		`{"word": 3}`:                 m.Ops["echo"],
		`[1]`:                         m.Ops["echo"],
		`{"code": "c", "state": "s"}`: m.Ops["finish"],
		`{"return_origin": "https://evil.example"}`: m.Ops["begin"],
		`{"return_origin": "http://10.0.0.1:8080"}`: m.Ops["begin"],
		`{"return_origin": "http://127.0.0.1:1/x"}`: m.Ops["begin"],
	} {
		if _, err := decodeExtOp(o, json.RawMessage(raw)); err == nil || KindOf(err) != KindBadRequest {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if a := decoded(t, m.Ops["begin"], `{"return_origin": "http://127.0.0.1:8484"}`); a.Origin != "http://127.0.0.1:8484" || len(a.Values) != 0 {
		t.Errorf("begin: %+v", a)
	}
	if a := decoded(t, m.Ops["finish"], `{"code": "abc", "kept": {"owner": "me"}}`); a.Code != "abc" || string(a.Kept) != `{"owner": "me"}` {
		t.Errorf("finish: %+v", a)
	}
}

// A secret argument is never in the audit; the effects are.
func TestAnExtOpsAuditHoldsNoSecret(t *testing.T) {
	t.Parallel()
	m := optest(t)
	op := ExtOp(m, "echo", m.Ops["echo"])
	if op.Name != "optest.echo" || op.Write || !op.Root || op.Sensitive {
		t.Errorf("echo %+v", op)
	}
	a := decoded(t, m.Ops["echo"], `{"word": "hi", "token": "tok-s3cr3t"}`)
	a.sealed, a.ran = []string{"optest_key"}, true
	line, _ := json.Marshal(op.AuditArgs(a))
	if strings.Contains(string(line), "tok-s3cr3t") || strings.Contains(string(line), "token") ||
		!strings.Contains(string(line), `"word":"hi"`) || !strings.Contains(string(line), `"sealed":["optest_key"]`) ||
		!strings.Contains(string(line), `"exit":0`) {
		t.Errorf("audit %s", line)
	}
	sensitive := m.Ops["echo"]
	sensitive.Sensitive = true
	line, _ = json.Marshal(ExtOp(m, "echo", sensitive).AuditArgs(a))
	if strings.Contains(string(line), "word") || !strings.Contains(string(line), `"sealed":["optest_key"]`) {
		t.Errorf("a sensitive op's audit %s: no argument, the effects", line)
	}
	if seal := ExtOp(m, "seal", m.Ops["seal"]); !seal.Write || !seal.Sensitive {
		t.Errorf("seal %+v", seal)
	}
	if begin := ExtOp(m, "begin", m.Ops["begin"]); begin.Handoff != "optest.finish" {
		t.Errorf("begin %+v", begin)
	}
	if finish := ExtOp(m, "finish", m.Ops["finish"]); !finish.Callback || !finish.Write {
		t.Errorf("finish %+v (it seals: audited)", finish)
	}
}

// The answer: strictly its four keys, every effect one the op declares; one refusal refuses it whole.
func TestAnExtOpsAnswerIsChecked(t *testing.T) {
	t.Parallel()
	m := optest(t)
	secretArgs := decoded(t, m.Ops["seal"], `{"key": "k-s3cr3t-value"}`)
	none := &ExtOpArgs{}
	for _, c := range []struct {
		op, answer, want string
		args             *ExtOpArgs
	}{
		{"seal", `{"result": {}, "extra": 1}`, "not one JSON object", none},
		{"seal", `{"seal": {"optest_key": "v", "optest_made": "w"}, "set": {"mode": "on"}}`, "seal names optest_made", none},
		{"echo", `{"seal": {"optest_key": "v"}}`, "seal names optest_key", none},
		{"seal", `{"set": {"mode": 3}}`, "refuses the value that set gives it", none},
		{"seal", `{"set": {"mode": "maybe"}}`, "refuses the value that set gives it", none},
		{"seal", `{"set": {"other": "on"}}`, "set names other", none},
		{"seal", `{"result": {"echo": "k-s3cr3t-value"}}`, "the secret argument key", secretArgs},
		{"echo", `{"handoff": {"action": "https://forms.example/new"}}`, "declares no hand-off", none},
		{"begin", `{"handoff": {"action": "https://evil.example/new"}}`, "not a URL of the op's origins", none},
		{"begin", `{"handoff": {"action": "http://forms.example/new"}}`, "not a URL of the op's origins", none},
		{"begin", `{"handoff": {"action": "https://forms.example/new?state=abc"}}`, "must not carry a state", none},
		{"begin", `{"handoff": {"action": "https://forms.example/new", "fields": {"state": "abc"}}}`, "must not carry a state", none},
		{"begin", `{"handoff": {"action": "https://me@forms.example/new"}}`, "not a URL of the op's origins", none},
		{"seal", `{"seal": {"optest_key": ""}}`, "seal's optest_key is empty", none},
		{"seal", `{"result": {"echo": "it was k-s3cr3t-value, then"}}`, "the secret argument key", secretArgs},
		{"begin", `{"handoff": {"action": "https://forms.example/new", "keep": {"k": "` + strings.Repeat("x", ext.OpKeepMax) + `"}}}`, "keep is longer", none},
	} {
		_, err := checkAnswer(m, m.Ops[c.op], []byte(c.answer), c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %.60s: want %q, got %v", c.op, c.answer, c.want, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("the refusal echoes a value: %v", err)
		}
	}
	ans, err := checkAnswer(m, m.Ops["seal"], []byte(`{"result": {"ok": true}, "seal": {"optest_key": "v"}, "set": {"mode": "on"}}`), secretArgs)
	if err != nil || ans.Seal["optest_key"] != "v" || string(ans.Set["mode"]) != `"on"` {
		t.Fatalf("a good answer: %+v %v", ans, err)
	}
	// the op seals the secret argument it was given: its own credential may carry it, nothing else
	if ans, err := checkAnswer(m, m.Ops["seal"], []byte(`{"seal": {"optest_key": "k-s3cr3t-value"}}`), secretArgs); err != nil || ans.Seal["optest_key"] != "k-s3cr3t-value" {
		t.Errorf("a seal of the given secret: %v", err)
	}
	if _, err := checkAnswer(m, m.Ops["seal"], []byte(`{"seal": {"optest_key": "k-s3cr3t-value"}, "result": "k-s3cr3t-value"}`), secretArgs); err == nil {
		t.Error("the secret in result beside its seal was not refused")
	}
	// the secret is compared as text, whatever escapes the answer writes it with (json.Marshal's \u003c, an op's \u0061)
	escaped := decoded(t, m.Ops["seal"], `{"key": "k<&\"\\s3cr3t"}`)
	for _, answer := range []string{
		`{"result": {"echo": "k<&\"\\s3cr3t"}}`,
		`{"result": {"echo": "\u006b\u003c\u0026\"\\s3cr3t"}}`,
		`{"result": {"k<&\"\\s3cr3t": 1}}`,
	} {
		if _, err := checkAnswer(m, m.Ops["seal"], []byte(answer), escaped); err == nil || !strings.Contains(err.Error(), "the secret argument key") {
			t.Errorf("%s: want the secret refused, got %v", answer, err)
		}
	}
	// a hand-off's begin: abox adds its own state to the action; keep stays beside it
	ans, err = checkAnswer(m, m.Ops["begin"], []byte(`{"handoff": {"action": "https://forms.example/new?x=1", "fields": {"manifest": "{}"}, "keep": {"owner": "me"}}}`), none)
	if err != nil {
		t.Fatal(err)
	}
	b, err := begun(ans)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(b.PostURL)
	if u.Query().Get("state") != b.State || len(b.State) != 64 || u.Query().Get("x") != "1" || b.Fields["manifest"] != "{}" || string(b.Keep) != `{"owner": "me"}` {
		t.Errorf("begun %+v", b)
	}
}

// The CLI's --secret KEY=PATH|-: the helper reads the file or standard input itself, one line.
func TestTheCLIsSecretComesFromAFileOrStdin(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/token"
	if err := os.WriteFile(path, []byte("tok-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &flow.Env{}
	env.In = strings.NewReader("tok-from-stdin\n")
	d := Deps{S: sys.Session{FS: sys.OSFS{}}, Env: env}
	a := &ExtOpArgs{Values: map[string]any{}, SecretFiles: map[string]string{"token": path, "key": "-"}}
	if err := readSecretFiles(d, a); err != nil {
		t.Fatal(err)
	}
	if a.Values["token"] != "tok-from-file" || a.Values["key"] != "tok-from-stdin" {
		t.Errorf("values %v", a.Values)
	}
	if err := readSecretFiles(d, &ExtOpArgs{Values: map[string]any{}, SecretFiles: map[string]string{"token": path + ".missing"}}); err == nil {
		t.Error("a missing file")
	}
	// a file past the op's limit is refused without reading it whole (/dev/zero would never end)
	err := readSecretFiles(d, &ExtOpArgs{Values: map[string]any{}, SecretFiles: map[string]string{"token": "/dev/zero"}})
	if err == nil || !strings.Contains(err.Error(), "longer than 4096 bytes") {
		t.Errorf("/dev/zero: %v", err)
	}
}
