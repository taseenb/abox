package ext

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// scanComposeText is the problems of a Compose file's text with the networks block after it, each "line N: …".
func scanComposeText(id string, rootData []string, text string) []string {
	return scanCompose(id, rootData, text+ComposeNetworks).out
}

// memory@1's endpoint is Memory's API, published on the box's loopback at its option's port, which the plugin configuration
// and provides.memory@1.url both name; no socket service. Memory never runs in tests, so a drift would show only on a
// box.
func TestMemorysAPIIsItsEndpoint(t *testing.T) {
	data, err := os.ReadFile("../../../extensions/hindsight/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, ContractsDir("hindsight")) || strings.Contains(text, "\n  socket:\n") {
		t.Error("Memory's Compose file still serves a socket")
	}
	if got := firstParty(t)["hindsight"].Provides["memory@1"].URL; got != "http://127.0.0.1:{{options.ports.api}}" {
		t.Errorf("provides.memory@1.url = %q", got)
	}
	if !strings.Contains(text, "\n      - \"127.0.0.1:${HINDSIGHT_API_PORT:?the API port missing}:8888\"\n") {
		t.Error("Memory's Compose file does not publish the API's port on the box's loopback")
	}
	// the database's start changes user through gosu, which hangs under no-new-privileges
	services := strings.Split(text, "\n    image: ")[1:]
	const confined = "\n    security_opt:\n      - no-new-privileges:true\n    cap_drop:\n      - ALL\n"
	if len(services) != 3 || strings.Contains(services[0], "\n    security_opt:") || !strings.Contains(services[1], confined) || !strings.Contains(services[2], confined) {
		t.Error("of Memory's three services, all but the database run without new privileges and capabilities")
	}
	config := string(firstParty(t)["hindsight"].AllPlugins()[0].Config.Content)
	if !strings.Contains(config, `"apiUrl": "http://127.0.0.1:{{options.ports.api}}"`) {
		t.Errorf("the plugin's apiUrl is not the API's port on the loopback:\n%s", config)
	}
}

