package box

import "testing"

func TestUnitEnvironmentReadsAssignmentsAsSystemdDoes(t *testing.T) {
	vars := map[string]string{}
	UnitEnvironment(vars, []byte(`[Unit]
Environment=ABOX_WEB_PORT=1
[Service]
# Environment=ABOX_WEB_PORT=2
Environment=HOME=/h "ABOX_WEB_PORT=49500" 'NAME=a b'
EnvironmentFile=/etc/x
`))
	if vars["ABOX_WEB_PORT"] != "49500" || vars["NAME"] != "a b" || vars["HOME"] != "/h" || len(vars) != 3 {
		t.Fatalf("%v", vars)
	}
	UnitEnvironment(vars, []byte("[Service]\nEnvironment=\nEnvironment=OTHER=1\n")) // an empty Environment= clears
	if _, ok := vars["ABOX_WEB_PORT"]; ok || vars["OTHER"] != "1" {
		t.Fatalf("%v", vars)
	}
	for value, ok := range map[string]bool{"49381": true, "1": true, "65535": true, "0": false, "65536": false, "x": false, "": false} {
		if _, got := WebPort(map[string]string{"ABOX_WEB_PORT": value}); got != ok {
			t.Errorf("%q: %v", value, got)
		}
	}
}

// A value holding a later placeholder has it replaced too; one holding an earlier one keeps it.
func TestRenderUnitReplacesInOrder(t *testing.T) {
	v := UnitValues{User: "abox", Group: "abox", Home: "/h/__ABOX_TREE__", Tree: "/opt/abox", Etc: "/etc/a",
		WebPort: 49381, Credstore: "/c", ProviderCredentials: "L1\nL2", SecretsProxyCredentials: "api"}
	got := RenderUnit("u=__ABOX_USER__ h=__ABOX_HOME__ t=__ABOX_TREE__ w=__ABOX_WEB_PORT__\n"+
		"__ABOX_PROVIDER_CREDENTIALS__\na=__ABOX_SECRETS_PROXY_CREDENTIALS__ & | \\\n", v)
	want := "u=abox h=/h//opt/abox t=/opt/abox w=49381\nL1\nL2\na=api & | \\\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestRenderUnitGivesTheAgentsTheExtensionsPathAndVariables(t *testing.T) {
	template := "[Service]\nEnvironment=PATH=__ABOX_AGENT_PATH____ABOX_TREE__/bin:/usr/bin\n__ABOX_AGENT_ENV__\nNoNewPrivileges=yes\n"
	v := UnitValues{Tree: "/opt/abox"}
	if got, want := RenderUnit(template, v), "[Service]\nEnvironment=PATH=/opt/abox/bin:/usr/bin\nNoNewPrivileges=yes\n"; got != want {
		t.Errorf("without extensions:\ngot  %q\nwant %q", got, want)
	}
	v.AgentPath = []string{"/opt/abox/tools/mise/1", "/h/.local/share/mise/shims"}
	v.AgentEnv = map[string]string{"MISE_X": "a b", "DOCKER_HOST": "unix:///run/user/1002/docker.sock"}
	want := "[Service]\nEnvironment=PATH=/opt/abox/tools/mise/1:/h/.local/share/mise/shims:/opt/abox/bin:/usr/bin\n" +
		"Environment=\"DOCKER_HOST=unix:///run/user/1002/docker.sock\"\nEnvironment=\"MISE_X=a b\"\nNoNewPrivileges=yes\n"
	if got := RenderUnit(template, v); got != want {
		t.Errorf("with extensions:\ngot  %q\nwant %q", got, want)
	}
	// systemd reads the lines back as written
	vars := map[string]string{}
	UnitEnvironment(vars, []byte(RenderUnit(template, v)))
	if vars["MISE_X"] != "a b" || vars["DOCKER_HOST"] != "unix:///run/user/1002/docker.sock" {
		t.Errorf("read back: %v", vars)
	}
}
