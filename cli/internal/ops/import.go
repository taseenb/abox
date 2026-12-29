package ops

import (
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// secret.import: a repository's values from a dotenv text. The plan answers never a value; the apply checks the text
// is the plan's. The text is a secret, wiped when the operation ends.

func init() {
	register(&Op{Name: "secret.import", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: valuesTimeout,
		Decode: strict[ImportArgs], Run: typed(secretImport), AuditArgs: importAudit})
}

// importMax keeps the request under the web's body and the helper's line limits (1 MiB each) after JSON's escapes.
const importMax = 256 << 10

// importMaxEntries keeps the plan's answer well under the web's 1 MiB and the apply within the values' 5 minutes.
const importMaxEntries = 500

type ImportArgs struct {
	Repo    string         `json:"repo"`
	Step    string         `json:"step"`
	Text    Secret         `json:"text"`
	Digest  string         `json:"digest"`
	Choices []ImportChoice `json:"choices"`
}

type ImportChoice struct {
	Name  string   `json:"name"`
	Class string   `json:"class"`
	Hosts []string `json:"hosts"`
}

type ImportPlan struct {
	Repo     string          `json:"repo"`
	Entries  []ImportEntry   `json:"entries"`
	Problems []ImportProblem `json:"problems"`
	Digest   string          `json:"digest"`
}

// ImportEntry.Hard: a name abox refuses (reserved on this box, or given twice) can only be skipped.
type ImportEntry struct {
	Name     string   `json:"name"`
	Line     int      `json:"line"`
	Class    string   `json:"class"`
	Hosts    []string `json:"hosts,omitempty"`
	Reason   string   `json:"reason"`
	Hard     bool     `json:"hard"`
	Replaces bool     `json:"replaces"`
}

type ImportProblem struct {
	Line    int    `json:"line"`
	Name    string `json:"name,omitempty"`
	Problem string `json:"problem"`
}

const ImportKeyFile = "import.key"

// importKey: of two first imports at once the last written is the key; a plan under the other is stale.
func importKey(d Deps) ([]byte, error) {
	path := filepath.Join(d.P.StateDir, ImportKeyFile)
	if key, err := d.S.FS.ReadFileLimit(path, 64); err == nil && len(key) == 32 {
		return key, nil
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	s := secret.New(fresh)
	clear(fresh)
	defer s.Destroy()
	if err := d.S.FS.WriteSecret(path, s, 0o600); err != nil {
		return nil, err
	}
	key, err := d.S.FS.ReadFileLimit(path, 64)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%s is not 32 bytes", path)
	}
	return key, nil
}

func secretImport(ctx context.Context, d Deps, args ImportArgs) (any, error) {
	defer args.Text.Destroy()
	switch {
	case !box.ValidRepoSlug(args.Repo):
		return nil, BadRequest("repo is OWNER/REPO")
	case !args.Text.Given():
		return nil, BadRequest("text is the dotenv file's text")
	case args.Text.Len() > importMax:
		return nil, BadRequest("text is longer than %d bytes", importMax)
	}
	s, err := repoflow.OpenValues(ctx, d.env())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	key, err := importKey(d)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "could not read the import's key: " + err.Error(), Err: err}
	}
	entries, digest := sys.ParseDotenvText(args.Repo, args.Text.Secret, key)
	clear(key)
	defer func() {
		for _, e := range entries {
			e.Value.Destroy()
		}
	}()
	if len(entries) > importMaxEntries {
		return nil, Refused("the text has %d variables and other lines. The web imports %d at most. Run abox secret import %s --from FILE to import more",
			len(entries), importMaxEntries, args.Repo)
	}
	switch args.Step {
	case StepPlan:
		if args.Digest != "" || args.Choices != nil {
			return nil, BadRequest("digest and choices are for step apply only")
		}
		return importPlan(s, args.Repo, entries, digest)
	case StepApply:
		if args.Digest == "" {
			return nil, BadRequest("digest is the preview's")
		}
		if len(args.Choices) == 0 {
			return nil, BadRequest("choices name the variables to import")
		}
		if args.Digest != digest {
			return nil, Conflict("the text or the repository changed since its preview. Preview it again")
		}
		plan, err := importPlan(s, args.Repo, entries, digest)
		if err != nil {
			return nil, err
		}
		return importApply(ctx, s, args.Repo, entries, plan, args.Choices)
	}
	return nil, BadRequest("step is plan or apply")
}

