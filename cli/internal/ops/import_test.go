package ops

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// No value, nor part of one, is in an answer, the audit trail or a command line.

var importText = "# the app's settings\n" +
	"STRIPE_SECRET_KEY=" + fixtureKey + "\n" + // 2: a catalog's secret
	"STRIPE_PUBLISHABLE_KEY=pk_test_publishable\n" + // 3: the catalog's plain setting
	"APP_MODE=staging\n" + // 4: abox does not know it
	"ACME_TOKEN=\"" + fixtureToken + "\"\n" + // 5: it looks secret
	"not a line\n" + // 6: not NAME=value
	"OPENCODE_PORT=4096\n" // 7: a name abox refuses

func importArgs(repo, step, text, more string) string {
	return `{"repo":"` + repo + `","step":"` + step + `","text":` + jsonString(text) + more + `}`
}

func jsonString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

func (w *credWorld) importPlan(repo, text string) (*ImportPlan, string) {
	w.t.Helper()
	a, line := w.ask("secret.import", importArgs(repo, "plan", text, ""))
	if !a.OK {
		w.t.Fatalf("the plan step: %s", line)
	}
	return a.Result.(*ImportPlan), line
}

func entryWords(p *ImportPlan) []string {
	var out []string
	for _, e := range p.Entries {
		s := e.Name + "@" + strconv.Itoa(e.Line) + " " + e.Class + " " + strings.Join(e.Hosts, ",")
		if e.Hard {
			s += " hard"
		}
		if e.Replaces {
			s += " replaces"
		}
		out = append(out, s+": "+e.Reason)
	}
	return out
}

// The plan step writes nothing; its digest is the text's and the repository's.
func TestAnImportIsPreviewedWithNoValueAndNothingWritten(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, line := w.importPlan("o/r", importText)
	want := []string{
		"STRIPE_SECRET_KEY@2 secret api.stripe.com: Stripe's key",
		"STRIPE_PUBLISHABLE_KEY@3 plain : Stripe's setting, not a secret",
		"APP_MODE@4 skip : abox does not know it: choose plain for a value the agents may read, secret for one sent to its hosts only",
		"ACME_TOKEN@5 skip : looks secret, and abox does not know its host",
		"OPENCODE_PORT@7 skip  hard: OPENCODE_PORT is reserved: abox and the agents' tools rely on it",
	}
	if got := entryWords(p); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(p.Problems) != 1 || p.Problems[0].Line != 6 || p.Problems[0].Name != "" || p.Problems[0].Problem != "not a NAME=value line" {
		t.Errorf("the problems: %+v", p.Problems)
	}
	if p.Repo != "o/r" || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(p.Digest) {
		t.Errorf("the repository and digest: %q %q", p.Repo, p.Digest)
	}
	if again, _ := w.importPlan("o/r", importText); again.Digest != p.Digest {
		t.Error("the same text planned twice has two digests")
	}
	if other, _ := w.importPlan("o/other", importText); other.Digest == p.Digest {
		t.Error("another repository's plan has the same digest")
	}
	// the digest is keyed: not the text's plain sha256, and another key makes another
	plain := sha256.Sum256([]byte("o/r\n" + importText))
	keyFile := filepath.Join(w.d.P.StateDir, ImportKeyFile)
	if info, err := os.Stat(keyFile); err != nil || info.Mode().Perm() != 0o600 || info.Size() != 32 || p.Digest == hex.EncodeToString(plain[:]) {
		t.Fatalf("the key %v %v, or the digest is the plain hash", info, err)
	}
	if err := os.WriteFile(keyFile, bytes.Repeat([]byte{7}, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, _ := w.importPlan("o/r", importText); again.Digest == p.Digest {
		t.Error("another key made the same digest")
	}
	if _, err := os.Stat(box.RepoEnvFile(w.d.P, "o/r")); !os.IsNotExist(err) {
		t.Errorf("the plan wrote the agents' file: %v", err)
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			t.Errorf("the plan sealed: %s", c)
		}
	}
	if _, err := os.Stat(filepath.Join(w.d.P.Credstore)); err == nil {
		entries, _ := os.ReadDir(w.d.P.Credstore)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "secret_") {
				t.Errorf("the plan left a credential: %s", e.Name())
			}
		}
	}
	w.swept(line)
}

