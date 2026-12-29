// Package probe is `abox probe llm`: functional tests of the sealed credentials, in a transient unit that can decrypt
// one credential. A probe prints only pass or fail, never a key, password or provider error body.
package probe

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/flow"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(llmCommand())
}

func spec(name, args, summary string) cli.Spec {
	return cli.Spec{
		Path:    []string{"probe", name},
		Args:    args,
		Summary: summary,
		Long: "abox runs it in a systemd unit that holds only this credential. It prints pass or fail, nothing secret, " +
			"and refuses to run outside such a unit.",
		Examples: []string{
			"abox probe llm --credential provider_acme --base-url https://llm.example.com/v1 --model acme-chat",
		},
		Where:  cli.Anywhere,
		NoJSON: true,
	}
}

func credentials(e *cli.Env) (string, error) {
	dir := e.Getenv("CREDENTIALS_DIRECTORY")
	if dir != "" {
		if info, err := e.FS.Stat(dir); err == nil && info.IsDir() {
			return dir, nil
		}
	}
	return "", fmt.Errorf("probe: CREDENTIALS_DIRECTORY is not set. Run the probe from a unit")
}

func read(e *cli.Env, dir, name string) (secret.Secret, error) {
	s, err := sys.ReadCredential(e.FS, filepath.Join(dir, name))
	if err != nil {
		return secret.Secret{}, fmt.Errorf("probe: missing %s credential", name)
	}
	return s, nil
}

func say(e *cli.Env, format string, args ...any) {
	fmt.Fprintf(e.Out, format+"\n", args...)
}

type llmRequest struct {
	credential, baseURL string
	models              []string
}

var llmCredential = regexp.MustCompile(`^provider_[a-z0-9][a-z0-9.-]*$`)

func llmCommand() *cli.Command {
	return cli.Define(spec("llm", "", "test a sealed provider key"),
		func(fs *flag.FlagSet, r *llmRequest) {
			fs.StringVar(&r.credential, "credential", "", "the key's `NAME`, provider_<id>")
			fs.StringVar(&r.baseURL, "base-url", "", "the provider's OpenAI-style API `URL`")
			fs.Func("model", "a configured model `ID` to test (repeatable)", func(v string) error {
				if v != "" {
					r.models = append(r.models, v)
				}
				return nil
			})
		}, func(ctx context.Context, e *cli.Env, r *llmRequest, args []string) (cli.Result, error) {
			if len(args) != 0 {
				return nil, flow.Usagef("probe: unknown llm option: %s", args[0])
			}
			dir, err := credentials(e)
			if err != nil {
				return nil, err
			}
			if !llmCredential.MatchString(r.credential) {
				return nil, flow.Usagef("probe: --credential must be provider_<id>")
			}
			key, err := read(e, dir, r.credential)
			if err != nil {
				return nil, err
			}
			defer key.Destroy()
			if r.baseURL == "" {
				return nil, flow.Usagef("probe: --base-url is required")
			}
			l := &llm{ctx: ctx, e: e, key: key, base: strings.TrimSuffix(r.baseURL, "/")}
			if !l.probe(r.models) {
				return nil, flow.Exit(1)
			}
			return nil, nil
		})
}

// llm asks an OpenAI-style API; the key stays in this process's header (never argv: /proc is world-readable).
type llm struct {
	ctx  context.Context
	e    *cli.Env
	key  secret.Secret
	base string
}

const llmMaxBody = 16 << 20

func (l *llm) request(req sys.HTTPRequest) (string, []byte) {
	req.Bearer = l.key
	return l.send(req)
}

func (l *llm) send(req sys.HTTPRequest) (string, []byte) {
	req.MaxBody = llmMaxBody
	res, err := l.e.Web().Do(l.ctx, req)
	if err != nil {
		return "", nil
	}
	return strconv.Itoa(res.Code), res.Body
}

func (l *llm) list() sys.HTTPRequest {
	return sys.HTTPRequest{URL: l.base + "/models", Header: map[string]string{"Accept": "application/json"}, Timeout: 30 * time.Second}
}

// publicList: the provider lists its models without a key.
func (l *llm) publicList() bool {
	code, _ := l.send(l.list())
	return code == "200"
}

func (l *llm) probe(models []string) bool {
	code, body := l.request(l.list())
	if keyRefused(code, body) {
		return l.refused(code)
	}
	if code != "200" {
		if code == "" {
			code = "none"
		}
		say(l.e, "llm: provider returned HTTP %s", code)
		return false
	}
	if len(models) == 0 && l.publicList() {
		say(l.e, box.KeyInDoubt) // no model to test the key on: it is not refused, and not tested
		return true
	}
	// A model list can be partial (Z.AI lists 12 of 21): each configured model gets one tiny request instead.
	var listed []string
	if len(models) > 0 {
		listed = modelIDs(body)
	}
	answers, refused, works, denied := make([]answer, 0, len(models)), "", false, len(models) > 0
	for _, m := range models {
		a := l.model(m)
		answers = append(answers, a)
		if a.refused != "" {
			refused = a.refused
		}
		works = works || a.kind != "other"
		denied = denied && a.denied
	}
	// a public model list (OpenRouter's) says nothing about the key: there a model's refusal is the key's, and a 401 or
	// 403 to every model that does not name the key leaves it in doubt. A provider that took the key for its list
	// refuses the model only.
	if (refused != "" || denied) && !works && l.publicList() {
		if refused != "" {
			return l.refused(refused)
		}
		for i, m := range models {
			say(l.e, "llm: model %s: a test request got %s", m, answers[i].detail)
		}
		say(l.e, box.KeyInDoubt)
		return false
	}
	var missing []string
	for i, m := range models {
		kind, detail := answers[i].kind, answers[i].detail
		switch kind {
		case "ok":
		case "quota":
			say(l.e, "llm: WARNING model %s: the provider refused a test request for lack of balance (%s). Runs on this model are blocked until the account has credit.", m, detail)
		default:
			if len(listed) > 0 && !slices.Contains(listed, m) {
				missing = append(missing, m)
			} else {
				say(l.e, "llm: note model %s: a test request got %s. This does not mean the key is bad", m, detail)
			}
		}
	}
	if len(missing) > 0 {
		say(l.e, "llm: model %s is not listed by the provider", strings.Join(missing, " "))
		return false
	}
	if len(models) > 0 {
		say(l.e, "llm: ok (%s)", strings.Join(models, ", "))
	} else {
		say(l.e, "llm: ok")
	}
	return true
}

