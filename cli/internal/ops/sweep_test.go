package ops

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/testkey"
)

// Every operation is asked with a fixture secret in each value field; no answer, audit line, probe record, output or
// command line may hold one.

var fixtureValue = testkey.Of("stripe-live", "S6fixtureValue0123456789")

// Texts that hold a secret: refused, the value never quoted back.
var sweepPiece = "---\nname: leaky\ndescription: A skill with a key in it.\n---\n\n# leaky\n\nPay with " + fixtureValue + " here.\n"

var sweepPrompt = "Build {{ISSUE_JSON}}.\nUse the key " + fixtureValue + " for the payments.\n"

var sweepDotenv = "STRIPE_SECRET_KEY=" + fixtureValue + "\nACME_API_KEY=" + fixtureKey + "\nACME_TOKEN=\"" + fixtureToken +
	"\"\nAPP_MODE=staging\n"

var sweepConfig = `{
  "schema_version": 4,
  "admin_user": "tester",
  "repos": [
    {
      "slug": "o/r",
      "base": "main"
    }
  ],
  "limits": {},
  "providers": {
    "acme": {
      "settings": {
        "baseURL": "https://u:` + fixtureValue + `@llm.acme.test/v1"
      },
      "env": [
        "ACME_API_KEY"
      ]
    }
  },
  "extensions": {
    "opencode": {
      "models": {
        "default": "deepseek/deepseek-flash"
      }
    }
  }
}`

var sweepFakePEM = quoted("-----BEGIN PUBLIC KEY-----\n" + fixtureValue + "\n-----END PUBLIC KEY-----\n")

