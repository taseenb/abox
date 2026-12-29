package probe_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/probe"
	"github.com/taseenb/abox/cli/internal/sys"
)

// tests/probe.test.sh replays the recorded outputs; these pin where each secret goes.

func world(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	dir := t.TempDir()
	for name, value := range map[string]string{"github_token": "tok-gh\n", "provider_x": "key-x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg := cli.NewRegistry()
	probe.Register(reg)
	return clitest.New(map[string]string{"CREDENTIALS_DIRECTORY": dir}), reg
}

// gh gets the token in its environment only, never an argument or another variable.
func TestTheKeyIsOnlyInTheRequestsHeader(t *testing.T) {
	h, reg := world(t)
	var chat []byte
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get("Accept")+" "+r.Header.Get("Content-Type"))
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
			return
		}
		chat, _ = io.ReadAll(r.Body)
		w.WriteHeader(402)
		_, _ = w.Write([]byte(`{"error":{"message":"no balance for key-x"}}`))
	}))
	defer srv.Close()
	h.Env.HTTP = sys.NetHTTP{}
	if code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", srv.URL+"/v1/", "--model", "m1"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	want := "llm: WARNING model m1: the provider refused a test request for lack of balance (HTTP 402: no balance for ***). Runs on this model are blocked until the account has credit.\nllm: ok (m1)\n"
	if h.Out.String() != want {
		t.Errorf("out %q", h.Out.String())
	}
	if want := []string{"GET /v1/models Bearer key-x application/json ", "POST /v1/chat/completions Bearer key-x application/json application/json"}; strings.Join(auth, "\n") != strings.Join(want, "\n") {
		t.Errorf("the requests:\n%s", strings.Join(auth, "\n"))
	}
	if string(chat) != `{"model":"m1","messages":[{"role":"user","content":"ok"}],"max_tokens":1}` {
		t.Errorf("the test request: %s", chat)
	}
	if calls := h.Runner.Calls(); len(calls) != 0 {
		t.Errorf("a command ran: %q", calls)
	}
}

func TestTheStubIsToldThereIsAKeyNotTheKey(t *testing.T) {
	h, reg := world(t)
	h.Runner.On(sys.StubHTTPProgram).Prints("200\n" + `{"data":[{"id":"m1"}]}`)
	if code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", "https://p.test/", "--model", "m1"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	want := []string{"abox-test-http GET https://p.test/models --max-time 30 --bearer", "abox-test-http POST https://p.test/chat/completions --max-time 40 --bearer"}
	if got := h.Runner.Calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the requests: %q", got)
	}
	for _, c := range h.Runner.Recorded() {
		if strings.Contains(c.Stdin.Text(), "key-x") || len(c.Cmd.SecretEnv) != 0 || strings.Contains(c.Cmd.Describe(), "key-x") {
			t.Errorf("%s: the key reached the stub", c.Cmd.Describe())
		}
	}
}

// A key echoed at the cut (200 bytes plain, 400 JSON) must not leave a part of it: scrub the whole body before any cut.
func TestAKeyAtTheCutIsScrubbedWhole(t *testing.T) {
	key := "sk-" + strings.Repeat("k", 97) // 100 bytes, from byte 150 to 249 of the body: across the 200-byte cut
	for name, body := range map[string]string{
		"plain text": strings.Repeat("p", 150) + key + " is not a valid key",
		// three keys bring the fourth, cut, into the 160 printed
		"JSON": `{"error":{"message":"` + key + key + key + strings.Repeat("j", 50) + key + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "provider_x"), []byte(key), 0o600); err != nil {
				t.Fatal(err)
			}
			reg := cli.NewRegistry()
			probe.Register(reg)
			h := clitest.New(map[string]string{"CREDENTIALS_DIRECTORY": dir})
			h.Runner.On(sys.StubHTTPProgram).Responds(func(c sys.Cmd) sys.Result {
				if strings.HasSuffix(c.Args[1], "/models") {
					return sys.Result{Stdout: []byte("200\n" + `{"data":[{"id":"m1"}]}`)}
				}
				return sys.Result{Stdout: []byte("401\n" + body)}
			})
			h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", "https://p.test", "--model", "m1")
			if out := h.Out.String() + h.Err.String(); strings.Contains(out, "sk-kkkk") || strings.Contains(out, "kkkkkkkkkk") {
				t.Errorf("part of the key was printed: %q", out)
			}
		})
	}
}

