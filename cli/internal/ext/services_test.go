package ext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// manifestProblems: Check's problems for a manifest of id with extra's keys; only bin/serve is in its folder.
func manifestProblems(t *testing.T, id, extra string) string {
	t.Helper()
	data := `{"id": "` + id + `", "version": "1.0.0", "name": "Case", "description": "A case.", "requires": ["docker"],
  "options": {"port": {"type": "number", "format": "port", "default": 18080, "description": "A port."},
    "count": {"type": "number", "default": 3, "description": "A number."},
    "word": {"type": "string", "default": "hi", "description": "A word."}},
  "credentials": {"` + credentialPrefix(id) + `token": {"generate": "hex32"}}, ` + extra + `}`
	m, err := Parse([]byte(data), id)
	if err != nil {
		return err.Error()
	}
	return strings.Join(m.Check(id, func(rel string) bool { return rel == "bin/serve" }), "\n")
}

func TestTheServicesChecks(t *testing.T) {
	valid := `"services": {
  "svc-case": {"run": ["/usr/bin/svc-case", "--port", "{{options.port}}", "--word={{options.word}}"], "restart": "always",
    "network": true, "credentials": ["svc_case_token"], "timeout": 30,
    "env": {"SVC_HOME": "{{agents.home}}/x", "SVC_DIR": "{{ext.dir}}", "SVC_UID": "{{agents.uid}}"}},
  "worker": {"run": ["{{ext.dir}}/bin/serve"], "stop": ["/etc/abox/ext/svc-case/stop"], "as": "root", "type": "notify"},
  "sweep": {"run": ["{{node}}", "{{ext.dir}}/hooks/sweep.ts"], "type": "oneshot", "restart": "no"},
  "watch": {"run": ["/opt/abox/tools/svc-case/watch"], "as": "agents", "type": "notify", "delegate": true}}`
	if got := manifestProblems(t, "svc-case", valid); got != "" {
		t.Fatalf("valid services: %s", got)
	}
	m, _ := Parse([]byte(`{"id": "svc-case", `+valid+`}`), "svc-case")
	if got := m.ServiceUnits(); !reflect.DeepEqual(got, []string{"abox-svc-case-sweep.service", "abox-svc-case-worker.service",
		"abox-svc-case.service"}) {
		t.Errorf("ServiceUnits %v", got)
	}
	if got := m.AgentsServiceUnits(); !reflect.DeepEqual(got, []string{"svc-case-watch.service"}) {
		t.Errorf("AgentsServiceUnits %v", got)
	}
	if got := m.ServiceNames(); !reflect.DeepEqual(got, []string{"svc-case", "sweep", "watch", "worker"}) {
		t.Errorf("ServiceNames %v", got)
	}
	words := `"/usr/bin/x"` + strings.Repeat(`, "w"`, 64)
	for services, want := range map[string]string{
		`{"Web": {"run": ["/usr/bin/x"]}}`:                                              `services: "Web" is not a service name`,
		`{"a": {"run": []}}`:                                                            "services.a.run is empty",
		`{"a": {"stop": ["/usr/bin/x"]}}`:                                               "services.a has no run and the folder has no main.ts",
		`{"a": {"run": [` + words + `]}}`:                                               "services.a.run has 65 words (64 at most)",
		`{"a": {"run": ["/usr/bin/x", "a\u0000b"]}}`:                                    "services.a.run[1] holds the control character U+0000",
		`{"a": {"run": ["bin/x"]}}`:                                                     `services.a.run: the first word "bin/x" must be a plain absolute path`,
		`{"a": {"run": ["/usr/bin/../../opt/abox/bin/abox"]}}`:                          "must be a plain absolute path",
		`{"a": {"run": ["/usr/bin/my tool"]}}`:                                          "must be a plain absolute path",
		`{"a": {"run": ["{{agents.home}}/bin/x"]}}`:                                     "must be a plain absolute path",
		`{"a": {"run": ["/opt/abox/bin/abox", "doctor"]}}`:                              `services.a.run: "/opt/abox/bin/abox" is in abox's tree or state`,
		`{"a": {"run": ["/opt/abox/tools/other/x"]}}`:                                   "is in abox's tree or state",
		`{"a": {"run": ["/etc/abox/abox.json"]}}`:                                       "is in abox's tree or state",
		`{"a": {"run": ["/var/lib/abox/x"]}}`:                                           "is in abox's tree or state",
		`{"a": {"run": ["{{ext.dir}}/bin/missing"]}}`:                                   "services.a.run: bin/missing is missing",
		`{"a": {"run": ["{{ext.dir}}/../x"]}}`:                                          `"{{ext.dir}}/../x" must be {{ext.dir}}/FILE`,
		`{"a": {"run": ["/usr/bin/x", "{{options.nope}}"]}}`:                            "services.a.run[1]: {{options.nope}} names no option",
		`{"a": {"run": ["/usr/bin/x", "{{os.id}}"]}}`:                                   "{{os.id}} is not a service's placeholder",
		`{"a": {"run": ["/usr/bin/x"], "stop": ["x"]}}`:                                 `services.a.stop: the first word "x"`,
		`{"a": {"run": ["/usr/bin/x"], "type": "forking"}}`:                             `services.a.type "forking" must be simple, notify or oneshot`,
		`{"a": {"run": ["/usr/bin/x"], "as": "nobody"}}`:                                `services.a.as "nobody" must be own, root or agents`,
		`{"a": {"run": ["/usr/bin/x"], "restart": "sometimes"}}`:                        `services.a.restart "sometimes" must be on-failure, always or no`,
		`{"a": {"run": ["/usr/bin/x"], "type": "oneshot", "restart": "always"}}`:        "services.a: systemd refuses restart always for a oneshot service",
		`{"a": {"run": ["/usr/bin/x"], "as": "agents", "network": true}}`:               "services.a.network: an agents' service",
		`{"a": {"run": ["/usr/bin/x"], "as": "agents", "credentials": ["case_token"]}}`: "services.a.credentials: an agents' service reads no credential",
		`{"a": {"run": ["/usr/bin/x"], "delegate": true}}`:                              "services.a.delegate is for an agents' service",
		`{"a": {"run": ["/usr/bin/x"], "env": {"lower": "x"}}}`:                         "services.a.env: lower is not a variable name",
		`{"a": {"run": ["/usr/bin/x"], "env": {"A": "x\ny"}}}`:                          "services.a.env.A holds the control character U+000A",
		`{"a": {"run": ["/usr/bin/x"], "env": {"A": "{{agents.name}}"}}}`:               "services.a.env.A: {{agents.name}} is not a service's placeholder",
		`{"a": {"run": ["/usr/bin/x"], "credentials": ["other_token"]}}`:                `services.a.credentials: "other_token" is not one of the extension's credentials`,
		`{"a": {"run": ["/usr/bin/x"], "timeout": 3601}}`:                               "services.a.timeout must be 0-3600 seconds",
		`{"a": {"run": ["/usr/bin/x"], "timeout": 1.5}}`:                                "a timeout must be a whole number of seconds",
	} {
		if got := manifestProblems(t, "case", `"services": `+services); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", services, got, want)
		}
	}
	for _, name := range []string{"PATH", "HOME", "LD_PRELOAD", "CREDENTIALS_DIRECTORY", "NOTIFY_SOCKET", "LISTEN_FDS", "SYSTEMD_EXEC_PID", "ABOX_EXT_ID"} {
		services := fmt.Sprintf(`{"a": {"run": ["/usr/bin/x"], "env": {%q: "x"}}}`, name)
		if got := manifestProblems(t, "case", `"services": `+services); !strings.Contains(got, "services.a.env: "+name+" is read by systemd, the loader or abox") {
			t.Errorf("env %s: %q", name, got)
		}
	}
	if got := manifestProblems(t, "dev-case", `"services": {"a": {"run": ["/usr/bin/x"], "as": "agents"}}`); !strings.Contains(got,
		"abox removes the dev-*.service user units at every apply") {
		t.Errorf("a dev- id's agents' service: %q", got)
	}
}