// sweepTable: "$digest" is the digest of the answer before; "$NAME" a value the row's setup made.
var sweepTable = map[string][]string{
	"audit.list":           {`{"n":50}`},
	"auth.status":          {`null`},
	"auth.test":            {`{}`},
	"auth.set":             {`{"name":"hello_db"}`},
	"backup.status":        {`null`},
	"catalog.models":       {`null`},
	"config.backups":       {`null`},
	"config.deployed":      {`null`},
	"config.read":          {`null`},
	"config.validate":      {`{"text":` + quoted(sweepConfig) + `}`},
	"config.replace":       {`{"text":` + quoted(sweepConfig) + `,"step":"plan"}`},
	"config.restore":       {`{"stamp":"20261110T120000.000Z","step":"plan"}`},
	"config.state":         {`{}`, `{"files":true}`},
	"config.write":         {`{"remove":["config.json"]}`},
	"doctor.report":        {`null`},
	"ext.list":             {`null`},
	"ext.status":           {`{"id":"mise"}`},
	"ext.add":              {`{"id":"mise","step":"plan"}`, `{"id":"mise","step":"apply","digest":"$digest"}`},
	"ext.update":           {`{"id":"outside-hello","step":"plan"}`, `{"id":"outside-hello","step":"apply","digest":"$digest"}`},
	"ext.stage":            {`{"url":"https://example.com/acme/outside-hello@v2.0.0","step":"plan"}`, `{"id":"outside-hello","step":"apply","digest":"$digest"}`},
	"ext.remove":           {`{"id":"mise","step":"plan"}`},
	"ext.purge":            {`{"id":"mise","confirm":"mise"}`},
	"ext.backup":           {`{"id":"mise"}`},
	"ext.restore":          {`{"id":"mise"}`},
	"journal.read":         {`{"units":["agentd"],"lines":20}`},
	"logs.list":            {`null`},
	"logs.read":            {`{"name":"upgrade-20261119T000000Z.log","lines":2000}`},
	"limits.set":           {`{"values":{"max_fix_loops":3},"step":"plan"}`, `{"values":{"max_fix_loops":3},"step":"apply","digest":"$digest"}`},
	"model.show":           {`null`},
	"model.set":            {`{"target":"small","ref":"acme/big","step":"plan"}`, `{"target":"small","ref":"acme/big","step":"apply","digest":"$digest"}`},
	"harness.show":         {`null`},
	"harness.status":       {`null`, `{"id":"opencode","checks":true}`},
	"harness.signin":       {`{"id":"opencode"}`, `{"id":"claude-code"}`},
	"harness.default":      {`{"id":"opencode","step":"plan"}`, `{"id":"opencode","step":"apply","digest":"$digest"}`},
	"harness.files_list":   {`null`},
	"harness.files_read":   {`{"kind":"command","name":"leaky"}`},
	"harness.files_write":  {`{"kind":"command","name":"leaky","text":` + quoted(sweepPiece) + `,"step":"plan"}`},
	"harness.files_remove": {`{"kind":"command","name":"leaky","step":"plan"}`},
	"standby.on":           {`null`},
	"prompts.list":         {`null`},
	"prompts.read":         {`{"name":"run/build"}`},
	"prompts.backups":      {`{"name":"run/build"}`},
	"prompts.write":        {`{"name":"run/build","text":` + quoted(sweepPrompt) + `,"base":"","step":"plan"}`},
	"prompts.reset":        {`{"name":"run/build","step":"plan"}`},
	"prompts.restore":      {`{"name":"run/build","stamp":"20261110T120000.000Z","step":"plan"}`},
	"prompts.keep":         {`{"name":"run/build"}`},
	"standby.off":          {`null`},
	"sources.skip":         {`null`},
	"task.list":            {`null`},
	"task.show":            {`{"task":"github:o/r#5"}`},
	"task.stop":            {`{"run":"20261110120000000-0123abcd"}`},
	"task.retry":           {`{"run":"20261110120000000-0123abcd","message":"again"}`},
	"task.steer":           {`{"task":"github:o/r#5","text":"smaller"}`},
	"task.pause":           {`{"task":"github:o/r#5"}`},
	"task.resume":          {`{"task":"github:o/r#5","text":"add a test","budget":10}`},
	"task.handoff":         {`{"task":"github:o/r#5","n":3}`},
	"task.decisions":       {`{"task":"github:o/r#5"}`},
	"task.go":              {`{"task":"github:o/r#5","budget":3,"gates":"phase"}`},
	"provider.list":        {`null`},
	"provider.test":        {`{"id":"acme"}`},
	"provider.login":       {`{"id":"acme","key":"` + fixtureValue + `","test":true}`},
	"provider.logout":      {`{"id":"acme"}`},
	"people.list":          {`null`},
	"people.add":           {`{"name":"alice","ids":["github:alice"],"step":"plan"}`, `{"name":"alice","ids":["github:alice"],"step":"apply","digest":"$digest"}`},
	"people.remove":        {`{"id":"github:bob","step":"plan"}`, `{"id":"github:bob","step":"apply","digest":"$digest"}`},
	"projects.list":        {`null`},
	"projects.add":         {`{"name":"shop","repos":["o/r"],"step":"plan"}`, `{"name":"shop","repos":["o/r"],"step":"apply","digest":"$digest"}`},
	"projects.set":         {`{"name":"shop","timeout_min":30,"step":"plan"}`, `{"name":"shop","timeout_min":30,"step":"apply","digest":"$digest"}`},
	"projects.remove":      {`{"name":"shop","step":"plan"}`, `{"name":"shop","step":"apply","digest":"$digest"}`},
	"projects.rename":      {`{"name":"shop","new":"store","step":"plan"}`, `{"name":"shop","new":"store","step":"apply","digest":"$digest"}`},
	"repos.list":           {`null`},
	"repos.candidates":     {`null`},
	"repos.inspect":        {`{"slug":"o/r"}`},
	"repos.host":           {`null`},
	"repos.add":            {`{"slug":"o/s","base":"main","step":"plan"}`, `{"slug":"o/s","base":"main","step":"apply","digest":"$digest"}`},
	"repos.set":            {`{"slug":"o/r","fields":{"timeout_min":30},"step":"plan"}`, `{"slug":"o/r","fields":{"timeout_min":30},"step":"apply","digest":"$digest"}`},
	"repos.remove":         {`{"slug":"o/r","step":"plan"}`, `{"slug":"o/r","step":"apply","digest":"$digest"}`},
	"secret.list":          {`{"repo":"o/r"}`, `{}`},
	"secret.put": {`{"repo":"o/r","values":[{"name":"PAY_KEY","class":"secret","value":"` + fixtureValue + `","hosts":["api.example.com"]}]}`,
		`{"repo":"o/r","values":[{"name":"APP_KEY","class":"plain","value":"` + fixtureValue + `"}]}`},
	"session.prepare": {`{"unit":"o/r"}`},
	"session.prefs":   {`{"git_name":"Ada","git_email":"ada@example.test"}`},
	"session.push":    {`{"unit":"o/r","title":"the work","pr":true}`},
	"skills.state":    {`{}`, `{"files":true}`},
	"skills.write":    {`{"remove":["nothere"]}`},
	"secret.remove":   {`{"repo":"o/r","name":"ACME_TOKEN"}`},
	"secret.import": {`{"repo":"o/r","step":"plan","text":` + quoted(sweepDotenv) + `}`,
		`{"repo":"o/r","step":"apply","text":` + quoted(sweepDotenv) + `,"digest":"$digest","choices":[{"name":"STRIPE_SECRET_KEY","class":"secret","hosts":["api.stripe.com"]}]}`},
}

