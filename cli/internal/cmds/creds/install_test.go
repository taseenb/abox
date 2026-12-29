package creds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *world2) sealedValues() []string { return w.sealedAs("github_app_key") }

func (w *world2) sealedAs(name string) []string {
	var out []string
	for _, c := range w.h.Runner.Recorded() {
		if strings.HasPrefix(c.Cmd.Describe(), "systemd-creds encrypt --name="+name+" ") {
			out = append(out, c.Stdin.Text())
		}
	}
	return out
}

// useBox: a token box with the github extension configured and deployed, both credentials sealed; agentd's unit
// installed, so a switch runs the config sync (it fails here: nothing restarts).
func useBox(t *testing.T) *world2 {
	t.Helper()
	w := newBox(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(w.root, "home", "tester")
	w.h.Env.Getenv = func(k string) string {
		switch k {
		case "ABOX_ROOT":
			return w.root
		case "ABOX_TEST":
			return "1"
		case "ABOX_SRC":
			return repoRoot
		case "ABOX_ADMIN_USER":
			return "tester"
		}
		return ""
	}
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	etc := filepath.Join(w.root, "etc", "abox")
	systemd := filepath.Join(w.root, "etc", "systemd", "system")
	for _, d := range []string{filepath.Dir(w.cred("x")), etc, systemd, filepath.Join(w.root, "opt", "abox", "bin"), filepath.Join(home, ".abox")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"abox-github-token.cred", "abox-github-app-key.cred", "abox-opencode-server-password.cred"} {
		if err := os.WriteFile(w.cred(f), []byte("sealed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.configs(`[{"slug":"alice/site"},{"slug":"alice/off","enabled":false}]`, "token")
	if err := os.WriteFile(filepath.Join(systemd, "abox-agentd.service"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.On("systemctl", "--version").Prints("systemd 257 (257.4)\n")
	w.h.Runner.On("systemctl").Responds(func(sys.Cmd) sys.Result { return sys.Result{} })
	return w
}

// configs writes the admin's and the deployed configuration: repos, and the github extension with auth.
func (w *world2) configs(repos, auth string) {
	w.t.Helper()
	config := `{"schema_version":4,"repos":` + repos + `,"extensions":{"github":{"auth":"` + auth + `"}}}` + "\n"
	for _, f := range []string{w.adminFile(), filepath.Join(w.root, "etc", "abox", "config.json")} {
		if err := os.WriteFile(f, []byte(config), 0o600); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world2) adminFile() string {
	return filepath.Join(w.root, "home", "tester", ".abox", "config.json")
}

func (w *world2) file(rel string) string {
	data, _ := os.ReadFile(filepath.Join(w.root, rel))
	return string(data)
}

// The installer's Seal seals --credential NAME=PATH from stdin; the acquisition asks for no extension's credential.
func TestTheInstallersSealAndAnAppAcquisition(t *testing.T) {
	w := newBox(t)
	w.h.Runner.On("systemd-run").Exits(0)
	if err := w.installer().Seal(w.call(), "github_app_key", strings.NewReader("app_id=42\nfake-app-key")); err != nil {
		t.Fatalf("%v: %s%s", err, w.h.Out.String(), w.h.Err.String())
	}
	if sealed := w.sealedValues(); len(sealed) != 1 || sealed[0] != "app_id=42\nfake-app-key" {
		t.Fatalf("sealed %d", len(sealed))
	}
	w.h.Err.Reset()
	if err := w.installer().Seal(w.call(), "github_app_key", strings.NewReader("")); !errors.Is(err, apply.ErrSaid) || !strings.HasPrefix(w.h.Err.String(), "abox: ") {
		t.Errorf("an empty value: %v %q", err, w.h.Err.String())
	}
	w2 := newBox(t)
	w2.h.Runner.On("systemd-run").Exits(0)
	err := w2.installer().Acquire(w2.call(), apply.AcquireOptions{NonInteractive: true})
	if errOut := w2.h.Err.String(); strings.Contains(errOut, "github_token is required") || strings.Contains(errOut, "GitHub personal access token") {
		t.Fatalf("the token was asked for: %v %q", err, errOut)
	}
	if _, err := os.Stat(w2.cred("abox-github-token.cred")); err == nil {
		t.Fatal("a token was sealed")
	}
}

// Every retained and still sealed credential is recorded in the new manifest, else the next uninstall and
// --purge-retained leave the sealed file behind; one not sealed is not.
func TestAnAcquisitionRecordsTheRetainedCredentials(t *testing.T) {
	w := newBox(t)
	w.h.Runner.On("systemd-run").Exits(0)
	_ = os.MkdirAll(filepath.Dir(w.cred("x")), 0o700)
	for _, f := range []string{"abox-forge-token.cred", "abox-github-app-key.cred"} {
		if err := os.WriteFile(w.cred(f), []byte("sealed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	retained := filepath.Join(w.root, "var", "lib", "abox", "retained.json")
	_ = os.MkdirAll(filepath.Dir(retained), 0o755)
	if err := os.WriteFile(retained, []byte(`{"schema":"abox/retained@1","schema_version":1,"credentials":["forge_token","github_app_key","gone_token"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := w.installer().Acquire(w.call(), apply.AcquireOptions{NonInteractive: true})
	manifest := w.file("etc/abox/instance.json")
	for _, name := range []string{"forge_token", "github_app_key"} {
		if !strings.Contains(manifest, `"name": "`+name+`"`) {
			t.Errorf("%s is not recorded (%v %s%s):\n%s", name, err, w.h.Out.String(), w.h.Err.String(), manifest)
		}
	}
	if strings.Contains(manifest, `"gone_token"`) || strings.Contains(manifest, `"github_token"`) {
		t.Errorf("a record of a credential that is not sealed:\n%s", manifest)
	}
}

// The installer asks each needed provider key once (its models' and extensions'); an unused one is not asked.
func TestTheInstallerSealsTheKeyOfAnExtensionsModel(t *testing.T) {
	w := useBox(t)
	w.h.Prompt.Fail = sys.ErrNoTerminal
	config := `{"schema_version":4,"providers":{"deepseek":{"settings":{"baseURL":"https://d.test/v1"},` +
		`"env":["DEEPSEEK_API_KEY"],"models":{"deepseek-flash":{"modelID":"d-1"}}}},` +
		`"extensions":{"docker":{},"hindsight":{"llm":{"provider":"acme","model":"m-1","base_url":"https://acme.test/v1"}},` +
		`"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`
	if err := os.WriteFile(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	err := w.installer().Acquire(w.call(), apply.AcquireOptions{NonInteractive: true})
	out := w.h.Out.String()
	for _, id := range []string{"deepseek", "acme"} {
		if !strings.Contains(out, "provider "+id+" has no key yet") {
			t.Errorf("%s not asked for (%v %s%s)", id, err, out, w.h.Err.String())
		}
	}
	if strings.Contains(out, "provider other") {
		t.Error("a key nothing uses was asked for")
	}
}

// The installer tests a provider's key before it seals it: a refused one is not sealed (the sealed one before it stays) and
// is said; one that works, and one that no answer or no API can test, is sealed.
func TestTheInstallerTestsAKeyBeforeItSealsIt(t *testing.T) {
	config := `{"schema_version":4,"providers":{"deepseek":{"settings":{"baseURL":"https://d.test/v1"},` +
		`"env":["DEEPSEEK_API_KEY"],"models":{"deepseek-flash":{"modelID":"d-1"}}}},` +
		`"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`
	for _, c := range []struct {
		name, provider, probe string
		exit                  int
		sealed, tested        bool
	}{
		{"works", "deepseek", "llm: ok\n", 0, true, true},
		{"no model behind a public list", "deepseek", box.KeyInDoubt + "\n", 0, true, true},
		{"refused", "deepseek", "llm: the provider refused the key (HTTP 401)\n", 1, false, true},
		{"refused with another code", "deepseek", "llm: the provider refused the key (HTTP 400)\n", 1, false, true},
		{"forbidden, the key not named", "deepseek", "llm: provider returned HTTP 403\n", 1, true, true},
		{"no network", "deepseek", "llm: provider returned HTTP none\n", 1, true, true},
		{"no test", "other", "", 1, true, false},
	} {
		for _, how := range []string{"--credential", "asked"} {
			if how == "asked" && c.provider == "other" {
				continue // no model uses it, so its key is not asked
			}
			t.Run(c.name+" "+how, func(t *testing.T) {
				w := useBox(t)
				if err := os.WriteFile(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
					t.Fatal(err)
				}
				w.h.Runner.On("systemd-run").Prints(c.probe).Exits(c.exit)
				w.h.Runner.On("sudo").Exits(1)
				call := w.call()
				var err error
				if how == "asked" {
					prompts := filepath.Join(w.root, "prompts")
					if werr := os.WriteFile(prompts, []byte("fake-key\n"), 0o600); werr != nil {
						t.Fatal(werr)
					}
					getenv := call.S.Getenv
					call.S.Getenv = func(k string) string {
						if k == "ABOX_TEST_PROMPTS" {
							return prompts
						}
						return getenv(k)
					}
					err = w.installer().Acquire(call, apply.AcquireOptions{})
				} else {
					err = w.installer().Seal(call, "provider_"+c.provider, strings.NewReader("fake-key"))
				}
				if err != nil {
					t.Fatalf("%v: %s%s", err, w.h.Out.String(), w.h.Err.String())
				}
				_, serr := os.Stat(w.cred("abox-provider-" + c.provider + ".cred"))
				if (serr == nil) != c.sealed {
					t.Errorf("sealed %v, want %v: %s%s", serr == nil, c.sealed, w.h.Out.String(), w.h.Err.String())
				}
				if tested := w.h.Runner.Called("systemd-run"); tested != c.tested {
					t.Errorf("tested %v, want %v", tested, c.tested)
				}
				if untested := c.sealed && c.name != "works"; strings.Contains(w.h.Out.String(), "sealed without a test") != untested {
					t.Errorf("says sealed without a test, want %v: %s", untested, w.h.Out.String())
				}
				if told := strings.Contains(w.h.Out.String()+w.h.Err.String(), "provider_"+c.provider+" sealed"); told != c.sealed {
					t.Errorf("says sealed %v, want %v: %s%s", told, c.sealed, w.h.Out.String(), w.h.Err.String())
				}
				_, code, _ := strings.Cut(strings.TrimSpace(c.probe), "refused the key ")
				said := strings.Contains(w.h.Err.String(), "provider deepseek refused the key "+code+", so the installer did not seal it. Seal another key with sudo abox provider login deepseek")
				if said == c.sealed {
					t.Errorf("err %q", w.h.Err.String())
				}
				if left, _ := filepath.Glob(filepath.Join(w.root, "etc", "credstore.encrypted", ".rotate*")); len(left) != 0 {
					t.Errorf("a staged key stays: %q", left)
				}
			})
		}
	}
}

// The installer tests an extension's credential with the extension's own test op before it seals it: one that the op calls
// rejected is not sealed (the sealed one before it stays) and is said. Any other answer, or a test that cannot run, seals it.
func TestTheInstallerTestsAnExtensionsCredentialBeforeItSealsIt(t *testing.T) {
	for _, c := range []struct {
		name, answer   string
		exit           int
		exts           map[string]map[string]any
		sealed, tested bool
		untested       bool // the details say that it is sealed without a test
	}{
		{"works", `{"result":{"ok":true,"token":{"ok":true,"login":"octo"}}}`, 0, map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"rejected", `{"result":{"ok":false,"token":{"ok":false,"error":"GitHub rejected the token fake-token (HTTP 401)","rejected":true}}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, false, true, false},
		{"rejected at the result's top", `{"result":{"ok":false,"error":"GitHub rejected the token fake-token (HTTP 401)","rejected":true}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, false, true, false},
		{"rejected at the answer's top", `{"rejected":true,"error":"GitHub rejected the token fake-token (HTTP 401)","result":{"ok":false}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, false, true, false},
		{"rejected at the top, said in a part", `{"result":{"rejected":true,"token":{"ok":false,"error":"GitHub rejected the token fake-token (HTTP 401)"}}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, false, true, false},
		{"no answer", `{"result":{"ok":false,"token":{"ok":false,"error":"no answer from GitHub"}}}`, 0, map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"an error at the result's top", `{"result":{"ok":false,"error":"no answer from GitHub"}}`, 0, map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"an error at the answer's top", `{"error":"no answer from GitHub","result":{}}`, 0, map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"failed with no error", `{"result":{"ok":false}}`, 0, map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"passed, another one not connected", `{"result":{"ok":false,"token":{"ok":true},"app":{"ok":false,"status":"not connected","error":"not connected"}}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, true, true, false},
		{"not used, with an error at the top", `{"result":{"ok":false,"error":"no answer from GitHub","token":{"status":"not used"}}}`, 0,
			map[string]map[string]any{"github": {"auth": "token"}}, true, true, true},
		{"the op fails", "", 1, map[string]map[string]any{"github": {"auth": "token"}}, true, true, true},
		{"not an extension that the install adds", "", 0, map[string]map[string]any{"mise": {}}, true, false, true},
		{"not used under its options", `{"result":{"ok":false,"token":{"ok":true,"status":"not used"},"app":{"ok":false,"sealed":false,"status":"not connected","error":"not connected"}}}`, 0,
			map[string]map[string]any{"github": {"auth": "app"}}, true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := useBox(t)
			if err := sys.CopyTree(filepath.Join("..", "..", "..", "..", "extensions", "github"), filepath.Join(w.root, "opt", "abox", "extensions", "github")); err != nil {
				t.Fatal(err)
			}
			w.h.Runner.On("systemd-run").Prints(c.answer).Exits(c.exit)
			call := w.call()
			call.Exts = c.exts
			if err := w.installer().Seal(call, "github_token", strings.NewReader("fake-token")); err != nil {
				t.Fatalf("%v: %s%s", err, w.h.Out.String(), w.h.Err.String())
			}
			out := w.h.Out.String() + w.h.Err.String()
			if told := strings.Contains(out, "github_token sealed ("); told != c.sealed {
				t.Errorf("says sealed %v, want %v: %s", told, c.sealed, out)
			}
			staged := ""
			tested := 0
			for _, r := range w.h.Runner.Recorded() {
				line := r.Cmd.Describe()
				if strings.HasPrefix(line, "systemd-creds encrypt --name=github_token ") {
					staged = r.Cmd.Args[len(r.Cmd.Args)-1]
				}
				if r.Cmd.Name != "systemd-run" {
					continue
				}
				tested++
				if !strings.Contains(line, "--property=LoadCredentialEncrypted=github_token:"+staged+" ") || strings.Contains(line, "github_app_key:") ||
					staged == w.cred("abox-github-token.cred") || strings.Contains(line+r.Stdin.Text(), "fake-token") {
					t.Errorf("the test does not run on the staged value %s alone: %s", staged, line)
				}
				if auth := c.exts["github"]["auth"]; !strings.Contains(r.Stdin.Text(), fmt.Sprintf(`"options":{"auth":"%v"}`, auth)) {
					t.Errorf("the test's request: %s", r.Stdin.Text())
				}
			}
			if said := strings.Contains(out, "so it is sealed without a test"); said != c.untested {
				t.Errorf("says sealed without a test %v, want %v: %s", said, c.untested, out)
			}
			doubt := map[string]string{"no answer": "no answer from GitHub", "an error at the result's top": "no answer from GitHub",
				"an error at the answer's top": "no answer from GitHub", "failed with no error": "it gave no reason"}[c.name]
			inDoubt, want := strings.Contains(out, "which does not say that it is wrong"), doubt != ""
			if inDoubt != want || want && !strings.Contains(out, "the test of github_token did not pass ("+doubt+"), which does not say that it is wrong, so it is sealed") {
				t.Errorf("a failure that refuses nothing: %s", out)
			}
			if (tested == 1) != c.tested {
				t.Errorf("tested %d times, want %v", tested, c.tested)
			}
			if _, err := os.Stat(staged); err == nil {
				t.Errorf("a staged value stays: %s", staged)
			}
			const said = "extension github refused github_token (GitHub rejected the token *** (HTTP 401)), so the installer did not seal it. Seal another one with sudo abox github token"
			if strings.Contains(out, said) == c.sealed || strings.Contains(out, "fake-token") {
				t.Errorf("said %q", out)
			}
		})
	}
}

// Ctrl-C while a credential is tested stops the install: nothing is sealed, the sealed one before it stays, no staged
// value is left, and the test's unit is stopped.
func TestCtrlCDuringACredentialsTestSealsNothing(t *testing.T) {
	config := `{"schema_version":4,"providers":{"deepseek":{"settings":{"baseURL":"https://d.test/v1"},` +
		`"env":["DEEPSEEK_API_KEY"],"models":{"deepseek-flash":{"modelID":"d-1"}}}},` +
		`"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`
	for _, name := range []string{"provider_deepseek", "github_token"} {
		t.Run(name, func(t *testing.T) {
			w := useBox(t)
			if err := sys.CopyTree(filepath.Join("..", "..", "..", "..", "extensions", "github"), filepath.Join(w.root, "opt", "abox", "extensions", "github")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, interrupt := context.WithCancel(context.Background())
			w.h.Runner.On("sudo").Exits(1)
			w.h.Runner.On("systemd-run").Responds(func(sys.Cmd) sys.Result { interrupt(); return sys.Result{ExitCode: 130} })
			before, _ := os.ReadFile(w.cred(box.CredentialFile(name)))
			call := w.call()
			call.Ctx, call.Exts = ctx, map[string]map[string]any{"github": {"auth": "token"}}
			if err := w.installer().Seal(call, name, strings.NewReader("fake-key")); !errors.Is(err, sys.ErrInterrupted) {
				t.Errorf("the seal: %v: %s%s", err, w.h.Out.String(), w.h.Err.String())
			}
			if after, _ := os.ReadFile(w.cred(box.CredentialFile(name))); string(after) != string(before) {
				t.Errorf("sealed: %q, before %q", after, before)
			}
			if out := w.h.Out.String() + w.h.Err.String(); strings.Contains(out, " sealed") || !w.h.Runner.Called("systemd-run") {
				t.Errorf("said %q", out)
			}
			if left, _ := filepath.Glob(filepath.Join(w.root, "etc", "credstore.encrypted", ".rotate*")); len(left) != 0 {
				t.Errorf("a staged value stays: %q", left)
			}
		})
	}
}