// refused says that the provider refuses the key, in the line that the installer reads (creds.keyRefused); any other
// failure leaves the key in doubt.
func (l *llm) refused(code string) bool {
	say(l.e, "llm: the provider refused the key (HTTP %s)", code)
	return false
}

var (
	// words that name the key as bad: OpenAI's and xAI's, Kimi's and Groq's codes, Google's (not valid, leaked)
	badKey = regexp.MustCompile(`(?i)(incorrect|invalid|wrong)[ _-]?(api[ _-]?key|access[ _-]?token)|` +
		`(api[ _-]?key|access[ _-]?token)[ _-]?(you provided )?(is )?(not valid|invalid)|api key was reported as leaked`)
	// OpenAI's 401s for a good key: a restricted key's scopes, the caller's address
	goodKey = regexp.MustCompile(`(?i)missing scopes|insufficient permissions|ip (address )?(is )?not (authorized|allowed)`)
)

// keyRefused: the answer says that the key is bad: a 4xx whose words say so (xAI and Google answer 400), or a 401 that
// names no other cause. A 403 alone does not: it is a region, a permission, a plan or an address.
func keyRefused(code string, body []byte) bool {
	if len(code) != 3 || code[0] != '4' {
		return false
	}
	return badKey.Match(body) || code == "401" && !goodKey.Match(body)
}

func modelIDs(body []byte) []string {
	var list struct {
		Data any `json:"data"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil
	}
	items, _ := list.Data.([]any)
	var ids []string
	for _, item := range items {
		obj, _ := item.(map[string]any)
		switch id := obj["id"].(type) {
		case string:
			ids = append(ids, id)
		case nil, bool:
			if id == true {
				ids = append(ids, "true")
			}
		default:
			b, _ := json.Marshal(id)
			ids = append(ids, string(b))
		}
	}
	return ids
}

var quota = regexp.MustCompile(`(?i)insufficient[ _-]?(balance|funds|quota|credits?)|no resource package|(credit|account) balance (is )?too low|exceeded your (current )?quota|quota (exceeded|exhausted|reached)|out of (credits?|balance)|please recharge`)

// answer is one model's: kind ok, quota or other, its detail, the status of an answer that refuses the key, and whether
// it was a 401 or a 403 (denied: the key, or what it may do).
type answer struct {
	kind, detail, refused string
	denied                bool
}

func (l *llm) model(m string) answer {
	message := box.NewObject()
	message.Set("role", "user")
	message.Set("content", "ok")
	request := box.NewObject()
	request.Set("model", m)
	request.Set("messages", []any{message})
	request.Set("max_tokens", 1)
	payload := strings.TrimSuffix(string(box.FormatCompact(request)), "\n")
	code, body := l.request(sys.HTTPRequest{Method: "POST", URL: l.base + "/chat/completions",
		Header: map[string]string{"Content-Type": "application/json", "Accept": "application/json"}, Body: []byte(payload),
		Timeout: 40 * time.Second})
	// scrubbed before the cut: a key crossing the cut would print its first part
	detail := strings.TrimRight(cut(l.key.Scrub(errorMessage(body)), 400), "\n")
	if detail == "" {
		detail = strings.TrimRight(cut(l.key.Scrub(string(body)), 200), "\n")
	}
	detail = printable(detail)
	if len(detail) > 160 {
		detail = detail[:160]
	}
	if len(code) == 3 && code[0] == '2' {
		return answer{kind: "ok"}
	}
	if code == "402" || quota.MatchString(detail) {
		return answer{kind: "quota", detail: fmt.Sprintf("HTTP %s: %s", code, detail)}
	}
	if code == "" {
		code = "none"
	}
	a := answer{kind: "other", detail: fmt.Sprintf("HTTP %s: %s", code, detail), denied: code == "401" || code == "403"}
	if keyRefused(code, body) {
		a.refused = code
	}
	return a
}

func errorMessage(body []byte) string {
	doc, err := box.ParseDoc(body)
	if err != nil {
		return ""
	}
	obj, ok := doc.(*box.Object)
	if !ok {
		return ""
	}
	present := func(v any, ok bool) bool { return ok && v != nil && v != false }
	var pick any
	found := false
	if e, ok := obj.Get("error"); ok {
		if eo, isObj := e.(*box.Object); isObj {
			if msg, has := eo.Get("message"); present(msg, has) {
				pick, found = msg, true
			}
		}
		if !found && present(e, ok) {
			pick, found = e, true
		}
	}
	if !found {
		if msg, has := obj.Get("message"); present(msg, has) {
			pick, found = msg, true
		}
	}
	if !found {
		return ""
	}
	text, isString := pick.(string)
	if !isString {
		text = strings.TrimSuffix(string(box.FormatCompact(pick)), "\n")
	}
	return text + "\n"
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func printable(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x20 && c < 0x7f {
			b.WriteByte(c)
		}
	}
	return b.String()
}