// The probe says that the key is refused only on an answer that means it: a 401, or a 4xx whose words name the key (xAI
// and Google answer 400). Any other failure is not the key's: a region, a permission, a scope, an address, the server's.
func TestOnlyAnAnswerAboutTheKeyRefusesIt(t *testing.T) {
	for name, c := range map[string]struct {
		code, body string
		refused    bool
	}{
		"OpenAI":              {"401", `{"error":{"message":"Incorrect API key provided: sk-***.","code":"invalid_api_key"}}`, true},
		"no words":            {"401", ``, true},
		"xAI":                 {"400", `{"code":"Client specified an invalid argument","error":"Incorrect API key provided: xa***. You can obtain an API key from https://console.x.ai."}`, true},
		"Google":              {"400", `[{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}]`, true},
		"Google, leaked":      {"403", `{"error":{"code":403,"message":"Your API key was reported as leaked. Please use another API key.","status":"PERMISSION_DENIED"}}`, true},
		"a proxy":             {"400", `{"error":{"message":"The API key you provided is invalid."}}`, true},
		"a proxy, forbidden":  {"403", `{"error":{"message":"The API key you provided is invalid."}}`, true},
		"an access token":     {"403", `{"error":{"message":"Invalid access token"}}`, true},
		"Fireworks":           {"401", `{"error":"Invalid API key or insufficient permissions."}`, true},
		"another 400":         {"400", `{"error":{"message":"Invalid request: the API key header is fine, limit is not"}}`, false},
		"a region":            {"403", `{"error":{"message":"Country, region, or territory not supported"}}`, false},
		"no words, forbidden": {"403", ``, false},
		"a restricted key":    {"401", `{"error":{"message":"You have insufficient permissions for this operation. Missing scopes: api.model.read."}}`, false},
		"an address":          {"401", `{"error":{"message":"IP not authorized"}}`, false},
		"no such page":        {"404", `not found`, false},
		"the server's":        {"500", `invalid api key store`, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, reg := world(t)
			h.Runner.On(sys.StubHTTPProgram).Prints(c.code + "\n" + c.body)
			want := "llm: provider returned HTTP " + c.code + "\n"
			if c.refused {
				want = "llm: the provider refused the key (HTTP " + c.code + ")\n"
			}
			if code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", "https://p.test", "--model", "m1"); code != 1 || h.Out.String() != want {
				t.Errorf("exit %d, out %q, want %q", code, h.Out.String(), want)
			}
		})
	}
}

// A provider that lists its models without a key (OpenRouter) refuses a bad one at the first model's request.
func TestAKeyBehindAPublicModelListIsTestedOnAModel(t *testing.T) {
	const refusal = "llm: the provider refused the key (HTTP 401)\n"
	const note = "llm: note model m1: a test request got HTTP 401: Invalid credentials. This does not mean the key is bad\n"
	for name, c := range map[string]struct {
		public  bool
		m2      int // m2's answer
		exit    int
		out     string
		without int // the requests with no key
	}{
		"public, refused":           {true, 401, 1, refusal, 1},
		"public, one model works":   {true, 200, 0, note + "llm: ok (m1, m2)\n", 0},
		"public, one has no credit": {true, 402, 0, note + "llm: WARNING model m2: the provider refused a test request for lack of balance (HTTP 402: Invalid credentials). Runs on this model are blocked until the account has credit.\nllm: ok (m1, m2)\n", 0},
		"the list takes the key":    {false, 401, 0, note + strings.Replace(note, "m1", "m2", 1) + "llm: ok (m1, m2)\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			h, reg := world(t)
			without := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/models" {
					if r.Header.Get("Authorization") == "" {
						without++
						if !c.public {
							w.WriteHeader(401)
							return
						}
					}
					_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
					return
				}
				if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), `"m2"`) {
					w.WriteHeader(c.m2)
				} else {
					w.WriteHeader(401)
				}
				_, _ = w.Write([]byte(`{"error":{"message":"Invalid credentials"}}`))
			}))
			defer srv.Close()
			h.Env.HTTP = sys.NetHTTP{}
			code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", srv.URL, "--model", "m1", "--model", "m2")
			if code != c.exit || h.Out.String() != c.out || without != c.without {
				t.Errorf("exit %d, %d requests with no key, out:\n%s", code, without, h.Out.String())
			}
		})
	}
}