// A Compose command names no project but abox-ID (the one removal takes down), and a service sets no
// COMPOSE_PROJECT_NAME. A lint of the declared words, not a boundary.
func TestAComposeCommandsDeclaredWordsNameOnlyItsProject(t *testing.T) {
	compose := `"/usr/bin/docker", "compose"`
	for _, run := range []string{
		compose + `, "-f", "{{ext.dir}}/bin/serve", "up", "-d"`,
		compose + `, "-p", "abox-case", "up"`,
		compose + `, "--project-name=abox-case", "up"`,
		compose + `, "-pabox-case", "up"`,
		`"/usr/bin/x", "-p", "other"`, // not Compose
		compose + `, "run", "--rm", "svc"`,
		compose + `, "up", "-d"`,
		`"/usr/bin/docker", "exec", "-it", "c", "x"`,
		`"/usr/bin/docker", "run", "--rm", "img"`,
		compose + `, "-f", "a.yaml", "up", "-p"`,
		compose + `, "--profile", "x", "--dry-run", "exec", "-T", "svc", "x"`,
	} {
		if got := manifestProblems(t, "case", `"services": {"a": {"run": [`+run+`]}}`); got != "" {
			t.Errorf("%s: %q", run, got)
		}
	}
	for services, want := range map[string]string{
		// a project other than abox-ID outlives the removal
		`{"a": {"run": [` + compose + `, "-p", "other", "-f", "{{ext.dir}}/bin/serve", "up", "-d"]}}`: `services.a.run: "-p" names the Compose project "other". An extension's project is abox-case`,
		`{"a": {"run": [` + compose + `, "--project-name", "abox-other", "up"]}}`:                     `services.a.run: "--project-name" names the Compose project "abox-other"`,
		`{"a": {"run": [` + compose + `, "--project-name=x", "up"]}}`:                                 `"--project-name=x" names the Compose project "x"`,
		`{"a": {"run": [` + compose + `, "-p=x", "up"]}}`:                                             `"-p=x" names the Compose project "x"`,
		`{"a": {"run": [` + compose + `, "-px", "up"]}}`:                                              `"-px" names the Compose project "x"`,
		`{"a": {"run": [` + compose + `, "-p"]}}`:                                                     `"-p" names the Compose project ""`,
		`{"a": {"run": [` + compose + `, "-f", "run", "-p", "other", "up"]}}`:                         `"-p" names the Compose project "other"`, // a value named like a subcommand
		`{"a": {"run": [` + compose + `, "--weird", "up"]}}`:                                          `"--weird" is not one of Compose's global flags`,
		`{"a": {"run": ["/usr/bin/docker-compose", "-p", "x", "up"]}}`:                                `"-p" names the Compose project "x"`,
		`{"a": {"run": ["/usr/bin/x"], "stop": [` + compose + `, "-p", "x", "down"]}}`:                `services.a.stop: "-p" names the Compose project "x"`,
		// a published port is on every address; compose.yaml's ports bind 127.0.0.1
		`{"a": {"run": [` + compose + `, "run", "-p", "8080:80", "svc"]}}`:                     `services.a.run: "-p" publishes a port on every address. Declare the port in compose.yaml's ports instead, bound to 127.0.0.1`,
		`{"a": {"run": [` + compose + `, "run", "--publish=80", "svc"]}}`:                      `"--publish=80" publishes a port`,
		`{"a": {"run": [` + compose + `, "-f", "x", "create", "-p80", "svc"]}}`:                `"-p80" publishes a port`,
		`{"a": {"run": [` + compose + `, "run", "--service-ports", "svc"]}}`:                   `"--service-ports" publishes a port`,
		`{"a": {"run": ["/usr/bin/docker", "run", "--publish", "80:80", "img"]}}`:              `"--publish" publishes a port`,
		`{"a": {"run": ["/usr/bin/docker", "container", "create", "-P", "img"]}}`:              `"-P" publishes a port`,
		`{"a": {"run": ["/usr/bin/x"], "stop": ["/usr/bin/docker", "run", "-p", "1:1", "i"]}}`: `services.a.stop: "-p" publishes a port`,
		`{"a": {"run": ["/usr/bin/x"], "env": {"COMPOSE_PROJECT_NAME": "x"}}}`:                 "services.a.env: COMPOSE_PROJECT_NAME belongs to abox (abox-case, the project that the extension's removal takes down)",
	} {
		if got := manifestProblems(t, "case", `"services": `+services); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", services, got, want)
		}
	}
	if got := probeProblems(t, `[{"command": ["/usr/bin/docker", "compose", "-p", "x", "ps"]}]`); !strings.Contains(got,
		`checks[0].command: "-p" names the Compose project "x". An extension's project is abox-case-probe`) {
		t.Errorf("a command check: %q", got)
	}
}

