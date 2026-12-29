package ext

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract"
)

func TestTheRiskLevel(t *testing.T) {
	for id, want := range map[string]Risk{
		"docker": {RiskRoot, []RiskReason{{RiskRoot, "an apt repository (https://download.docker.com/linux/{{os.id}}): its packages' scripts run as root, now and at every upgrade"},
			{RiskElevated, "packaged units enabled: docker.service"}}},
		"mise": {RiskElevated, []RiskReason{{RiskElevated, "a download: /opt/abox/tools/mise/cbfbfa0185c3/mise, pinned by its sha256"}}},
		"hindsight": {RiskRoot, []RiskReason{{RiskRoot, "Docker engine access: its hooks and services drive the root Docker daemon, " +
			"whose containers can mount the host"},
			{RiskElevated, "service hindsight as root, in abox's sandbox: reads most of the system, writes only its own folders"},
			{RiskElevated, "a provider key: model llm runs on one of the box's model providers, whose sealed API key its service hindsight reads"},
			{RiskElevated, "the harness plugin hindsight-claude-code for claude-code (https://registry.npmjs.org/@vectorize-io/hindsight-coding-agents/-/" +
				"hindsight-coding-agents-0.10.1.tgz, pinned by its sha256): code the harness runs, as the agents, with what it holds, the model providers' keys included"},
			{RiskElevated, "the harness plugin hindsight-opencode2 for opencode (https://registry.npmjs.org/@vectorize-io/hindsight-coding-agents/-/" +
				"hindsight-coding-agents-0.10.1.tgz, pinned by its sha256): code the harness runs, as the agents, with what it holds, the model providers' keys included"}}},
	} {
		m := firstParty(t)[id]
		if got := m.Risk(nil); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
	bare := &Manifest{ID: "bare", Files: []File{{Source: "files/x", Target: "/etc/abox/ext/bare/x"}},
		Services: map[string]Service{"bare": {Run: []string{"/usr/bin/x"}},
			"w": {Run: []string{"/usr/bin/x"}, As: AsAgents}}}
	if got := bare.Risk(nil); got.Level != RiskLow || got.Reasons == nil || len(got.Reasons) != 0 {
		t.Errorf("a bare extension: %+v", got)
	}
	all := &Manifest{ID: "all", Origin: OriginAbox,
		Packages:     &Packages{Apt: []string{"jq", "curl"}, Units: []string{"x.service", "y.timer"}},
		Files:        []File{{URL: map[string]string{"amd64": "https://x"}, Target: "/opt/abox/tools/all/x"}},
		Services:     map[string]Service{"db": {As: AsRoot, Network: true}, "web": {Network: true}},
		Ops:          map[string]AdminOp{"sync": {Network: true}, "list": {}, "push": {Network: true}},
		Capabilities: &Capabilities{Docker: &DockerAccess{}},
		Checks: []Probe{{Command: []string{"/usr/bin/x"}, Reads: []string{"~/.ssh/id_ed25519", "~/.git-credentials"}},
			{Command: []string{"/usr/bin/y"}, Reads: []string{"~/.git-credentials"}}}}
	want := []RiskReason{
		{RiskRoot, "Docker engine access: its hooks and services drive the root Docker daemon, whose containers can mount the host"},
		{RiskElevated, "apt packages from this box's sources (2): their scripts run as root"},
		{RiskElevated, "packaged units enabled: x.service, y.timer"},
		{RiskElevated, "service db as root, in abox's sandbox: reads most of the system, writes only its own folders"},
		{RiskElevated, "the network for its service db"},
		{RiskElevated, "the network for its service web"},
		{RiskElevated, "the network for its ops push, sync"},
		{RiskElevated, "a download: /opt/abox/tools/all/x, pinned by its sha256"},
		{RiskElevated, "a check reads files of the agents' home: ~/.ssh/id_ed25519, ~/.git-credentials"},
	}
	if got := all.Risk(nil); got.Level != RiskRoot || !reflect.DeepEqual(got.Reasons, want) {
		t.Errorf("every reason: %s\n%+v", got.Level, got.Reasons)
	}
	all.Origin, all.Capabilities = OriginOutside, nil
	if got := all.Risk(nil); got.Level != RiskElevated || !reflect.DeepEqual(got.Reasons, want[1:]) {
		t.Errorf("an outside extension's reasons are the same, Docker access aside: %+v", got)
	}
}

// A provided contract adds its risk.provide line at its level; a low one is not listed, an unknown contract adds
// nothing.
func TestAContractsRiskIsTheExtensions(t *testing.T) {
	risky := func(name, provide string) *contract.Contract {
		n, _ := contract.ParseName(name)
		return &contract.Contract{Name: n, Binding: contract.Single, Risk: contract.Risk{Level: provide, Text: "serves " + name}}
	}
	known := map[string]*contract.Contract{"vault@1": risky("vault@1", RiskElevated), "echo@1": risky("echo@1", RiskLow)}
	lookup := func(k string) (*contract.Contract, error) {
		if c := known[k]; c != nil {
			return c, nil
		}
		return nil, fmt.Errorf("%s is not one of abox's contracts", k)
	}
	provides := func(k string) map[string]Provide { return map[string]Provide{k: {Service: "s"}} }
	for _, c := range []struct {
		name  string
		m     *Manifest
		level string
		want  []RiskReason
	}{
		{"provides", &Manifest{ID: "p", Provides: provides("vault@1")}, RiskElevated, []RiskReason{{RiskElevated, "serves vault@1"}}},
		{"a low contract is not listed", &Manifest{ID: "p", Provides: provides("echo@1")}, RiskLow, []RiskReason{}},
		{"one it cannot find", &Manifest{ID: "p", Provides: provides("gone@1")}, RiskLow, []RiskReason{}},
		{"after the others", &Manifest{ID: "p", Services: map[string]Service{"p": {Network: true}}, Provides: provides("vault@1")}, RiskElevated,
			[]RiskReason{{RiskElevated, "the network for its service p"}, {RiskElevated, "serves vault@1"}}},
	} {
		if got := c.m.Risk(lookup); got.Level != c.level || !reflect.DeepEqual(got.Reasons, c.want) {
			t.Errorf("%s: %s %+v, want %s %+v", c.name, got.Level, got.Reasons, c.level, c.want)
		}
	}
	if got := (&Manifest{ID: "p", Provides: provides("vault@1")}).Risk(nil); got.Level != RiskLow {
		t.Errorf("no lookup: %+v", got)
	}
}

// The consent names the key's host beside the source's when they differ.
func TestARepositoryKeyOnAnotherHostIsNamed(t *testing.T) {
	r := &AptRepository{URL: "https://repo.example/linux", Key: "https://keys.example/gpg"}
	m := &Manifest{ID: "x", Packages: &Packages{Apt: []string{"x"}, Repository: r}}
	want := "an apt repository (https://repo.example/linux, with its key from keys.example): its packages' scripts run as root, now and at every upgrade"
	if got := m.Risk(nil).Reasons[0].Text; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	r.Key = "https://repo.example/linux/gpg"
	if got := m.Risk(nil).Reasons[0].Text; got != "an apt repository (https://repo.example/linux): its packages' scripts run as root, now and at every upgrade" {
		t.Errorf("same host: %q", got)
	}
}