// With no model to test it on, a key behind a public model list is not called good: it is not tested, and not refused.
func TestAKeyWithNoModelBehindAPublicListIsNotTested(t *testing.T) {
	for public, want := range map[bool]string{true: box.KeyInDoubt + "\n", false: "llm: ok\n"} {
		h, reg := world(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" && !public {
				w.WriteHeader(401)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		}))
		defer srv.Close()
		h.Env.HTTP = sys.NetHTTP{}
		if code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", srv.URL); code != 0 || h.Out.String() != want {
			t.Errorf("public %v: exit %d, out:\n%s", public, code, h.Out.String())
		}
	}
}

// A 401 or 403 to every model that does not name the key, behind a public model list, proves nothing: not a good key, nor
// a refused one. A provider that took the key for its list, and a model that answers otherwise, say that the key works.
func TestAKeyThatNoModelTakesBehindAPublicListIsInDoubt(t *testing.T) {
	const forbidden = `{"status":403,"title":"Forbidden","detail":"Authorization failed"}`
	const doubt = "llm: the test cannot tell whether the key is good: the provider lists its models without a key\n"
	for name, c := range map[string]struct {
		public bool
		m1, m2 int
		exit   int
		says   string
	}{
		"every model forbidden":  {true, 403, 403, 1, doubt},
		"one model works":        {true, 403, 200, 0, "llm: ok (m1, m2)\n"},
		"one model fails":        {true, 403, 500, 0, "llm: ok (m1, m2)\n"},
		"the list takes the key": {false, 403, 403, 0, "llm: ok (m1, m2)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			h, reg := world(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/models" {
					if r.Header.Get("Authorization") == "" && !c.public {
						w.WriteHeader(401)
						return
					}
					_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
					return
				}
				code := c.m1
				if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), `"m2"`) {
					code = c.m2
				}
				w.WriteHeader(code)
				if code != 200 {
					_, _ = w.Write([]byte(forbidden))
				}
			}))
			defer srv.Close()
			h.Env.HTTP = sys.NetHTTP{}
			code := h.Run(reg, "probe", "llm", "--credential", "provider_x", "--base-url", srv.URL, "--model", "m1", "--model", "m2")
			if code != c.exit || !strings.HasSuffix(h.Out.String(), c.says) || strings.Contains(h.Out.String(), "refused the key") {
				t.Errorf("exit %d, out:\n%s", code, h.Out.String())
			}
			if c.exit == 1 && !strings.Contains(h.Out.String(), "llm: model m2: a test request got HTTP 403: "+forbidden) {
				t.Errorf("does not say what the model answered:\n%s", h.Out.String())
			}
		})
	}
}

func TestOutsideAUnitItRefuses(t *testing.T) {
	reg := cli.NewRegistry()
	probe.Register(reg)
	h := clitest.New(map[string]string{})
	if code := h.Run(reg, "probe", "llm", "--credential", "provider_x"); code != 1 || !strings.Contains(h.Err.String(), "probe: CREDENTIALS_DIRECTORY is not set. Run the probe from a unit") || len(h.Runner.Calls()) != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
}
