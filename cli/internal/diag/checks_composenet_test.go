package diag

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An installed Compose extension: its Docker, its model's server and, as root, its network's bridge.
func TestTheDoctorChecksAComposeExtensionsNetwork(t *testing.T) {
	const name, project, unit = "extension comp", "abox-comp", "abox-comp.service"
	bridge := ext.Bridge("comp")
	manifest := func() string {
		return `{"id": "comp", "version": "1.0.0", "name": "Comp", "description": "C.", "icon": "icon.png",
  "options": {"llm": {"type": "object", "description": "Its model.", "required": ["provider", "model"], "properties": {
    "provider": {"type": "string", "format": "provider-id", "description": "P."}, "model": {"type": "string", "description": "M."}}}},
  "models": {"llm": {"option": "llm", "apis": ["openai"]}}}`
	}
	load := func(compose string) *ext.Manifest {
		t.Helper()
		m, problems := ext.LoadOutside(ext.FilesReader("/x/comp", map[string][]byte{"extension.json": []byte(manifest()),
			ext.ComposeFile: []byte(compose + ext.ComposeNetworks), "icon.png": ext.PlaceholderIcon()}), "/x/comp", nil)
		if problems != nil {
			t.Fatal(strings.Join(problems, "\n"))
		}
		return m
	}
	const networked, apart = "services:\n  a:\n    image: x\n", "services:\n  a:\n    image: x\n    network_mode: none\n"
	const far, near = "https://203.0.113.7/v1", "http://192.168.1.20:11434/v1"
	repair := ". Run sudo systemctl restart " + unit + " to make it"
	for _, c := range []struct {
		what, compose, base, docker string
		root                        bool
		network                     string // "-": none, "!": Docker does not answer
		want                        []Check
	}{
		{"on its bridge", networked, far, "5:28.1.0-1", true, bridge, []Check{ok(name, "its network abox-comp_default is on its bridge "+bridge)}},
		{"on another bridge", networked, far, "5:28.1.0-1", true, "", []Check{fail(name, "its network abox-comp_default is not on abox's bridge "+bridge+
			", so its containers can reach the local network. Run sudo docker compose -p "+project+" down --remove-orphans, then sudo systemctl restart "+unit)}},
		{"no network", networked, far, "5:28.1.0-1", true, "-", []Check{fail(name, "its network, on the bridge "+bridge+", is missing"+repair)}},
		{"no network needed", apart, far, "5:28.1.0-1", true, "-", []Check{ok(name, "its containers have no network")}},
		{"Docker does not answer", networked, far, "5:28.1.0-1", true, "!", []Check{fail(name,
			"its network was not checked: docker network ls failed (exit 1). Run sudo systemctl status docker to see why")}},
		{"not root", networked, far, "5:28.1.0-1", false, "", nil},
		{"a model on the local network", networked, near, "5:28.1.0-1", false, "", []Check{fail(name, "Comp's model near/m1 is at 192.168.1.20, on this box or "+
			"its local network, which an extension's containers cannot reach. Set extensions.comp.llm to a model of a provider on the internet")}},
		{"an old Docker", networked, far, "5:27.0.0-1", false, "", []Check{fail(name, "Comp runs containers, which needs Docker 28 or later, and this box has "+
			"Docker 27.0.0. Run sudo apt-get update, then sudo apt-get install --only-upgrade docker-ce docker-ce-cli containerd.io docker-compose-plugin, then try again")}},
	} {
		w := newDoctorWorld(t)
		w.write("etc/abox/config.json", `{"providers": {"near": {"settings": {"baseURL": "`+c.base+`"}, "env": ["NEAR_KEY"], "models": {"m1": {"modelID": "m-1"}}}},
  "extensions": {"comp": {}, "opencode": {"models": {"default": "near/m1"}}}}`, 0o644)
		w.run.On("dpkg-query", "-W", `-f=${Status}\t${Version}\n`, "docker-ce").Prints("install ok installed\t" + c.docker + "\n")
		switch c.network {
		case "!":
			w.run.On("docker", "network", "ls").Exits(1)
		case "-":
			w.run.On("docker", "network", "ls")
		default:
			w.run.On("docker", "network", "ls").Prints("n1\n")
		}
		w.run.On("docker", "network", "inspect").Prints("abox-comp_default " + c.network + "\n")
		w.newDoctorAs(c.root)
		m := load(c.compose)
		t.Log(c.what)
		wantChecks(t, w.checkup(func(d *Doctor) { d.checkComposeExtension(m, nil) }).Checks, c.want...)
	}
}

// The doctor's checks of an installed extension include its network's.
func TestTheDoctorChecksMemorysNetwork(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest(`,"extensions":{"hindsight":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"","status":"installed","digest":"sha256:0"}}`)
	w.checkRun = func(sys.Cmd) sys.Result { return sys.Result{} }
	w.run.On("docker", "network", "ls").Prints("n1\n")
	w.run.On("docker", "network", "inspect").Prints("abox-hindsight_default\n")
	w.newDoctorAs(true)
	for _, c := range w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks {
		if c.Status == StatusFail && strings.Contains(c.Detail, "its network abox-hindsight_default is not on abox's bridge "+ext.Bridge("hindsight")) {
			return
		}
	}
	t.Errorf("not checked: %s", showChecks(w.d.report.Checks))
}

// Docker's own dns setting with only closed addresses is one warning on a box whose extension has containers.
func TestTheDoctorWarnsOfADockerDNSThatContainersDoNotReach(t *testing.T) {
	const hindsight = `,"extensions":{"hindsight":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"","status":"installed","digest":"sha256:0"}}`
	for _, c := range []struct {
		name, record, settings, names string // names: the addresses that the warning names, "" for no warning
	}{
		{"closed ones only", hindsight, `{"dns": ["192.168.1.1", "127.0.0.1", "fe80::1"]}`, "192.168.1.1, 127.0.0.1, fe80::1"},
		{"a public one too", hindsight, `{"dns": ["192.168.1.1", "9.9.9.9"]}`, ""},
		{"no dns", hindsight, `{"log-driver": "local"}`, ""},
		{"not JSON", hindsight, `{"dns": ["192.168.1.1"]`, ""},
		{"no file", hindsight, "", ""},
		{"no extension with containers", "", `{"dns": ["192.168.1.1"]}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newDoctorWorld(t)
			w.writeManifest(c.record)
			if c.settings != "" {
				w.write("etc/docker/daemon.json", c.settings, 0o644)
			}
			w.checkRun = func(sys.Cmd) sys.Result { return sys.Result{} }
			w.newDoctorAs(false)
			var want []Check
			if c.names != "" {
				want = []Check{warn("container dns", "dns in /etc/docker/daemon.json names only private addresses ("+c.names+"), which an extension's "+
					"containers do not reach, so they resolve no names. Take dns out of the file or name a public server, then run sudo systemctl restart docker")}
			}
			wantChecks(t, only(w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks, "container dns"), want...)
		})
	}
}