var sweepSetup = map[string]func(w *credWorld) map[string]string{
	"people.add": func(w *credWorld) map[string]string { w.withRepoHost(); return nil },
	"people.remove": func(w *credWorld) map[string]string {
		w.withRepoHost()
		w.planThenApply("people.add", `{"name":"bob","ids":["github:bob"]}`)
		return nil
	},
	"projects.set":    sweepProject,
	"projects.remove": sweepProject,
	"projects.rename": sweepProject,
	"ext.update": func(w *credWorld) map[string]string {
		w.addHello("git", "main")
		w.gitServes(strings.Repeat("cd", 20))
		return nil
	},
	"ext.stage": func(w *credWorld) map[string]string {
		w.gitServes(strings.Repeat("cd", 20))
		return nil
	},
	"prompts.list":    func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.read":    func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.backups": func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.write":   func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.reset":   func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.restore": func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"prompts.keep":    func(w *credWorld) map[string]string { w.promptDefaults(); return nil },
	"logs.read": func(w *credWorld) map[string]string {
		w.logFile("upgrade-20261119T000000Z.log", `{"level":"info","token":"`+fixtureToken+`"}`+"\nAuthorization: Bearer "+fixtureKey+
			"\nSTRIPE_SECRET_KEY="+fixtureValue+"\n", time.Hour)
		return nil
	},
	"journal.read": func(w *credWorld) map[string]string {
		w.h.Runner.On("journalctl").Prints(journalLine(1, `{"level":"info","token":"`+fixtureToken+`"}`) +
			journalLine(2, "Authorization: Bearer "+fixtureKey) + journalLine(3, "STRIPE_SECRET_KEY="+fixtureValue))
		return nil
	},
}

func sweepProject(w *credWorld) map[string]string {
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/r"]}`)
	return nil
}

func sweepWorld(t *testing.T) *credWorld {
	t.Helper()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.probeAnswers(0, "login=octocat\nexpires_in_days=30\n")
	w.planThenApply("repos.add", `{"slug":"o/r"}`)
	for _, seed := range [][2]string{
		{"secret.put", `{"repo":"o/r","values":[{"name":"ACME_TOKEN","class":"secret","value":"` + fixtureKey + `","hosts":["api.example.com"]}]}`},
		{"provider.login", `{"id":"acme","key":"` + fixtureKey + `","test":false}`},
	} {
		if a, line := w.ask(seed[0], seed[1]); !a.OK {
			t.Fatalf("the seed's %s: %s", seed[0], line)
		}
	}
	return w
}

func digestOfAnswer(line string) string {
	var a struct {
		Result struct {
			Digest string `json:"digest"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(line), &a)
	return a.Result.Digest
}

// Each row's first request reaches the operation (no bad request).
func TestEveryOperationIsSwept(t *testing.T) {
	t.Parallel()
	var names []string
	for _, op := range released() {
		if op.Stream != nil {
			continue
		}
		names = append(names, op.Name)
		if _, ok := sweepTable[op.Name]; !ok {
			t.Errorf("%s has no row in the sweep's table (sweep_test.go)", op.Name)
		}
	}
	for name := range sweepTable {
		if !slices.Contains(names, name) {
			t.Errorf("the sweep's table has a row for %s, which the catalog has not", name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		rows, ok := sweepTable[name]
		if !ok {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each row owns its world
			w := sweepWorld(t)
			values := map[string]string{}
			if setup := sweepSetup[name]; setup != nil {
				values = setup(w)
			}
			var lines []string
			digest := ""
			for i, args := range rows {
				args = strings.ReplaceAll(args, "$digest", digest)
				for k, v := range values {
					args = strings.ReplaceAll(args, k, v)
				}
				a, line := w.ask(name, args)
				lines = append(lines, line)
				if i == 0 && !a.OK && a.Error.Kind == KindBadRequest {
					t.Errorf("the row's first request is a bad request, so it sweeps nothing of the operation's: %s", line)
				}
				digest = digestOfAnswer(line)
				t.Log(strings.NewReplacer(fixtureValue, "<V>", fixtureKey, "<K>", fixtureToken, "<T>").Replace(line))
			}
			w.swept(lines...)
		})
	}
}
