//go:build !aboxtesthooks

package box

import "testing"

// A release resolves the agents' and web accounts from passwd, never the ABOX_AGENT_*/ABOX_WEB_* variables.
func TestAReleaseIgnoresTheAccountVariables(t *testing.T) {
	env := map[string]string{AgentUserEnv: "x", AgentHomeEnv: "/x", AgentUIDEnv: "1", WebUserEnv: "y", WebUIDEnv: "2"}
	getenv := func(k string) string { return env[k] }
	p := Paths{User: "abox"}
	if a := AgentAccountOf(p, getenv, nil); a.User != "abox-agent" || a.Home != "/home/abox-agent" || a.UID != "" {
		t.Errorf("agents: %+v", a)
	}
	if w := WebAccountOf(p, getenv, nil); w.User != "abox-web" || w.UID != "" {
		t.Errorf("web: %+v", w)
	}
}
