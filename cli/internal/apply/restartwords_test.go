package apply

import "testing"

func TestUnitWords(t *testing.T) {
	for _, c := range []struct {
		restarted, reloaded []string
		want                string
	}{
		{nil, nil, "nothing to restart"},
		{[]string{"abox-agentd.service"}, nil, "agentd restarted"},
		{[]string{"abox-opencode.service", "abox-opencode.service", "abox-agentd.service"}, nil, "opencode and agentd restarted"},
		{[]string{"abox-a.service", "abox-b.socket", "docker.service"}, nil, "a, b and docker restarted"},
		{nil, []string{"abox-agentd.service"}, "agentd reloaded"},
		{[]string{"abox-opencode.service"}, []string{"abox-agentd.service"}, "opencode restarted, agentd reloaded"},
		// a unit restarted after its reload counts once, as restarted
		{[]string{"abox-agentd.service"}, []string{"abox-agentd.service", "abox-agentd.service"}, "agentd restarted"},
	} {
		if got := UnitWords(c.restarted, c.reloaded); got != c.want {
			t.Errorf("%v %v: %q", c.restarted, c.reloaded, got)
		}
	}
}