// The agents' rootless Docker publishes on the loopback, on its default bridge and on every other network.
func TestTheAgentsDockerPublishesOnTheLoopback(t *testing.T) {
	m := firstParty(t)["docker"]
	data, err := m.FileData(m.Files[0], os.ReadFile)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		IP   string `json:"ip"`
		Opts struct {
			Bridge map[string]string `json:"bridge"`
		} `json:"default-network-opts"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if v4 := got.Opts.Bridge["com.docker.network.bridge.host_binding_ipv4"]; got.IP != "127.0.0.1" || v4 != "127.0.0.1" {
		t.Errorf("%s: ip %q, host_binding_ipv4 %q", m.Files[0].Target, got.IP, v4)
	}
}

func TestTheComposeScan(t *testing.T) {
	memory, err := os.ReadFile("../../../extensions/hindsight/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := scanCompose("hindsight", []string{"/var/lib/hindsight", "/var/backups/hindsight"}, string(memory)).out; got != nil {
		t.Fatalf("Memory's Compose file: %q", got)
	}
	data := []string{"/var/lib/x", "/var/backups/x"}
	svc := func(lines ...string) string { return "services:\n  a:\n" + strings.Join(lines, "\n") + "\n" }
	for _, text := range []string{
		"---\n" + svc("    image: x", "    privileged: false", "    network_mode: none", "    pid: \"service:db\"", "  db:", "    image: y"),
		// a containerised provider's endpoints' folder: its own /run/x
		svc("    volumes:", "      - /run/x/contracts:/run/x/contracts"),
		svc("    volumes:", "      - /run/x:/r"),
		// a sidecar in another service's network of the same file, before or after it
		svc("    image: x", "  socket:", "    network_mode: \"service:a\"", "    volumes:", "      - /run/x/contracts:/run/abox"),
		svc("    network_mode: service:api", "    ipc: 'service:api'", "  api:", "    image: x"),
		svc("    volumes:", "      - data:/var/lib/data", "      - /anonymous", "      - /var/lib/x/db:/db:ro",
			"      - type: bind", "        source: /var/backups/x", "        target: /b",
			"      - type: volume", "        source: data", "        target: /c", "volumes:", "  data: {}"),
		svc("    security_opt:", "      - no-new-privileges:true", "    cap_drop:", "      - ALL", "    env_file:", "      - /var/lib/x/x.env"),
		svc("    command: |", "      privileged: true", "      - /:/host", "    # privileged: true", "    image: x # pid: host"),
		svc(`    healthcheck:`, `      test: ["CMD", "curl", "-f", "http://localhost/{pid}"]`, `    ports:`, `      - "127.0.0.1:8080:80"`),
	} {
		if got := scanComposeText("x", data, text); got != nil {
			t.Errorf("%q: %q", text, got)
		}
	}
	for text, want := range map[string]string{
		svc("    volumes:", "      - /run/y/contracts:/c"): "line 4: a bind mount of /run/y/contracts, which is not one of x's data folders",
		svc("    volumes:", "      - /run/xy:/c"):          "a bind mount of /run/xy, which is not",
		svc("    volumes:", "      - /run/abox-bind/x:/c"): "a bind mount of /run/abox-bind/x, which is not",
		// a namespace shared with a service the file does not have, or with any container of the box
		svc("    network_mode: \"service:other\"", "  b:", "    image: x"): "line 3: network_mode: service:other names no service of this file: a container shares the namespace of a service of its own file only",
		svc("    pid: service:a-b", "  a-c:", "    image: x"):              "line 3: pid: service:a-b names no service of this file",
		svc("    network_mode: \"container:abox-hindsight\""):              "line 3: network_mode: container:abox-hindsight shares the namespace of a container outside this file",
		svc("    ipc: container:x"):                                        "line 3: ipc: container:x shares the namespace of a container outside this file",
		svc("    network_mode: ${NET:-service:a}"):                         `network_mode: "${NET:-service:a}" holds a variable`,
		svc("    privileged: true"):                                        "line 3: privileged: true gives the container every capability",
		svc("    privileged: \"yes\""):                                     "line 3: privileged: yes gives",
		svc("    pid: host"):                                               "line 3: pid: host shares the host's namespace",
		svc("    ipc: 'host'"):                                             "ipc: host shares",
		svc("    network_mode: \"host\""):                                  "network_mode: host shares",
		svc("    userns_mode: host"):                                       "userns_mode: host shares",
		svc("    cgroup: host"):                                            "cgroup: host shares",
		svc("    pid: ${PID:-host}"):                                       `pid: "${PID:-host}" holds a variable`,
		svc("    pid:", "      host"):                                      "line 3: pid: give its value on its line",
		svc("    cap_add:", "      - SYS_ADMIN"):                           "line 3: cap_add gives the container capabilities",
		svc("    devices:", "      - /dev/sda:/dev/sda"):                   "line 3: devices gives the container the host's devices",
		svc("    security_opt:", "      - seccomp:unconfined"):             `line 4: security_opt "seccomp:unconfined" can unconfine`,
		svc("    security_opt:", "      - apparmor=unconfined"):            `security_opt "apparmor=unconfined" can unconfine`,
		svc("    security_opt:", "      - \"label:disable\""):              `security_opt "label:disable" can unconfine`,
		svc("    security_opt:", "      - label=disable"):                  `security_opt "label=disable" can unconfine`,
		svc("    volumes:", "      - /:/host"):                             "line 4: a bind mount of /, which is not one of x's data folders",
		svc("    volumes:", "      - /var/run/docker.sock:/s"):             "a bind mount of /var/run/docker.sock,",
		svc("    volumes:", "      - ~/.ssh:/root/.ssh:ro"):                "a bind mount of ~/.ssh,",
		svc("    volumes:", "      - ./etc:/etc"):                          "a bind mount of ./etc,",
		svc("    volumes:", "      - /var/lib/xy:/x"):                      "a bind mount of /var/lib/xy,",
		svc("    volumes:", "      - /var/lib/x/../../etc:/x"):             "a bind mount of /var/lib/x/../../etc,",
		svc("    volumes:", "      - \"/etc:/x\""):                         "a bind mount of /etc,",
		svc("    volumes:", "    - /etc:/x"):                               "line 4: a bind mount of /etc,",
		svc("    volumes:", "      -", "        /etc:/x"):                  "line 5: a bind mount of /etc,",
		svc("    volumes:", "      - ${HOME}/x:/x"):                        `a bind mount of "${HOME}/x" holds a variable, whose value is known only when Compose runs. Write the path literally`,
		svc("    volumes:", "      - $HOME/x:/x"):                          `a bind mount of "$HOME/x"`,
		svc("    volumes:", "      - ${D:-/etc}:/x"):                       `a bind mount of "${D:-/etc}" holds a variable`,
		// a variable's default in the data folders: its value is the environment's (services.NAME.env), not the default
		svc("    volumes:", "      - \"${X_DIR:-/var/lib/x}/cache:/cache\""):                                `line 4: a bind mount of "${X_DIR:-/var/lib/x}/cache" holds a variable`,
		svc("    volumes:", "      - /var/lib/x/${SUB}:/x"):                                                 `a bind mount of "/var/lib/x/${SUB}" holds a variable`,
		svc("    volumes:", "      - type: bind", "        source: ${D:-/var/lib/x}", "        target: /x"): `line 5: a bind mount of "${D:-/var/lib/x}" holds a variable`,
		svc("    volumes:", "      - type: bind", "        source: /etc", "        target: /x"):             "line 5: a bind mount of /etc,",
		svc("    volumes:", "      - source: /etc", "        type: bind"):                                   "line 4: a bind mount of /etc,",
		"volumes:\n  data:\n    driver_opts:\n      type: none\n      o: bind\n      device: /etc\n":        "line 3: driver_opts can mount a host folder",
		"x-base: &base\n  image: x\n":                                      "line 1: a YAML anchor (&NAME)",
		svc("    <<: *base"):                                               "line 3: a YAML alias (*NAME)",
		svc("    <<: {image: x}"):                                          "line 3: a merge key (<<)",
		svc("    privileged: !!bool true"):                                 "line 3: a YAML tag (!NAME)",
		"services:\n\ta:\n":                                                "line 2: a tab in the indentation",
		"services: {}\n---\nservices: {}\n":                                "line 2: a second document (---)",
		"services: {}\n...\nservices: {}\n":                                "line 3: a second document",
		svc("    volumes: [\"/:/h\"]"):                                     "line 3: a flow mapping or sequence ({…} or […]) holding or under",
		"services:\n  a: {privileged: true}\n":                             "line 2: a flow mapping or sequence",
		svc("    volumes:", "      - {type: bind, source: /, target: /h}"): "line 4: a flow mapping or sequence",
		svc("    test: [", "      x]"):                                     "line 3: a flow mapping or sequence ({…} or […]) that goes on past its line",
		svc("    image: \"x", "      y\""):                                 "line 3: a quoted value that goes on past its line",
		svc("    volumes:", "      - \"\\x2fetc:/x\""):                     "line 4: an escape (\\) in a quoted volume",
		"? privileged\n: true\n":                                           "line 1: a complex key",
		svc("    pid: bridge\rpid: host"):                                  "line 4: pid: host shares",
		svc("    image: x\x01"):                                            "line 3: the character U+0001",
		"%YAML 1.2\n---\nservices: {}\n":                                   "line 1: a YAML directive (%YAML)",
	} {
		got := strings.Join(scanComposeText("x", data, text), "\n")
		if !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	// a bind in the namespace (/var/lib/x, /var/backups/x) is a data folder, declared or not
	c := scanCompose("x", nil, svc("    volumes:", "      - /var/lib/x/db:/db", "      - /var/backups/x:/b", "      - /var/lib/x/db:/db2")+ComposeNetworks)
	if c.out != nil || !slices.Equal(c.binds, []string{"/var/lib/x/db", "/var/backups/x"}) {
		t.Errorf("binds in the namespace: %q, problems %q", c.binds, c.out)
	}
	if got := scanComposeText("x", nil, svc("    volumes:", "      - /var/lib/xy:/x")); len(got) != 1 || !strings.Contains(got[0], "(/var/lib/x, /var/backups/x)") {
		t.Errorf("a neighbour's folder: %q", got)
	}
}

// What brings in content the scan does not see, runs something outside the project, or reaches another project or a host
// file is refused where it stands; a name of the author's (a service, a variable, a label) may be the same word.
func TestTheComposeScanRefusesWhatItDoesNotSee(t *testing.T) {
	svc := func(lines ...string) string { return "services:\n  a:\n" + strings.Join(lines, "\n") + "\n" }
	const flow = "a flow mapping or sequence ({…} or […]) holding or under"
	const folders = ", which is not one of x's data folders or below them (/var/lib/x, /var/backups/x) nor its /run/x: a container gets no other host path"
	for _, c := range []struct {
		name, text, want string // want "": accepted
	}{
		{"names of the author's", "services:\n  build:\n    image: x\n    command: [\"a\"]\n    environment:\n      runtime: x\n      extends: y\n" +
			"      file: /etc/x\n    labels:\n      provider: x\n  include:\n    image: y\n    depends_on:\n      - build\nvolumes:\n  build: {}\n", ""},
		{"plainly false", svc("    use_api_socket: false"), ""},
		{"no network, a service's volumes", svc("    network_mode: \"none\"", "    volumes_from:", "      - b:ro", "  b:", "    image: x"), ""},
		{"files in the extension's folders", svc("    env_file: /var/lib/x/a.env", "    label_file:", "      - /run/x/labels", "    secrets: [s]", "  b:", "    env_file:",
			"      - path: /var/backups/x/b.env", "        required: false", "  c:", "    env_file: []") +
			"secrets:\n  s:\n    file: /var/lib/x/s\n  e:\n    environment: E\nconfigs:\n  c:\n    content: |\n      file: /etc/shadow\n", ""},
		{"a hook as the container's root", svc("    post_start:", "      - command: [\"x\"]", "        user: root"), ""},
		{"the project's own volumes", svc("    volumes:", "      - d:/d") + "volumes:\n  d:\n    driver: local\n    external: false\n  models:\n  name: {}\n", ""},
		{"the engine's own confinement", svc("    security_opt:", "      - no-new-privileges", "      - no-new-privileges=true", "      - \"seccomp:builtin\"",
			"  models:", "    security_opt: []", "    environment:", "      models: x", "      external: y"), ""},
		{"what stays in the container", svc("    sysctls:", "      net.core.somaxconn: 1024", "    cgroup_parent: x.slice", "    ipc: shareable"), ""},

		{"include", "include:\n  - other.yaml\nservices: {}\n", "line 1: include brings in another Compose file, which abox does not check. Write its services in this file"},
		{"include, long", "include:\n  - path: other.yaml\n", "line 1: include brings in"},
		{"include, a flow", "include: [other.yaml]\n", "line 1: include brings in"},
		{"include, one value", "\"include\": other.yaml\n", "line 1: include brings in"},
		{"include, the file a flow", "{include: [other.yaml]}\n", "line 1: " + flow},
		{"extends, long", svc("    extends:", "      file: other.yaml", "      service: b"), "line 3: extends brings in another service's settings, which abox does not check here. Write them in this service"},
		{"extends, short", svc("    extends: b"), "line 3: extends brings in"},
		{"extends, a flow", svc("    extends: {file: other.yaml, service: b}"), "line 3: extends brings in"},
		{"extends, the service a flow", "services:\n  a: {extends: {service: b}}\n", "line 2: " + flow},
		{"extends, an indented file", "  services:\n    a:\n      extends: b\n", "line 3: extends brings in"},
		{"build", svc("    build: ."), "line 3: build runs a build's steps outside the extension's project, and its image has no pinned digest. Name a published image"},
		{"build, long", svc("    build:", "      context: ."), "line 3: build runs"},
		{"build, a flow", "services: {a: {'build': .}}\n", "line 1: " + flow},
		{"build, a job's", "jobs:\n  a:\n    build: .\n", "line 3: build runs"},
		{"build, a pre_start step's", svc("    pre_start:", "      - build: ."), "line 4: build runs"},
		{"provider", svc("    provider:", "      type: model"), "line 3: provider runs a program of the host in place of a container"},
		{"develop", svc("    develop:", "      watch:", "        - path: /etc"), "line 3: develop copies host files into the container"},
		{"external_links", svc("    external_links:", "      - abox-hindsight-db"), "line 3: external_links links the container to one outside this file"},
		{"gpus", svc("    gpus: all"), "line 3: gpus gives the container the host's devices"},
		{"runtime", svc("    runtime: nvidia"), "line 3: runtime runs the container under another runtime"},
		{"device_cgroup_rules", svc("    device_cgroup_rules:", "      - \"b 8:0 rwm\""), "line 3: device_cgroup_rules gives the container access to the host's devices"},
		{"use_api_socket", svc("    use_api_socket: true"), "line 3: use_api_socket: true gives the container the engine's socket"},
		{"use_api_socket, a variable", svc("    use_api_socket: ${S:-false}"), `line 3: use_api_socket: "${S:-false}" holds a variable`},
		{"use_api_socket, a flow", "services:\n  a: {use_api_socket: true}\n", "line 2: " + flow},
		{"network_mode: bridge", svc("    network_mode: bridge"), "line 3: network_mode: bridge puts the container on a network outside the extension's project. Leave network_mode out for the project's own network, or give none or service:NAME"},
		{"network_mode, another project's", svc("    network_mode: abox-hindsight_default"), "line 3: network_mode: abox-hindsight_default puts"},
		{"uts", svc("    uts: host"), "line 3: uts: host shares the host's namespace"},
		{"volumes_from", svc("    volumes_from:", "      - container:abox-hindsight-db:ro"), "line 4: volumes_from: container:abox-hindsight-db:ro mounts the volumes of a container outside this file"},
		{"volumes_from, a variable", svc("    volumes_from:", "      - ${V}"), `line 4: volumes_from: "${V}" holds an escape or a variable`},
		{"volumes_from, a flow", svc("    volumes_from: [\"container:b\"]"), "line 3: " + flow},
		{"a secret's file", "secrets:\n  s:\n    file: /etc/shadow\n", "line 3: file: the host file /etc/shadow" + folders},
		{"a config's file", "configs:\n  s:\n    file: ./x.conf\n", "line 3: file: the host file ./x.conf" + folders},
		{"a secret's file, a variable", "secrets:\n  s:\n    file: ${F}\n", `line 3: file: "${F}" holds a variable`},
		{"a secret's file, the next line", "secrets:\n  s:\n    file:\n      /etc/shadow\n", "line 3: file: give its value on its line"},
		{"a secret's file, a block scalar", "secrets:\n  s:\n    file: >-\n      /etc/shadow\n", "line 3: file: give its value on its line"},
		{"a secret's file that goes on", "secrets:\n  s:\n    file: /var/lib/x\n      /../../../etc/shadow\n", "line 4: a value that goes on past its line"},
		{"a secret's file, flows", "secrets:\n  s: {file: /etc/shadow}\n", "line 2: " + flow},
		{"a secret's file, one flow", "secrets: {s: {\"file\": /etc/shadow}}\n", "line 1: " + flow},
		{"env_file", svc("    env_file: /etc/abox/x.env"), "line 3: env_file: the host file /etc/abox/x.env" + folders},
		{"env_file, a list", svc("    env_file:", "      - /etc/x.env"), "line 4: env_file or label_file: the host file /etc/x.env" + folders},
		{"env_file, long", svc("    env_file:", "      - path: ../x.env"), "line 4: path: the host file ../x.env" + folders},
		{"env_file, a variable", svc("    env_file:", "      - ${HOME}/x"), `line 4: env_file or label_file: the host file "${HOME}/x" holds a variable`},
		{"env_file, a flow", svc("    env_file: [/etc/x.env]"), "line 3: " + flow},
		{"label_file", svc("    label_file: /etc/x"), "line 3: label_file: the host file /etc/x" + folders},
		{"an external volume", "volumes:\n  d:\n    external: true\n", "line 3: external takes a volume from outside the extension's project (another extension's, or any of the box's). Leave it out: Compose makes the project's own volume"},
		{"an external volume, quoted", "volumes:\n  d:\n    external: \"true\"\n", "line 3: external takes a volume"},
		{"an external volume, the old form", "volumes:\n  d:\n    external:\n      name: abox-hindsight_data\n", "line 3: external takes a volume"},
		{"an external volume, a variable", "volumes:\n  d:\n    external: ${E:-false}\n", `line 3: external: "${E:-false}" holds a variable`},
		{"a volume's name", "volumes:\n  d:\n    name: abox-hindsight_data\n", "line 3: name names a volume outside the extension's project, which may be another extension's. Leave it out: Compose names the project's own volume"},
		{"a volume's options, a data folder", "volumes:\n  d:\n    driver_opts:\n      type: none\n      o: bind\n      device: /var/lib/x/d\n",
			"line 3: driver_opts can mount a host folder, an overlay or a network share. Leave it out: mount one of the extension's data folders in the service instead, or give the service a tmpfs"},
		{"a volume's options, an overlay", "volumes:\n  d:\n    driver: local\n    driver_opts:\n      type: overlay\n      device: overlay\n      o: lowerdir=/etc,upperdir=/var/lib/x/u,workdir=/var/lib/x/w\n", "line 4: driver_opts can mount"},
		{"a volume's options, a share", "volumes:\n  d:\n    driver_opts:\n      type: nfs\n      o: addr=192.168.1.5\n      device: \":/x\"\n", "line 3: driver_opts can mount"},
		{"a volume's options, a flow", "volumes:\n  d:\n    driver_opts: {type: tmpfs, device: tmpfs}\n", "line 3: driver_opts can mount"},
		{"a volume's driver", "volumes:\n  d:\n    driver: rclone\n", "line 3: driver: rclone hands the volume to a plugin of the engine, which can mount the host or the network. Leave it out, or give local. For a host folder, mount one of the extension's data folders in the service"},
		{"a volume's driver, a variable", "volumes:\n  d:\n    driver: ${D:-local}\n", `line 3: driver: "${D:-local}" holds a variable`},
		{"models", "models:\n  m:\n    model: ai/x\n", "line 1: models hands work to a model runner on the host. Run the model in a service of this file"},
		{"models, a service's", svc("    models:", "      - m"), "line 3: models hands work"},
		{"models, a service's flow", svc("    models: [m]"), "line 3: models hands work"},
		{"models, flows", "services:\n  a: {models: [m]}\n", "line 2: " + flow},
		{"a seccomp profile", svc("    security_opt:", "      - seccomp:/etc/p.json"), `line 4: security_opt "seccomp:/etc/p.json" can unconfine the container (its seccomp filter, AppArmor profile, system paths, cgroups or SELinux label). Only no-new-privileges and seccomp:builtin pass. Leave any other out for the engine's defaults`},
		{"a seccomp profile, relative", svc("    security_opt:", "      - seccomp=./p.json"), `line 4: security_opt "seccomp=./p.json" can unconfine`},
		{"an AppArmor profile", svc("    security_opt:", "      - apparmor:other"), `line 4: security_opt "apparmor:other" can unconfine`},
		{"an SELinux type", svc("    security_opt:", "      - label:type:spc_t"), `line 4: security_opt "label:type:spc_t" can unconfine`},
		{"the labels off, the bare word", svc("    security_opt:", "      - disable"), `line 4: security_opt "disable" can unconfine`},
		{"writable cgroups", svc("    security_opt:", "      - writable-cgroups=true"), `line 4: security_opt "writable-cgroups=true" can unconfine`},
		// a checked value written so that the line does not show it
		{"a flow's escaped key", "services:\n  a: {\"privil\\x65ged\": true}\n", "line 2: " + flow},
		{"a namespace, a block scalar", svc("    pid: >-", "      host"), "line 3: pid: give its value on its line"},
		{"a bind, a block scalar", svc("    volumes:", "      - >-", "        /:/h"), "line 4: a block scalar (| or >) under a key abox checks"},
		{"a bind that goes on", svc("    volumes:", "      - /a", "        b/../../etc:/h"), "line 5: a value that goes on past its line"},
	} {
		got := strings.Join(scanComposeText("x", []string{"/var/lib/x", "/var/backups/x"}, c.text), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A published port binds the loopback (127.0.0.1 or [::1]), never a variable or another address, never missing.
func TestTheComposeScanPublishesOnlyOnTheLoopback(t *testing.T) {
	const rule = ": a published port binds 127.0.0.1. A person opens it from their computer with an SSH tunnel (ssh -L)"
	ports := func(lines ...string) string {
		return "services:\n  a:\n    ports:\n" + strings.Join(lines, "\n") + "\n"
	}
	for _, c := range []struct {
		name, text, want string // want "": accepted
	}{
		{"IPv4 loopback", ports(`      - "127.0.0.1:8080:80"`), ""},
		{"IPv6 loopback", ports(`      - "[::1]:8080:80"`), ""},
		{"IPv6 loopback, no brackets", ports(`      - "::1:8080:80"`), ""},
		{"a random port on the loopback", ports(`      - 127.0.0.1::80`), ""},
		{"a protocol and ranges", ports(`      - "127.0.0.1:5000-5010:5000-5010/udp"`), ""},
		{"a variable host port", ports(`      - "127.0.0.1:${API_PORT:?the API port missing}:8888"`), ""},
		{"long, loopback", ports("      - target: 80", "        published: \"8080\"", "        host_ip: 127.0.0.1"), ""},
		{"long, IPv6 loopback first", ports("      - host_ip: \"::1\"", "        target: 80"), ""},
		{"no ports", ports("      []"), ""},
		{"an empty flow", "services:\n  a:\n    ports: []\n", ""},
		{"expose is not ports", "services:\n  a:\n    expose:\n      - \"80\"\n      - 8080\n", ""},

		{"bare", ports(`      - "8080:80"`), `line 4: the port "8080:80" publishes on every address` + rule},
		{"bare, unquoted", ports(`      - 8080:80`), `line 4: the port "8080:80" publishes on every address`},
		{"a container port only", ports(`      - "80"`), `line 4: the port "80" publishes on every address`},
		{"a container port only, a number", ports(`      - 80`), `the port "80" publishes on every address`},
		{"every IPv4 address", ports(`      - "0.0.0.0:8080:80"`), `line 4: the port "0.0.0.0:8080:80" publishes on every address` + rule},
		{"every IPv6 address", ports(`      - "[::]:8080:80"`), `the port "[::]:8080:80" publishes on every address`},
		{"another address", ports(`      - "192.168.1.5:8080:80"`), `the port "192.168.1.5:8080:80" binds an address other than the loopback` + rule},
		{"a variable host", ports(`      - "${X}:8080:80"`), `line 4: the port "${X}:8080:80" takes its address from a variable, known only when Compose runs` + rule},
		{"a variable host with a loopback default", ports(`      - "${X:-127.0.0.1}:8080:80"`), `takes its address from a variable`},
		{"a variable in the address", ports(`      - "127.0.0.$X:8080:80"`), `takes its address from a variable`},
		{"a variable host port, no address", ports(`      - "${P}:80"`), `the port "${P}:80" publishes on every address`},
		{"the second entry", ports(`      - "127.0.0.1:8080:80"`, `      - "8081:81"`), `line 5: the port "8081:81" publishes on every address`},
		{"an item on its own line", ports(`      -`, `        "8080:80"`), `line 5: the port "8080:80" publishes on every address`},
		{"long, every address", ports("      - target: 80", "        host_ip: 0.0.0.0"), `line 5: host_ip "0.0.0.0" publishes on every address` + rule},
		{"long, no host_ip", ports("      - target: 80", "        published: 8080"), "line 4: a port with no host_ip publishes on every address" + rule},
		{"long, a variable", ports("      - target: 80", "        host_ip: ${IP}"), `line 5: host_ip "${IP}" takes its address from a variable`},
		{"long, an empty host_ip", ports("      - target: 80", `        host_ip: ""`), `host_ip "" publishes on every address`},
		{"long, host_ip on the next line", ports("      - target: 80", "        host_ip:", "          127.0.0.1"), "line 5: host_ip: give its value on its line"},
		{"a flow of ports", "services:\n  a:\n    ports: [\"127.0.0.1:8080:80\"]\n", "line 3: a flow mapping or sequence"},
		{"a flow item", ports("      - {target: 80, host_ip: 127.0.0.1}"), "line 4: a flow mapping or sequence"},
		{"a flow holding ports", "services:\n  a: {ports: [\"8080:80\"]}\n", "line 2: a flow mapping or sequence"},
		{"an escape", ports(`      - "\x30.0.0.0:8080:80"`), "line 4: an escape (\\) in a quoted port"},
		{"another variable", ports(`      - "${OTHER}:8080:80"`), `line 4: the port "${OTHER}:8080:80" takes its address from a variable, known only when Compose runs` + rule},
		{"long, another variable", ports("      - target: 80", "        host_ip: ${OTHER}"), `line 5: host_ip "${OTHER}" takes its address from a variable, known only when Compose runs` + rule},
	} {
		got := strings.Join(scanComposeText("x", nil, c.text), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// loadOne scans the Compose file, whatever the origin, once the manifest's other checks pass.
func TestLoadScansTheComposeFiles(t *testing.T) {
	// a service's env sets a Compose file's variable (DATA=/etc)
	manifest := `{"id": "comp", "version": "1.0.0", "name": "C", "description": "C.", "icon": "icon.png",
  "services": {"comp": {"env": {"DATA": "/etc"}}}}`
	for compose, want := range map[string]string{
		"services:\n  a:\n    volumes:\n      - /var/lib/comp/db:/db\n":         "",
		"services:\n  a:\n    privileged: true\n":                               "extension comp: compose.yaml line 3: privileged: true",
		"services:\n  a:\n    volumes:\n      - ${DATA:-/var/lib/comp}:/data\n": `compose.yaml line 4: a bind mount of "${DATA:-/var/lib/comp}" holds a variable`,
		"services:\n  a:\n    volumes:\n      - /var/lib/other:/data\n":         `compose.yaml line 4: a bind mount of /var/lib/other, which is not one of comp's data folders or below them (/var/lib/comp, /var/backups/comp)`,
		"services:\n  a:\x00\n":                     "extension comp: compose.yaml is not text",
		strings.Repeat("#\n", OutsideTextLimit/2+1): "compose.yaml is larger than 256 KiB",
	} {
		r := FilesReader("/x/comp", map[string][]byte{"extension.json": []byte(manifest), "compose.yaml": []byte(compose + ComposeNetworks), "icon.png": PlaceholderIcon()})
		for _, origin := range []string{OriginAbox, OriginOutside} {
			_, problems, _ := loadOne(r, "/x/comp", "comp", origin, false)
			got := strings.Join(problems, "\n")
			if want == "" && got != "" || !strings.Contains(got, want) {
				t.Errorf("%s %.40q: got %q, want %q", origin, compose, got, want)
			}
		}
	}
	// the one name: Compose's others are refused
	r := FilesReader("/x/comp", map[string][]byte{"extension.json": []byte(manifest), "compose.yaml": []byte("services: {}\n"),
		"docker-compose.yml": []byte("services: {}\n"), "icon.png": PlaceholderIcon()})
	if _, problems, _ := loadOne(r, "/x/comp", "comp", OriginOutside, false); !strings.Contains(strings.Join(problems, "\n"),
		"docker-compose.yml: abox reads only one Compose file, compose.yaml in the folder's root. Rename this one") {
		t.Errorf("docker-compose.yml: %q", problems)
	}
}

// A root compose.yaml implies Docker access, the service named after the id (services.ID changing defaults field by
// field) and its binds' data folders; its unit gets the project and file. redis-cache is the guide's tutorial.
func TestAComposeFileImpliesItsUnit(t *testing.T) {
	dir := filepath.Join("testdata", "compose", "redis-cache")
	m, problems := LoadOutside(osReader(), dir, nil)
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	if !slices.Equal(m.Requires, []string{DockerExtension}) || m.Capabilities.Docker == nil || m.ComposeProject() != "abox-redis-cache" {
		t.Errorf("requires %q, docker %v, project %q", m.Requires, m.Capabilities.Docker, m.ComposeProject())
	}
	if got := m.DataDirs(); !slices.Equal(got, []string{"/var/lib/redis-cache/data"}) {
		t.Errorf("data folders %q (the owned bind's)", got)
	}
	p := boxPaths(t, "")
	m.Dir = "/var/lib/abox/extensions/redis-cache/tree"
	s := SandboxOf(p, m, SandboxHost{PrivatePIDs: true})
	options, _ := Resolve(m.Options, nil, m.ID)
	in := RenderInput{Values: Values{Options: options, Home: "/srv/abox-agent", UID: "1001"}, Tree: p.Tree, Credstore: p.Credstore, Sandbox: &s}
	units, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	unit := units["abox-redis-cache.service"]
	for _, line := range []string{"Requires=docker.service", "Type=oneshot", "RemainAfterExit=yes",
		`ExecStart=/usr/bin/docker "compose" "up" "-d" "--wait" "--remove-orphans"`, `ExecStop=/usr/bin/docker "compose" "stop"`,
		`Environment="REDIS_PORT=6379"`, `Environment="COMPOSE_PROJECT_NAME=abox-redis-cache"`, `Environment="ABOX_BRIDGE=` + Bridge("redis-cache") + `"`,
		`Environment="COMPOSE_FILE=/var/lib/abox/extensions/redis-cache/tree/compose.yaml"`, `Environment="DOCKER_CONFIG=/tmp/docker"`,
		`Environment="ABOX_IMAGE_REDIS=docker.io/library/redis:7.4-alpine@sha256:1bf3f2f3d2c7e4b1a6d2a5e4f3c2b1a0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4"`,
		"BindPaths=-/run/redis-cache -/var/lib/redis-cache/data -/run/docker.sock"} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("no %s in:\n%s", line, unit)
		}
	}
	if len(units) != 1 {
		t.Errorf("units %q", slices.Sorted(maps.Keys(units)))
	}

	// a services.ID field changes that field only: the convention's environment stays with an own run
	files := map[string][]byte{}
	for _, name := range []string{ManifestFile, ComposeFile, "icon.png"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	manifest := string(files[ManifestFile])
	files[ManifestFile] = []byte(strings.Replace(manifest, `"redis-cache": { "env"`,
		`"redis-cache": { "run": ["/usr/bin/docker", "compose", "up", "-d"], "env"`, 1))
	own, problems := LoadOutside(FilesReader("/x/redis-cache", files), "/x/redis-cache", nil)
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	if s := own.Services["redis-cache"]; !slices.Equal(s.Run, []string{"/usr/bin/docker", "compose", "up", "-d"}) ||
		!slices.Equal(s.Stop, composeDefaults.Stop) || s.As != AsRoot || s.Type != ServiceOneshot || s.Env["REDIS_PORT"] == "" {
		t.Errorf("an own run: %+v", s)
	}
	own.Dir = m.Dir
	ownUnits, err := own.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	if text := ownUnits["abox-redis-cache.service"]; !strings.Contains(text, "\n"+`ExecStart=/usr/bin/docker "compose" "up" "-d"`+"\n") ||
		!strings.Contains(text, "\n"+`Environment="COMPOSE_FILE=/var/lib/abox/extensions/redis-cache/tree/compose.yaml"`+"\n") {
		t.Errorf("an own run's unit:\n%s", text)
	}

	// a bind in the namespace that no data folder holds is one; without the file, nothing is implied
	files[ManifestFile] = []byte(strings.Replace(manifest, `"owners": { "/var/lib/redis-cache/data": 999 }`, `"backup": "", "restore": ""`, 1))
	bare, problems := LoadOutside(FilesReader("/x/redis-cache", files), "/x/redis-cache", nil)
	if problems != nil || !slices.Equal(bare.Data.Dirs, []string{"/var/lib/redis-cache/data"}) {
		t.Errorf("a bind's data folder: %q, problems %q", bare.DataDirs(), problems)
	}
	delete(files, ComposeFile)
	files[ManifestFile] = []byte(manifest)
	none, problems := LoadOutside(FilesReader("/x/redis-cache", files), "/x/redis-cache", nil)
	if got := strings.Join(problems, "\n"); !strings.Contains(got, "services.redis-cache has no run and the folder has no main.ts") ||
		!strings.Contains(got, "capabilities.docker: the extension must require docker") || none.Compose != "" || none.Requires != nil {
		t.Errorf("no compose.yaml: requires %q, problems %q", none.Requires, problems)
	}
}