// A name given twice is a hard skip (the values' store refuses a batch that names a variable twice).
func TestAnImportSaysTheNamesItCannotTakeAndTheValuesItReplaces(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	if a, line := w.ask("secret.put", `{"repo":"o/r","values":[{"name":"APP_MODE","class":"plain","value":"staging"}]}`); !a.OK {
		t.Fatalf("%s", line)
	}
	if err := os.MkdirAll(w.d.P.Etc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(box.ProviderEnvFile(w.d.P), []byte("ACME_API_KEY acme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, line := w.importPlan("O/R", "APP_MODE=prod\nSENTRY_DSN=https://k@o1.ingest.sentry.io/1\nAPP_MODE=dev\nACME_API_KEY="+fixtureKey+"\n")
	want := []string{
		"APP_MODE@1 skip  hard replaces: APP_MODE is given twice (lines 1 and 3): one may be imported",
		"SENTRY_DSN@2 skip : looks secret, and abox does not know its host",
		"APP_MODE@3 skip  hard replaces: APP_MODE is given twice (lines 1 and 3): one may be imported",
		"ACME_API_KEY@4 skip  hard: ACME_API_KEY is reserved on this box, because a provider's key sets it",
	}
	if got := entryWords(p); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var problems []string
	for _, pr := range p.Problems {
		problems = append(problems, strconv.Itoa(pr.Line)+" "+pr.Name+": "+pr.Problem)
	}
	if strings.Join(problems, ";") != "1 APP_MODE: APP_MODE is given twice (lines 1 and 3): one may be imported;"+
		"3 APP_MODE: APP_MODE is given twice (lines 1 and 3): one may be imported" {
		t.Errorf("the problems: %v", problems)
	}
	w.swept(line)
}

func importChoices(digest, choices string) string {
	return `,"digest":"` + digest + `","choices":[` + choices + `]`
}

// The audit has a line per step (names and classes only); the store writes none.
func TestAnImportPutsTheChoicesOfItsPlan(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, planLine := w.importPlan("o/r", importText)
	a, line := w.ask("secret.import", importArgs("o/r", "apply", importText, importChoices(p.Digest,
		`{"name":"APP_MODE","class":"plain"},{"name":"STRIPE_SECRET_KEY","class":"secret","hosts":["api.stripe.com"]}`)))
	if !a.OK {
		t.Fatalf("%s", line)
	}
	r := a.Result.(*repoflow.PutResult)
	var put []string
	for _, v := range r.Put {
		put = append(put, v.Name+"="+v.Class+" "+strings.Join(v.Hosts, ","))
	}
	if r.Repo != "o/r" || strings.Join(put, ";") != "STRIPE_SECRET_KEY=secret api.stripe.com;APP_MODE=plain " || !r.ProxyRestarted {
		t.Errorf("the values put: %s", line)
	}
	w.sealedOnStdin(fixtureKey)
	env, err := os.ReadFile(box.RepoEnvFile(w.d.P, "o/r"))
	if err != nil || !strings.Contains(string(env), "APP_MODE=staging") || strings.Contains(string(env), fixtureKey) ||
		strings.Contains(string(env), "ACME") || strings.Contains(string(env), "PUBLISHABLE") {
		t.Errorf("the agents' file: %v %q", err, env)
	}
	var got []string
	for _, e := range w.audit() {
		got = append(got, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	if strings.Join(got, ";") != "secret.import ok repo=o/r step=plan;"+
		"secret.import ok repo=o/r step=apply values=APP_MODE=plain,STRIPE_SECRET_KEY=secret" {
		t.Errorf("the audit: %v", got)
	}
	w.swept(planLine, line)
}

func (w *credWorld) nothingImported() {
	w.t.Helper()
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			w.t.Errorf("a value was sealed: %s", c)
		}
	}
	if _, err := os.Stat(box.RepoEnvFile(w.d.P, "o/r")); !os.IsNotExist(err) {
		w.t.Errorf("the agents' file was written: %v", err)
	}
}

func TestAnImportWhoseTextChangedIsAConflict(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, planLine := w.importPlan("o/r", importText)
	lines := []string{planLine}
	choice := importChoices(p.Digest, `{"name":"APP_MODE","class":"plain"}`)
	for what, args := range map[string]string{
		"a changed text":      importArgs("o/r", "apply", importText+"MORE=1\n", choice),
		"another repository":  importArgs("o/other", "apply", importText, choice),
		"another plan's text": importArgs("o/r", "apply", strings.Replace(importText, "staging", "prod", 1), choice),
	} {
		a, line := w.ask("secret.import", args)
		lines = append(lines, line)
		if a.OK || a.Error.Kind != KindConflict || !strings.Contains(a.Error.Detail, "Preview it again") {
			t.Errorf("%s: %s", what, line)
		}
	}
	w.nothingImported()
	w.swept(lines...)
}

func TestAnImportsChoicesAreCheckedBeforeAnythingIsSealed(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, planLine := w.importPlan("o/r", importText)
	lines := []string{planLine}
	apply := func(choices string) string {
		return importArgs("o/r", "apply", importText, importChoices(p.Digest, choices))
	}
	stripe := `{"name":"STRIPE_SECRET_KEY","class":"secret","hosts":["api.stripe.com"]}`
	for args, want := range map[string]string{
		apply(stripe + `,{"name":"NOT_THERE","class":"plain"}`):                 "NOT_THERE is not a variable of the text",
		apply(stripe + `,{"name":"OPENCODE_PORT","class":"plain"}`):             "OPENCODE_PORT can only be skipped: OPENCODE_PORT is reserved",
		apply(stripe + `,` + stripe):                                            "STRIPE_SECRET_KEY is chosen twice",
		apply(stripe + `,{"name":"APP_MODE","class":"skip"}`):                   "class is secret or plain",
		apply(stripe + `,{"name":"APP_MODE","class":"plain","hosts":["a.io"]}`): "APP_MODE is a plain value, so it has no hosts",
		apply(``): "choices name the variables to import",
		importArgs("o/r", "apply", importText, `,"digest":"`+p.Digest+`"`):    "choices name the variables to import",
		importArgs("o/r", "apply", importText, `,"choices":[`+stripe+`]`):     "digest is the preview's",
		importArgs("o/r", "plan", importText, `,"digest":"`+p.Digest+`"`):     "digest and choices are for step apply only",
		importArgs("o/r", "plan", importText, `,"choices":[]`):                "digest and choices are for step apply only",
		importArgs("o/r", "dry", importText, ""):                              "step is plan or apply",
		importArgs("nope", "plan", importText, ""):                            "repo is OWNER/REPO",
		`{"repo":"o/r","step":"plan"}`:                                        "text is the dotenv file's text",
		importArgs("o/r", "plan", strings.Repeat("A=1\n", importMax/4+1), ""): "text is longer than 262144 bytes",
	} {
		a, line := w.ask("secret.import", args)
		lines = append(lines, line)
		if a.OK || a.Error.Kind != KindBadRequest || !strings.HasPrefix(a.Error.Detail, want) {
			t.Errorf("want %q: %s", want, line)
		}
	}
	w.nothingImported()
	w.swept(lines...)
}

func TestAnImportedSecretWithoutHostsIsRefused(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, planLine := w.importPlan("o/r", importText)
	a, line := w.ask("secret.import", importArgs("o/r", "apply", importText, importChoices(p.Digest,
		`{"name":"APP_MODE","class":"plain"},{"name":"ACME_TOKEN","class":"secret"}`)))
	if a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "ACME_TOKEN") ||
		!strings.HasSuffix(a.Error.Detail, ". Nothing was changed") {
		t.Errorf("a secret without hosts: %s", line)
	}
	w.nothingImported()
	w.swept(planLine, line)
}

// Broken lines: a multi-line value, an unclosed quote.
func TestAnImportsBrokenLinesAreProblems(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	text := "APP_MODE=staging\nSPLIT=\"one\\ntwo\"\nAPP_MODE=\"a\\nb\"\nBROKEN=\"never closed\n"
	p, line := w.importPlan("o/r", text)
	if got := entryWords(p); strings.Join(got, ";") != "APP_MODE@1 skip : abox does not know it: choose plain for a value the agents may read, secret for one sent to its hosts only" {
		t.Errorf("the entries: %v", got)
	}
	var problems []string
	for _, pr := range p.Problems {
		problems = append(problems, strconv.Itoa(pr.Line)+" "+pr.Name+": "+pr.Problem)
	}
	if strings.Join(problems, ";") != "2 SPLIT: its value spans several lines (a repository value is one line);"+
		"3 APP_MODE: its value spans several lines (a repository value is one line);4 BROKEN: its quote is not closed" {
		t.Errorf("the problems: %v", problems)
	}
	a, apply := w.ask("secret.import", importArgs("o/r", "apply", text,
		importChoices(p.Digest, `{"name":"BROKEN","class":"plain"}`)))
	if a.OK || a.Error.Kind != KindBadRequest || a.Error.Detail != "BROKEN is not a variable of the text" {
		t.Errorf("a broken line chosen: %s", apply)
	}
	// the name of a broken line is not given twice: its readable line is the one imported
	a, put := w.ask("secret.import", importArgs("o/r", "apply", text, importChoices(p.Digest, `{"name":"APP_MODE","class":"plain"}`)))
	if !a.OK || len(a.Result.(*repoflow.PutResult).Put) != 1 {
		t.Fatalf("the readable line chosen: %s", put)
	}
	if env, err := os.ReadFile(box.RepoEnvFile(w.d.P, "o/r")); err != nil || !strings.Contains(string(env), "\nAPP_MODE=staging\n") {
		t.Errorf("the agents' file: %v %q", err, env)
	}
	w.swept(line, apply, put)
}

// A reason built from every line of a repeated name took 6 GiB for 8,000 lines of `A=`.
func TestANameGivenManyTimesIsSaidInFewWords(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	p, line := w.importPlan("o/r", "A=1\nB=2\nA=3\nA=4\n")
	if got := p.Entries[0].Reason; got != "A is given 3 times (lines 1, 3 and 4): one may be imported" {
		t.Errorf("three times: %q", got)
	}
	p, line = w.importPlan("o/r", strings.Repeat("A=1\n", importMaxEntries))
	want := "A is given 500 times (lines 1, 2, 3 and 497 more): one may be imported"
	if len(p.Entries) != importMaxEntries || p.Entries[499].Reason != want || p.Problems[0].Problem != want || len(line) > 256<<10 {
		t.Errorf("%d entries, %d bytes, the last: %.200q", len(p.Entries), len(line), p.Entries[len(p.Entries)-1].Reason)
	}
}

// Refused before its plan, naming the command that takes more: 5,800 variables passed the answer limit.
func TestATextOfTooManyVariablesIsRefused(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	text := strings.Repeat("A=1\n", importMaxEntries-1) + "# a comment\n\nnot a line\nB=2\n"
	if a, line := w.ask("secret.import", importArgs("o/r", "plan", text, "")); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "the text has 501 variables and other lines. The web imports 500 at most. Run abox secret import o/r --from FILE to import more" {
		t.Errorf("%.300s", line)
	}
	w.nothingImported()
}
