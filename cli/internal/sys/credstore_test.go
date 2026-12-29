package sys_test

import (
	"bytes"
	"fmt"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
)

// sealed answers systemd-creds encrypt: the credential file is written, with "sealed" in it.
func sealed(c sys.Cmd) sys.Result {
	_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o644)
	return sys.Result{}
}

func newStore(t *testing.T, manifest string) (*sys.Credstore, *systest.FakeRunner) {
	t.Helper()
	root := t.TempDir()
	p, err := box.PathsFromEnv(func(k string) string { return map[string]string{"ABOX_ROOT": root}[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p.Instance), 0o755); err != nil {
		t.Fatal(err)
	}
	if manifest != "" {
		if err := os.WriteFile(p.Instance, []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &systest.FakeRunner{}
	f.On("systemd-creds", "has-tpm2").Exits(1)
	f.On("systemd-creds", "encrypt").Responds(sealed)
	return &sys.Credstore{Runner: f, FS: sys.OSFS{}, Getenv: func(string) string { return "" }, Paths: p, Err: &bytes.Buffer{}}, f
}

const validManifest = `{"schema":"abox/instance@1","schema_version":1}`

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestSealRecordsTheCredential(t *testing.T) {
	c, f := newStore(t, validManifest)
	if err := c.Seal("opencode_server_password", secret.FromString("tok-1")); err != nil {
		t.Fatal(err)
	}
	call := f.Recorded()[1]
	if !strings.HasPrefix(call.Cmd.Describe(), "systemd-creds encrypt --name=opencode_server_password --with-key=host - "+c.Paths.Credstore+"/.abox-opencode-server-password.cred.") ||
		call.Stdin != "tok-1" || strings.Contains(call.Cmd.Describe(), "tok-1") {
		t.Errorf("%s (stdin %d bytes)", call.Cmd.Describe(), len(call.Stdin))
	}
	if mode(t, c.Paths.Credstore) != 0o700 || mode(t, c.File("opencode_server_password")) != 0o600 {
		t.Errorf("modes: store %o file %o", mode(t, c.Paths.Credstore), mode(t, c.File("opencode_server_password")))
	}
	if left, _ := filepath.Glob(filepath.Join(c.Paths.Credstore, ".*")); len(left) != 0 {
		t.Errorf("a staging file was left: %v", left)
	}
	data, _ := os.ReadFile(c.Paths.Instance)
	want := `{
  "schema": "abox/instance@1",
  "schema_version": 1,
  "paths": [],
  "files": [],
  "admin_files": [],
  "units": [],
  "secrets": {
    "key": "host",
    "items": [
      {
        "name": "opencode_server_password",
        "file": "` + c.File("opencode_server_password") + `",
        "provenance": "created"
      }
    ]
  },
  "packages": [],
  "apt_sources": []
}
`
	if string(data) != want {
		t.Errorf("manifest:\n%s", data)
	}
	if !c.Has("opencode_server_password") || c.Has("provider_x") {
		t.Error("Has")
	}
	// a name that would reach outside the store is no credential
	_ = os.WriteFile(filepath.Join(filepath.Dir(c.Paths.Credstore), "abox-...cred"), []byte("x"), 0o600)
	for _, name := range []string{"../github_token", "a/b", "", ".."} {
		if c.Has(name) {
			t.Errorf("%q", name)
		}
	}
}

func TestKeyModeAndAnExistingStore(t *testing.T) {
	c, _ := newStore(t, validManifest)
	if err := os.MkdirAll(c.Paths.Credstore, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(c.Paths.Credstore, 0o755)
	f2 := &systest.FakeRunner{}
	f2.On("systemd-creds", "has-tpm2").Exits(0)
	f2.On("systemd-creds", "encrypt").Responds(sealed)
	c.Runner = f2
	if err := c.Seal("github_token", secret.FromString("x")); err != nil {
		t.Fatal(err)
	}
	if mode(t, c.Paths.Credstore) != 0o755 {
		t.Error("an existing store's mode was changed")
	}
	if data, _ := os.ReadFile(c.Paths.Instance); !strings.Contains(string(data), `"key": "tpm2"`) {
		t.Errorf("tpm2 not recorded: %s", data)
	}
	c.Getenv = func(k string) string { return map[string]string{"SECRET_KEY_MODE": "host"}[k] }
	if c.KeyMode() != "host" {
		t.Error("SECRET_KEY_MODE")
	}
}

func TestAFailedSealLeavesNothing(t *testing.T) {
	c, _ := newStore(t, validManifest)
	f := &systest.FakeRunner{}
	f.On("systemd-creds", "has-tpm2").Exits(1)
	f.On("systemd-creds", "encrypt").Exits(1)
	c.Runner = f
	err := c.Seal("github_token", secret.FromString("tok"))
	if err == nil || err.Error() != "could not seal the github_token credential (systemd-creds --with-key=host)" {
		t.Fatalf("%v", err)
	}
	if entries, _ := os.ReadDir(c.Paths.Credstore); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
	if data, _ := os.ReadFile(c.Paths.Instance); string(data) != validManifest {
		t.Errorf("the manifest changed: %s", data)
	}
}

func TestStageCommitDiscard(t *testing.T) {
	c, _ := newStore(t, validManifest)
	if err := c.Seal("github_token", secret.FromString("old")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(c.File("github_token"), []byte("live\n"), 0o600)
	staged, err := c.Stage("github_token", ".rotate", secret.FromString("new"))
	if err != nil || !strings.HasPrefix(filepath.Base(staged), ".rotate.") || mode(t, staged) != 0o600 {
		t.Fatalf("%s %v", staged, err)
	}
	c.Discard(staged)
	if data, _ := os.ReadFile(c.File("github_token")); string(data) != "live\n" {
		t.Error("a discarded stage touched the live credential")
	}
	if _, err := os.Stat(staged); err == nil {
		t.Error("the staged file is still there")
	}
	staged, _ = c.Stage("github_token", ".recover", secret.FromString("new"))
	if err := c.Commit("github_token", staged); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(c.File("github_token")); string(data) != "sealed\n" || mode(t, c.File("github_token")) != 0o600 {
		t.Error("the commit did not replace the live credential")
	}
	if err := c.Remove("github_token"); err != nil || c.Has("github_token") {
		t.Fatalf("remove: %v", err)
	}
	if data, _ := os.ReadFile(c.Paths.Instance); strings.Contains(string(data), `"github_token"`) {
		t.Errorf("the record is still there: %s", data)
	}
}

// No manifest: sealed, nothing recorded. An invalid manifest is an error naming it, never a no-op, and stays as it was.
func TestNoRecordWithoutAValidManifest(t *testing.T) {
	c, _ := newStore(t, "")
	if err := c.Seal("github_token", secret.FromString("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Paths.Instance); !os.IsNotExist(err) {
		t.Errorf("a manifest was made: %v", err)
	}
	for _, m := range []string{`{"schema":"other"}`, `{"schema":"abox/instance@1","schema_version":1,"x":1}`, `[]`} {
		c, _ := newStore(t, m)
		if err := c.Seal("github_token", secret.FromString("x")); err == nil || !strings.Contains(err.Error(), c.Paths.Instance) {
			t.Errorf("%s: %v", m, err)
		}
		if data, _ := os.ReadFile(c.Paths.Instance); string(data) != m {
			t.Errorf("%q became %q", m, data)
		}
	}
}

func TestRecordExisting(t *testing.T) {
	c, _ := newStore(t, `{"schema":"abox/instance@1","schema_version":1,"secrets":{"items":[{"name":"a","file":"x","provenance":"adopted"},{"name":"b","file":"x","provenance":"pre-existing"}]}}`)
	_ = os.MkdirAll(filepath.Dir(c.Paths.Retained), 0o755)
	_ = os.WriteFile(c.Paths.Retained, []byte(`{"credentials":["c"]}`), 0o644)
	for _, n := range []string{"a", "b", "c", "d"} {
		if err := c.RecordExisting(n); err != nil {
			t.Fatal(err)
		}
	}
	in, err := box.ReadInstance(must(os.ReadFile(c.Paths.Instance)))
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]string{"a": "adopted", "b": "pre-existing", "c": "created", "d": "pre-existing"} {
		if got := in.SecretProvenance(n); got != want {
			t.Errorf("%s: %s, want %s", n, got, want)
		}
	}
}

// A credential an uninstall kept brings retained.json's key mode into a manifest that records none.
func TestRecordExistingBringsTheRetainedKeyMode(t *testing.T) {
	for _, c := range []struct {
		name, secrets, retained, record, want string
	}{
		{"none recorded", `{"key":null,"items":[]}`, `{"credentials":["c"],"credential_key":"tpm2"}`, "c", "tpm2"},
		{"no secrets yet", `null`, `{"credentials":["c"],"credential_key":"host"}`, "c", "host"},
		{"one recorded", `{"key":"host","items":[]}`, `{"credentials":["c"],"credential_key":"tpm2"}`, "c", "host"},
		{"not retained", `{"key":null,"items":[]}`, `{"credentials":["c"],"credential_key":"tpm2"}`, "d", "<nil>"},
		{"a record with no key mode", `{"key":null,"items":[]}`, `{"credentials":["c"]}`, "c", "<nil>"},
		{"not a string", `{"key":null,"items":[]}`, `{"credentials":["c"],"credential_key":1}`, "c", "<nil>"},
	} {
		s, _ := newStore(t, `{"schema":"abox/instance@1","schema_version":1,"secrets":`+c.secrets+`}`)
		_ = os.MkdirAll(filepath.Dir(s.Paths.Retained), 0o755)
		_ = os.WriteFile(s.Paths.Retained, []byte(c.retained), 0o644)
		if err := s.RecordExisting(c.record); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		doc, _ := box.ParseDoc(must(os.ReadFile(s.Paths.Instance)))
		if got := fmt.Sprint(box.FieldOf(box.FieldOf(doc, "secrets"), "key")); got != c.want {
			t.Errorf("%s: key %s, want %s", c.name, got, c.want)
		}
	}
}

func must(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}

func TestSealedProviderCredentials(t *testing.T) {
	c, _ := newStore(t, `{"schema":"abox/instance@1","schema_version":1,"secrets":{"items":[{"name":"provider_groq"},{"name":"github_token"},{"name":"llm_api_key"}]}}`)
	_ = os.MkdirAll(c.Paths.Credstore, 0o755)
	for _, f := range []string{"abox-provider-deepseek.cred", "abox-provider-groq.cred", "abox-github-token.cred", "abox-llm-api-key.cred"} {
		_ = os.WriteFile(filepath.Join(c.Paths.Credstore, f), []byte("s"), 0o600)
	}
	_ = os.WriteFile(filepath.Join(c.Paths.Credstore, "abox-provider-empty.cred"), nil, 0o600)
	if got := strings.Join(c.Sealed(), ","); got != "provider_deepseek,provider_groq" {
		t.Errorf("sealed: %s", got)
	}
	if os.Geteuid() == 0 {
		t.Skip("root searches every directory")
	}
	_ = os.Chmod(c.Paths.Credstore, 0o600)
	defer func() { _ = os.Chmod(c.Paths.Credstore, 0o755) }()
	if got := strings.Join(c.Sealed(), ","); got != "provider_groq" {
		t.Errorf("from the manifest: %s", got)
	}
	if !c.Has("provider_groq") || c.Has("provider_deepseek") {
		t.Error("Has through the manifest")
	}
}

func TestSecretSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.env")
	_ = os.WriteFile(path, []byte("# github_token=commented\n  github_token = tok-1\r\ngithub_token=second\nprovider_x=\nbare-token\n"), 0o600)
	s, err := sys.LoadSecretSource(sys.OSFS{}, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := s.Lookup("github_token"); !ok || string(v.Reveal()) != " tok-1" {
		t.Errorf("first match, blanks of the name trimmed, one CR dropped: %q %v", v.Reveal(), ok)
	}
	if v, ok := s.Lookup("provider_x"); !ok || v.Len() != 0 {
		t.Error("an empty value is found and empty")
	}
	if _, ok := s.Lookup("bare-token"); ok {
		t.Error("a line without = names nothing")
	}
	first := s.Hash()
	if s.EditedSince(first) {
		t.Error("not edited")
	}
	_ = os.WriteFile(path, []byte("github_token=tok-2\n"), 0o600)
	again, err := sys.LoadSecretSource(sys.OSFS{}, nil, path)
	if err != nil || !again.EditedSince(first) {
		t.Fatalf("an edited file: %v", err)
	}
	if v, _ := again.Lookup("github_token"); string(v.Reveal()) != "tok-2" {
		t.Error("the edited values")
	}
	s.Forget()
	if _, ok := s.Lookup("github_token"); ok || s.Loaded() {
		t.Error("forgotten values are gone")
	}
	stdin, _ := sys.LoadSecretSource(sys.OSFS{}, strings.NewReader("github_token=from-stdin\n"), "-")
	if v, ok := stdin.Lookup("github_token"); !ok || string(v.Reveal()) != "from-stdin" || stdin.EditedSince("") {
		t.Error("stdin")
	}
	if _, err := sys.LoadSecretSource(sys.OSFS{}, nil, filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), "secret file is not readable") {
		t.Errorf("%v", err)
	}
}

// A --secret-file that never ends (/dev/zero, a pipe) is refused after the limit, not read to the end of memory.
func TestASecretFileIsReadUpToItsLimit(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "endless")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no fifo here:", err)
	}
	stop := make(chan struct{})
	go func() {
		w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		defer w.Close()
		chunk := make([]byte, 64<<10)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}()
	defer close(stop)
	done := make(chan error, 1)
	go func() { _, err := sys.LoadSecretSource(sys.OSFS{}, nil, fifo); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "too large") {
			t.Errorf("%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still reading an endless file")
	}
}

// The manifest's key mode describes the live credentials: a staged replacement records its mode only at the commit.
func TestTheKeyModeIsRecordedAtTheCommit(t *testing.T) {
	c, _ := newStore(t, validManifest)
	if err := c.Seal("github_token", secret.FromString("old")); err != nil { // host: the fake has no TPM2
		t.Fatal(err)
	}
	keyMode := func() string {
		data, _ := os.ReadFile(c.Paths.Instance)
		doc, _ := box.ParseDoc(data)
		return box.FieldOf(box.FieldOf(doc, "secrets"), "key").(string)
	}
	c.Getenv = func(k string) string { return map[string]string{"SECRET_KEY_MODE": "tpm2"}[k] }
	staged, err := c.Stage("github_token", ".rotate", secret.FromString("rejected"))
	if err != nil {
		t.Fatal(err)
	}
	c.Discard(staged)
	if got := keyMode(); got != "host" {
		t.Errorf("after a discarded stage the key mode is %q, want host", got)
	}
	staged, _ = c.Stage("github_token", ".rotate", secret.FromString("accepted"))
	if err := c.Commit("github_token", staged); err != nil {
		t.Fatal(err)
	}
	if got := keyMode(); got != "tpm2" {
		t.Errorf("after the commit the key mode is %q, want tpm2", got)
	}
}

// systemd-creds' "not located on encrypted media" notice is dropped (the doctor says it once); a TPM filters none.
func TestTheHostKeysNoticeIsNotRepeatedAtEverySeal(t *testing.T) {
	const notice = "Credential secret file '/var/lib/systemd/credential.secret' is not located on encrypted media, using anyway.\n"
	for _, tc := range []struct{ mode, want string }{
		{"host", "something else\nno newline"},
		{"tpm2", notice + "something else\nno newline"},
	} {
		c, f := newStore(t, "")
		c.Getenv = func(k string) string { return map[string]string{"SECRET_KEY_MODE": tc.mode}[k] }
		f = &systest.FakeRunner{}
		c.Runner = f
		f.On("systemd-creds", "encrypt").Complains(notice + "something else\nno newline")
		if err := c.Seal("abox-github-token", secret.New([]byte("v"))); err != nil {
			t.Fatal(err)
		}
		if got := c.Err.(*bytes.Buffer).String(); got != tc.want {
			t.Errorf("%s: %q", tc.mode, got)
		}
	}
}

// A secret abox makes by itself is sealed with the box's recorded key mode (a reinstall that kept host-sealed
// credentials, asked for tpm2, stays host); with none recorded, with the mode asked for.
func TestSealLikeTheBoxKeepsTheRecordedKeyMode(t *testing.T) {
	keyMode := func(c *sys.Credstore) string {
		data, _ := os.ReadFile(c.Paths.Instance)
		doc, _ := box.ParseDoc(data)
		k, _ := box.FieldOf(box.FieldOf(doc, "secrets"), "key").(string)
		return k
	}
	for _, tc := range []struct{ manifest, want string }{
		{`{"schema":"abox/instance@1","schema_version":1,"secrets":{"key":"host","items":[]}}`, "host"},
		{validManifest, "tpm2"},
		{`{"schema":"abox/instance@1","schema_version":1,"secrets":{"key":"--bogus","items":[]}}`, "tpm2"},
	} {
		c, f := newStore(t, tc.manifest)
		c.Getenv = func(k string) string { return map[string]string{"SECRET_KEY_MODE": "tpm2"}[k] }
		if err := c.SealLikeTheBox("abox-gateway-secret", secret.FromString("s")); err != nil {
			t.Fatal(err)
		}
		if !f.Called("--with-key=" + tc.want + " ") {
			t.Errorf("%s: not sealed with %s: %v", tc.manifest, tc.want, f.Calls())
		}
		if got := keyMode(c); got != tc.want {
			t.Errorf("%s: the recorded key mode is %q, want %s", tc.manifest, got, tc.want)
		}
	}
}
