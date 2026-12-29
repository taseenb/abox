package box

import (
	"strings"
	"testing"
)

func TestAProbesRecord(t *testing.T) {
	const at = "2026-11-17T10:00:00Z"
	r := ReadProbeLines("gh", true, "login=octocat\nexpires=2026-12-17\nexpires_in_days=30\nrepo=alice/site\nrepo=alice/api\nrepo=alice/site\n", at)
	if r.At != at || r.OK == nil || !*r.OK || r.Verdict != ProbeOK || r.Login != "octocat" || r.Expires != "2026-12-17" ||
		r.ExpiresInDays == nil || *r.ExpiresInDays != 30 || len(r.Repos) != 2 || r.Repos[0] != (ProbeRepo{"alice/api", ProbeOK}) {
		t.Errorf("gh: %+v", r)
	}
	r = ReadProbeLines("gh", false, "login=octocat\ngh: no access to alice/api\ngh: the token cannot read alice/api\n", at)
	if *r.OK || r.Verdict != ProbeFailed || r.Repos[0] != (ProbeRepo{"alice/api", "no-access"}) || r.Note != "the token cannot read alice/api" {
		t.Errorf("gh, failed: %+v", r)
	}
	r = ReadProbeLines("llm", true, "llm: WARNING the model list is empty\n", at)
	if r.Verdict != ProbeOK || r.Note != "the model list is empty" {
		t.Errorf("llm: %+v", r)
	}
	u := UntestableRecord(at, "why")
	if u.OK != nil || u.Verdict != ProbeUntestable || u.Note != "why" {
		t.Errorf("untestable: %+v", u)
	}
	if !strings.Contains(string(ProbeRecords{Probes: map[string]ProbeRecord{"x": u}}.Format()), `"ok": null`) {
		t.Error("an untestable record's ok is not null")
	}
}

// A probe prints no value, but a failing API's words are its own: a credential-like line is not kept.
func TestARecordWithholdsWhatLooksLikeACredential(t *testing.T) {
	r := ReadProbeLines("llm", false, "llm: Incorrect API key provided: sk-proj-abcdefghijklmnopqrstuvwx\n", "t")
	if strings.Contains(r.Note, "sk-proj") || r.Note != withheldNote {
		t.Errorf("%+v", r)
	}
	r = ReadProbeLines("gh", true, "login=ghp_abcdefghijklmnopqrstuvwxy\n", "t")
	if r.Login != "" || r.Note != withheldNote {
		t.Errorf("%+v", r)
	}
	data := string(ProbeRecords{Probes: map[string]ProbeRecord{"llm_api_key": r}}.Format())
	if strings.Contains(data, "ghp_") || strings.Contains(data, "sk-proj") {
		t.Errorf("%s", data)
	}
}

func TestTheRecordsFile(t *testing.T) {
	for _, data := range []string{"", "{", `{"v":2,"probes":{}}`, `{"v":1}`, `[]`} {
		if r := ParseProbeRecords([]byte(data)); r.V != 1 || r.Probes == nil || len(r.Probes) != 0 {
			t.Errorf("%q: %+v", data, r)
		}
	}
	ok := true
	in := ProbeRecords{Probes: map[string]ProbeRecord{"gh_token": {At: "t", OK: &ok, Verdict: ProbeOK, Login: "octocat"}}}
	back := ParseProbeRecords(in.Format())
	if back.Probes["gh_token"].Login != "octocat" || !*back.Probes["gh_token"].OK {
		t.Errorf("%+v", back)
	}
}
