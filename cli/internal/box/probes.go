package box

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/secret"
)

// The probes' records (StateDir/probes.json, root's), read from the probe's own lines, never from a value.

const ProbesFile = "probes.json"

const (
	ProbeOK         = "ok"
	ProbeFailed     = "failed"
	ProbeUntestable = "untestable"
)

// KeyInDoubt: the line of `abox probe llm` for a key that its test neither proved nor refused. With a passed probe (no
// model to test the key on), the key counts as not tested.
const KeyInDoubt = "llm: the test cannot tell whether the key is good: the provider lists its models without a key"

// KeyUntested: out, a passed probe's lines, says that the key was not tested.
func KeyUntested(out string) bool { return strings.Contains(out, KeyInDoubt) }

type ProbeRecord struct {
	At            string      `json:"at"`
	OK            *bool       `json:"ok"`
	Verdict       string      `json:"verdict"`
	Login         string      `json:"login,omitempty"`
	Expires       string      `json:"expires,omitempty"`
	ExpiresInDays *int        `json:"expires_in_days,omitempty"`
	App           string      `json:"app,omitempty"`
	Repos         []ProbeRepo `json:"repos,omitempty"`
	Note          string      `json:"note,omitempty"`
}

type ProbeRepo struct {
	Slug  string `json:"slug"`
	State string `json:"state"`
}

type ProbeRecords struct {
	V      int                    `json:"v"`
	Probes map[string]ProbeRecord `json:"probes"`
}

func ParseProbeRecords(data []byte) ProbeRecords {
	var r ProbeRecords
	dec := json.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&r) != nil || r.V != 1 || r.Probes == nil {
		return ProbeRecords{V: 1, Probes: map[string]ProbeRecord{}}
	}
	return r
}

func (r ProbeRecords) Format() []byte {
	if r.Probes == nil {
		r.Probes = map[string]ProbeRecord{}
	}
	r.V = 1
	data, _ := json.MarshalIndent(r, "", "  ")
	return append(data, '\n')
}

func UntestableRecord(at, note string) ProbeRecord {
	return ProbeRecord{At: at, Verdict: ProbeUntestable, Note: note}
}

func ReadProbeLines(kind string, ok bool, out, at string) ProbeRecord {
	r := ProbeRecord{At: at, OK: &ok, Verdict: ProbeFailed}
	if ok && KeyUntested(out) {
		return UntestableRecord(at, strings.TrimPrefix(KeyInDoubt, "llm: "))
	}
	if ok {
		r.Verdict = ProbeOK
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "login="):
			r.Login = strings.TrimPrefix(line, "login=")
		case strings.HasPrefix(line, "expires="):
			r.Expires = strings.TrimPrefix(line, "expires=")
		case strings.HasPrefix(line, "expires_in_days="):
			if n, err := strconv.Atoi(strings.TrimPrefix(line, "expires_in_days=")); err == nil {
				r.ExpiresInDays = &n
			}
		case strings.HasPrefix(line, "repo="):
			slug := strings.TrimPrefix(line, "repo=")
			if !seen[slug] {
				seen[slug] = true
				r.Repos = append(r.Repos, ProbeRepo{Slug: slug, State: ProbeOK})
			}
		case strings.HasPrefix(line, kind+": no access to "):
			slug := strings.TrimPrefix(line, kind+": no access to ")
			if !seen[slug] {
				seen[slug] = true
				r.Repos = append(r.Repos, ProbeRepo{Slug: slug, State: "no-access"})
			}
		case strings.HasPrefix(line, kind+": ") && !ok && r.Note == "":
			r.Note = strings.TrimPrefix(line, kind+": ")
		case strings.HasPrefix(line, "warning: ") && r.Note == "":
			r.Note = strings.TrimPrefix(line, "warning: ")
		case strings.HasPrefix(line, kind+": WARNING ") && r.Note == "":
			r.Note = strings.TrimPrefix(line, kind+": WARNING ")
		}
	}
	sortRepos(r.Repos)
	return r.withheld()
}

// Withheld is r without the words that look like a credential (every record the box keeps passes through it).
func (r ProbeRecord) Withheld() ProbeRecord { return r.withheld() }

const withheldNote = "(the probe's words were withheld: they looked like a credential)"

// withheld drops probe words that look like a credential (a failing API's error may repeat part of a key).
func (r ProbeRecord) withheld() ProbeRecord {
	if secret.HasSecret(r.Note) {
		r.Note = withheldNote
	}
	if secret.HasSecret(r.Login) || secret.HasSecret(r.App) || secret.HasSecret(r.Expires) {
		r.Login, r.App, r.Expires = "", "", ""
		if r.Note == "" {
			r.Note = withheldNote
		}
	}
	return r
}

func sortRepos(repos []ProbeRepo) {
	sort.Slice(repos, func(i, j int) bool { return repos[i].Slug < repos[j].Slug })
}