const (
	digest  = "c29f30688a9ad961691bdf0ec1650717cc132a5814619d80f80463d6e4c42e47"
	dbImage = "docker.io/pgvector/pgvector:pg18@sha256:" + digest
)

func TestTheOtherNewKeys(t *testing.T) {
	for extra, want := range map[string]string{
		`"packages": {"apt": ["docker-ce"], "units": ["docker.service", "containerd.service"]}, "agents": {"subids": true}`: "",
		`"packages": {"apt": ["docker-ce"], "units": ["docker"]}`:                                                           `packages.units: "docker" is not a unit's name`,
		`"packages": {"apt": ["docker-ce"], "units": ["abox-web.service"]}`:                                                 `packages.units: "abox-web.service" belongs to abox`,
		`"packages": {"apt": [], "units": ["docker.service"]}`:                                                              "packages.units: a packaged unit comes with packages.apt",
		// one Compose file, compose.yaml at the root: no key names it
		`"capabilities": {"docker": {"compose": ["files/c.yaml"]}}`:                 "capabilities.docker.compose: unknown key",
		`"services": {"a": {"run": ["/usr/bin/x"], "env": {"COMPOSE_FILE": "/x"}}}`: "services.a.env: COMPOSE_FILE belongs to abox",
		`"agents": {"subids": "yes"}`:                                               "agents.subids: true or false, not a string",
		// images: pinned by a digest, named for {{images.NAME}}
		`"capabilities": {"docker": {"images": {"db": "` + dbImage + `", "app_main": "ghcr.io:443/o/app:1.0.0-slim@sha256:` + digest + `"}}}, ` +
			`"services": {"a": {"run": ["/usr/bin/x", "--image", "{{images.db}}"], "env": {"APP": "{{images.app_main}}"}}}`: "",
		`"capabilities": {"docker": {"images": {"db": "docker.io/pgvector/pgvector:pg18"}}}`:                                              `capabilities.docker.images.db "docker.io/pgvector/pgvector:pg18" is not REPO:TAG@sha256:DIGEST`,
		`"capabilities": {"docker": {"images": {"db": "docker.io/pgvector/pgvector@sha256:` + digest + `"}}}`:                             "is not REPO:TAG@sha256:DIGEST (a tag",
		`"capabilities": {"docker": {"images": {"db": "-x:1@sha256:` + digest + `"}}}`:                                                    `"-x:1@sha256:`,
		`"capabilities": {"docker": {"images": {"db": "Docker.io/x:1@sha256:` + digest + `"}}}`:                                           "is not REPO:TAG@sha256:DIGEST",
		`"capabilities": {"docker": {"images": {"db": "x:1@sha256:` + strings.ToUpper(digest) + `"}}}`:                                    "is not REPO:TAG@sha256:DIGEST",
		`"capabilities": {"docker": {"images": {"db2": "` + dbImage + `"}}}`:                                                              `capabilities.docker.images: "db2" is not an image's name`,
		`"capabilities": {"docker": {"images": {"db": "` + dbImage + `"}}}, "services": {"a": {"run": ["/usr/bin/x", "{{images.app}}"]}}`: "services.a.run[1]: {{images.app}} names no image of capabilities.docker.images",
		`"services": {"a": {"run": ["/usr/bin/x"], "env": {"A": "{{images.db}}"}}}`:                                                       "services.a.env.A: {{images.db}} names no image",
	} {
		got := manifestProblems(t, "case", extra)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", extra, got, want)
		}
	}
	data := `{"id": "case", "version": "1.0.0", "name": "Case", "description": "A case.", "capabilities": {"docker": {}}}`
	m, _ := Parse([]byte(data), "case")
	if got := strings.Join(m.Check("case", func(string) bool { return true }), "\n"); !strings.Contains(got, `capabilities.docker: the extension must require docker`) {
		t.Errorf("Docker access without docker: %q", got)
	}
	m.ID = DockerExtension
	if got := m.Check(DockerExtension, func(string) bool { return true }); got != nil {
		t.Errorf("Docker's own access: %q", got)
	}
}

func TestTheProgramsInTheFolderAreExecutables(t *testing.T) {
	m := &Manifest{Data: &Data{Backup: "hooks/up", Restore: "hooks/down"}, Services: map[string]Service{
		"b": {Run: []string{"{{ext.dir}}/bin/serve"}, Stop: []string{"{{ext.dir}}/bin/stop"}},
		"a": {Run: []string{"{{node}}", "{{ext.dir}}/a.ts"}},
		"c": {Run: []string{"/usr/bin/true"}},
	}, Checks: []Probe{{Command: []string{"{{ext.dir}}/bin/serve", "--check"}}, {Command: []string{"/usr/bin/true"}}},
		Ops: map[string]AdminOp{"z": {Run: []string{"{{ext.dir}}/bin/op.sh"}}, "y": {Run: []string{"{{node}}", "{{ext.dir}}/op.ts"}}}}
	if got, want := strings.Join(m.Executables(), " "), "hooks/up hooks/down bin/serve bin/stop bin/op.sh"; got != want {
		t.Fatalf("Executables = %q, want %q", got, want)
	}
}