func importApply(ctx context.Context, s *repoflow.Values, repo string, entries []sys.DotenvEntry, plan *ImportPlan,
	choices []ImportChoice) (*repoflow.PutResult, error) {
	planned := map[string]ImportEntry{}
	for _, e := range plan.Entries {
		planned[e.Name] = e
	}
	chosen := map[string]ImportChoice{}
	for _, c := range choices {
		e, ok := planned[c.Name]
		switch {
		case !ok:
			return nil, BadRequest("%s is not a variable of the text", repoflow.NameWord(c.Name))
		case e.Hard:
			return nil, BadRequest("%s can only be skipped: %s", c.Name, e.Reason)
		case chosen[c.Name].Name != "":
			return nil, BadRequest("%s is chosen twice", c.Name)
		case c.Class != box.ClassSecret && c.Class != box.ClassPlain:
			return nil, BadRequest("class is secret or plain")
		case c.Class == box.ClassPlain && len(c.Hosts) > 0:
			return nil, BadRequest("%s is a plain value, so it has no hosts", c.Name)
		}
		chosen[c.Name] = c
	}
	var specs []repoflow.Spec
	var values []secret.Secret
	for _, e := range entries {
		c, ok := chosen[e.Name]
		if !ok || e.Name == "" || e.Problem != "" {
			continue
		}
		specs = append(specs, repoflow.Spec{Name: c.Name, Class: c.Class, Hosts: c.Hosts})
		values = append(values, e.Value)
	}
	res, err := s.Put(ctx, repo, specs, values)
	return res, valuesError(err)
}

// importPlan makes a name this box reserves or the text gives twice a hard skip (the store would refuse the batch).
func importPlan(s *repoflow.Values, repo string, entries []sys.DotenvEntry, digest string) (*ImportPlan, error) {
	recs, err := s.Records()
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	has := map[string]bool{}
	for _, r := range recs {
		if strings.EqualFold(r.Repo, repo) {
			has[r.Name] = true
		}
	}
	reserved := s.Reserved()
	twice := repoflow.Repeated(entries)
	res := &ImportPlan{Repo: repo, Entries: []ImportEntry{}, Problems: []ImportProblem{}, Digest: digest}
	for _, e := range entries {
		if e.Name == "" || e.Problem != "" {
			res.Problems = append(res.Problems, ImportProblem{Line: e.Line, Name: e.Name, Problem: e.Problem})
			continue
		}
		sg := repoflow.Suggest(e)
		entry := ImportEntry{Name: e.Name, Line: e.Line, Class: sg.Class, Hosts: sg.Hosts, Reason: sg.Why, Hard: sg.Hard,
			Replaces: has[e.Name]}
		if sg.Unknown() {
			entry.Reason = repoflow.WhyUnknown + ": choose plain for a value the agents may read, secret for one sent to its hosts only"
		}
		if why, ok := twice[e.Name]; ok {
			entry.Class, entry.Hosts, entry.Hard, entry.Reason = repoflow.ClassSkip, nil, true, why
			res.Problems = append(res.Problems, ImportProblem{Line: e.Line, Name: e.Name, Problem: why})
		} else if who, ok := reserved[e.Name]; ok && !entry.Hard {
			entry.Class, entry.Hosts, entry.Hard = repoflow.ClassSkip, nil, true
			entry.Reason = e.Name + " is reserved on this box, because " + who + " sets it"
		}
		res.Entries = append(res.Entries, entry)
	}
	return res, nil
}

func importAudit(args any) map[string]any {
	a, ok := args.(ImportArgs)
	if !ok {
		return nil
	}
	out := map[string]any{}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	if box.ValidRepoSlug(a.Repo) {
		out["repo"] = a.Repo
	}
	if a.Step == StepApply && box.ValidRepoSlug(a.Repo) {
		specs := make([]repoflow.Spec, len(a.Choices))
		for i, c := range a.Choices {
			specs[i] = repoflow.Spec{Name: c.Name, Class: c.Class}
		}
		out["values"] = repoflow.PutAudit(a.Repo, specs)["values"]
	}
	return out
}
