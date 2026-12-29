package ext

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The Compose scan reads an extension's Compose file as text, line by line, for what would give a container the host:
// privileged, host namespaces or a container's outside the file (service:NAME of the same file is allowed), added
// capabilities, devices, a security_opt but the few that keep the confinement (composeSecurity), a bind of a host path
// outside the extension's data folders and /run/ID, or inside another bind (composehost.go), a port published on an
// address other than the loopback, a host file outside the same folders (env_file, label_file, a secret's or a config's
// file), any network but the project's own on abox's bridge (composenet.go), another project's volumes, a volume with a driver or driver
// options, a log driver or an image's registry that makes the engine itself reach an address, and the keys that bring in what the scan does not see or run something outside the project (composeRefused).
// A file it cannot read with certainty is refused (anchors, aliases, merge keys, tags, tab indentation, a second
// document, a multi-line quoted value or flow, a guarded value that is a block scalar or goes on past its line, a flow
// holding a guarded key). It filters what is clearly dangerous; it is no sandbox: Docker access is root-equivalent
// (Risk).

var (
	composeNamespaces = []string{"pid", "ipc", "network_mode", "userns_mode", "cgroup", "uts"}
	// the keys refused whatever their value, by where they stand (composePlace): what each does, then what to do instead
	composeRefused = map[string]map[string]string{
		"top": {
			"include": "brings in another Compose file, which abox does not check. Write its services in this file",
			"models":  "hands work to a model runner on the host. Run the model in a service of this file",
		},
		"container": {
			"extends":             "brings in another service's settings, which abox does not check here. Write them in this service",
			"build":               "runs a build's steps outside the extension's project, and its image has no pinned digest. Name a published image in the manifest's images and give it here as image: ${ABOX_IMAGE_NAME}",
			"provider":            "runs a program of the host in place of a container. Give the service an image",
			"develop":             "copies host files into the container (Compose's watch). Leave it out",
			"external_links":      "links the container to one outside this file (another extension's, or any of the box's). Services of this file reach each other by name",
			"gpus":                "gives the container the host's devices",
			"device_cgroup_rules": "gives the container access to the host's devices",
			"models":              "hands work to a model runner on the host. Run the model in a service of this file",
			"runtime":             "runs the container under another runtime, which can give it the host's devices. Leave it out",
			"credential_spec":     "makes the engine read a file or a setting of the host. It is for Windows. Leave it out",
		},
		"volume": {
			"driver_opts": "can mount a host folder, an overlay or a network share. Leave it out: mount one of the extension's data folders in the service instead, or give the service a tmpfs",
			"name":        "names a volume outside the extension's project, which may be another extension's. Leave it out: Compose names the project's own volume",
		},
	}
	// the security options that keep the engine's confinement: any other may lift it (a profile, a label, writable cgroups)
	composeSecurity = regexp.MustCompile(`^(no-new-privileges([:=](true|false))?|seccomp[:=]builtin)$`)
	// the keys that name host files Compose reads for a container
	composeFiles = []string{"env_file", "label_file"}
	// the keys whose plain items are checked
	composeScalars = append([]string{"volumes", "volumes_from", "security_opt", "ports"}, composeFiles...)
	// the keys a flow may not hold, and the keys under which a non-empty flow is not read
	composeFlowKeys = slices.Concat([]string{"privileged", "cap_add", "devices", "security_opt", "volumes", "ports",
		"use_api_socket", "volumes_from", "networks"}, composeFiles, composeNamespaces)
	// a flow may not hold those, the refused keys or a secret's file; nor a key with an escape that could spell one
	composeFlowKey = regexp.MustCompile(`(^|[\s{,\["'])(` + strings.Join(slices.Concat(composeFlowKeys, []string{"file", "image", "logging"},
		sortedKeys(composeRefused["top"]), sortedKeys(composeRefused["container"])), "|") + `)["']?\s*:`)
	composeFlowEscape  = regexp.MustCompile(`"(?:[^"\\]|\\.)*\\[xuU](?:[^"\\]|\\.)*"\s*:`)
	composeBlockHeader = regexp.MustCompile(`^[|>]([1-9][+-]?|[+-][1-9]?)?$`)
)

func scanCompose(id string, rootData []string, text string) *composeScan {
	c := &composeScan{id: id, data: rootData}
	text = strings.TrimPrefix(text, "\ufeff")
	if i := strings.IndexFunc(text, func(r rune) bool {
		return (isControl(r) && r != '\t' && r != '\n' && r != '\r') || r == 0x85 || r == 0x2028 || r == 0x2029
	}); i >= 0 {
		c.add(strings.Count(text[:i], "\n")+1, "the character %U: a Compose file holds only text, tabs and line ends", []rune(text[i:])[0])
		return c
	}
	// YAML ends a line at a lone CR too
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	content, ended := false, false
	block, blockIndent := -1, 0 // a block scalar's least indentation (-1: none) and its content's (0: not known yet)
	for i, raw := range lines {
		n := i + 1
		spaces := len(raw) - len(strings.TrimLeft(raw, " "))
		lead := len(raw) - len(strings.TrimLeft(raw, " \t"))
		trimmed := raw[lead:]
		if block >= 0 {
			if trimmed == "" {
				continue
			}
			if blockIndent == 0 && spaces >= block {
				blockIndent = spaces
			}
			if blockIndent > 0 && spaces >= blockIndent {
				continue // the block scalar's text
			}
			block, blockIndent = -1, 0
		}
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		if strings.ContainsRune(raw[:lead], '\t') {
			c.unreadable(n, "a tab in the indentation. Indent with spaces")
			break
		}
		if spaces == 0 {
			if marker := documentMarker(raw); marker != "" {
				rest := strings.TrimSpace(raw[3:])
				switch {
				case marker == "---" && (content || ended):
					c.unreadable(n, "a second document (---). abox reads a Compose file of one document only")
				case rest != "" && rest[0] != '#':
					c.unreadable(n, "a document marker (%s) with a value on its line", marker)
				}
				if c.stop {
					break
				}
				ended = ended || marker == "..."
				continue
			}
			if raw[0] == '%' {
				c.unreadable(n, "a YAML directive (%s)", strings.Fields(raw)[0])
				break
			}
		}
		if ended {
			c.unreadable(n, "a second document (after ...). abox reads a Compose file of one document only")
			break
		}
		content = true
		pos := spaces
		var dashes []int
		for pos < len(raw) && raw[pos] == '-' && (pos+1 == len(raw) || raw[pos+1] == ' ' || raw[pos+1] == '\t') {
			if pos+1 < len(raw) && raw[pos+1] == '\t' {
				c.unreadable(n, "a tab after a sequence's -. Use a space")
				break
			}
			dashes = append(dashes, pos)
			pos++
			for pos < len(raw) && raw[pos] == ' ' {
				pos++
			}
		}
		if c.stop {
			break
		}
		for _, d := range dashes {
			c.pop(func(f *composeFrame) bool { return f.col > d || (f.col == d && f.item) })
			c.push(&composeFrame{col: d, item: true, line: n})
		}
		node := lexCompose(raw[pos:])
		if node.problem != "" {
			c.unreadable(n, "%s", node.problem)
			break
		}
		parentIndent := pos
		if node.keyed {
			c.pop(func(f *composeFrame) bool { return f.col >= pos })
			c.key(n, c.top(), node.key, node.value)
			c.push(&composeFrame{col: pos, key: node.key, line: n, read: c.checked == n})
		} else {
			if len(dashes) == 0 {
				c.pop(func(f *composeFrame) bool { return f.col >= pos })
			} else {
				parentIndent = dashes[len(dashes)-1]
			}
			if node.value != "" {
				c.scalar(n, c.top(), node.value)
			}
		}
		if c.stop {
			break
		}
		if h := composeBlockHeader.FindString(node.value); h != "" {
			block, blockIndent = parentIndent+1, 0
			if k := strings.TrimLeft(h[1:], "+-"); k != "" {
				blockIndent = parentIndent + int(k[0]-'0')
			}
		}
	}
	if !c.stop {
		c.pop(func(*composeFrame) bool { return true })
		c.closeNetworks()
		c.closePaths()
		// a service named after the one that shares its namespace is known only now
		for _, r := range c.shared {
			if !slices.Contains(c.services, r.name) {
				c.add(r.line, "%s: service:%s names no service of this file: a container shares the namespace of a service of its own file only", r.key, r.name)
			}
		}
	}
	return c
}

type composeFrame struct {
	col  int
	key  string
	item bool
	line int
	read bool // its value is checked: it may not go on on the next line
	// a volumes item's long form
	typ, source string
	sourceLine  int
	// a ports item's long form: its host_ip and that key's line (0: none)
	long       bool
	hostIP     string
	hostIPLine int
	// a service's logging: its driver was read
	driven bool
}

type composeScan struct {
	id    string
	data  []string
	out   []string
	stack []*composeFrame
	stop  bool
	// checked: the line of the last key whose value was checked
	checked int
	// services: the file's services; shared: namespaces given as service:NAME, checked at the end
	services []string
	shared   []composeShared
	// modes: the services with a network_mode; bridged, unbridged: the networks block was read, another network too
	modes              []string
	bridged, unbridged bool
	// binds: host paths mounted in the extension's namespace, each a data folder; paths: every host path of the file
	binds []string
	paths []composePath
}

type composeShared struct {
	line      int
	key, name string
}

func (c *composeScan) add(n int, format string, args ...any) {
	c.out = append(c.out, fmt.Sprintf("line %d: ", n)+fmt.Sprintf(format, args...))
}

func (c *composeScan) unreadable(n int, format string, args ...any) {
	c.add(n, format+". abox reads a Compose file as text and refuses what it cannot read with certainty", args...)
	c.stop = true
}

func (c *composeScan) top() *composeFrame {
	if len(c.stack) == 0 {
		return nil
	}
	return c.stack[len(c.stack)-1]
}

func (c *composeScan) parentKey(f *composeFrame) string {
	if f == nil || f.item {
		return ""
	}
	return f.key
}

func (c *composeScan) itemOf(f *composeFrame, key string) bool {
	if f == nil || !f.item {
		return false
	}
	i := slices.Index(c.stack, f)
	return i > 0 && c.parentKey(c.stack[i-1]) == key
}

func (c *composeScan) push(f *composeFrame) { c.stack = append(c.stack, f) }

func (c *composeScan) pop(ends func(*composeFrame) bool) {
	for len(c.stack) > 0 && ends(c.top()) {
		f := c.top()
		if c.itemOf(f, "volumes") && f.typ == "bind" && f.source != "" {
			if src, ok := unquoteCompose(f.source); !ok {
				c.add(f.sourceLine, "an escape (\\) in a quoted bind source. Write it plainly")
			} else {
				c.bind(f.sourceLine, src)
			}
		}
		if c.itemOf(f, "volumes") && f.typ == "image" && f.source != "" {
			c.image(f.sourceLine, f.source)
		}
		if c.itemOf(f, "ports") && f.long {
			if f.hostIPLine == 0 {
				c.published(f.line, "a port with no host_ip", "")
			} else {
				c.published(f.hostIPLine, fmt.Sprintf("host_ip %q", f.hostIP), unbracket(f.hostIP))
			}
		}
		if c.logging(f) && !f.read && !f.driven {
			c.add(f.line, "logging "+composeLogRule)
		}
		c.stack = c.stack[:len(c.stack)-1]
	}
}

func (c *composeScan) underFlowKey() bool {
	return slices.ContainsFunc(c.stack, func(f *composeFrame) bool { return !f.item && slices.Contains(composeFlowKeys, f.key) })
}

// flow: a non-empty flow is read only away from the keys it may not hold.
func (c *composeScan) flow(n int, key, value string) {
	if value == "" || (value[0] != '{' && value[0] != '[') || len(strings.Join(strings.Fields(value), "")) == 2 {
		return
	}
	if slices.Contains(composeFlowKeys, key) || c.underFlowKey() || composeFlowKey.MatchString(value) ||
		composeFlowEscape.MatchString(value) {
		c.unreadable(n, "a flow mapping or sequence ({…} or […]) holding or under a key abox checks (privileged, volumes, build…). Write it as a block, one key or item per line")
	}
}

// composePlace: where the keys under parent stand: "top" the file's own, "container" a service's (a job's, a pre_start
// step's, which take the same keys), "file" a top-level secret's or config's, "volume" a top-level volume's, "" elsewhere (a name or a value of the
// author's: a service or a variable may be called build).
func (c *composeScan) composePlace(parent *composeFrame) string {
	switch {
	case parent == nil:
		return "top"
	case c.itemOf(parent, "pre_start"):
		return "container"
	case slices.Index(c.stack, parent) != 1 || parent.item:
		return ""
	}
	switch c.parentKey(c.stack[0]) {
	case "services", "jobs":
		return "container"
	case "secrets", "configs":
		return "file"
	case "volumes":
		return "volume"
	}
	return ""
}

func (c *composeScan) key(n int, parent *composeFrame, key, value string) {
	if key == "<<" {
		c.unreadable(n, "a merge key (<<). Write the keys out")
		return
	}
	if c.networkKey(n, parent, key, value) {
		return
	}
	place := c.composePlace(parent)
	if why := composeRefused[place][key]; why != "" {
		c.add(n, "%s %s", key, why)
		return
	}
	if c.flow(n, key, value); c.stop {
		return
	}
	if c.serviceNetworks(parent) {
		c.serviceNetwork(n, key)
	}
	v, ok := unquoteCompose(value)
	given := func() bool {
		c.checked = n
		switch {
		case value == "" || composeBlockHeader.MatchString(value):
			c.unreadable(n, "%s: give its value on its line", key)
		case !ok:
			c.unreadable(n, "%s: an escape (\\) in a quoted value. Write it plainly", key)
		case strings.Contains(v, "$") && key != "source":
			c.unreadable(n, "%s: %q holds a variable, whose value is known only when Compose runs", key, v)
		}
		return !c.stop
	}
	if c.itemOf(parent, "ports") {
		parent.long = true
	}
	if parent != nil && len(c.stack) == 1 && parent.col == 0 && !parent.item && parent.key == "services" {
		c.services = append(c.services, key)
	}
	switch {
	case key == "privileged":
		if given() && !slices.Contains([]string{"false", "no", "off"}, strings.ToLower(v)) {
			c.add(n, "privileged: %s gives the container every capability and the host's devices", v)
		}
	case key == "use_api_socket":
		if given() && !slices.Contains([]string{"false", "no", "off"}, strings.ToLower(v)) {
			c.add(n, "use_api_socket: %s gives the container the engine's socket, which is root on the host", v)
		}
	case slices.Contains(composeFiles, key) && value != "" && value[0] != '[',
		key == "path" && slices.ContainsFunc(composeFiles, func(k string) bool { return c.itemOf(parent, k) }),
		key == "file" && place == "file":
		if given() {
			c.hostPath(n, key+": the host file", v)
		}
	case key == "external" && place == "volume":
		// (its value on the next lines is the old form, external: name:)
		if value == "" || given() && !slices.Contains([]string{"false", "no", "off"}, strings.ToLower(v)) {
			c.add(n, "external takes a volume from outside the extension's project (another extension's, or any of the box's). Leave it out: Compose makes the project's own volume")
		}
	case key == "driver" && place == "volume":
		if given() && v != "local" {
			c.add(n, "driver: %s hands the volume to a plugin of the engine, which can mount the host or the network. Leave it out, or give local. For a host folder, mount one of the extension's data folders in the service", v)
		}
	case key == "logging" && place == "container" && value != "":
		c.checked = n
		c.add(n, "logging "+composeLogRule)
	case key == "driver" && c.logging(parent):
		if parent.driven = true; given() && !slices.Contains(composeLogDrivers, v) {
			c.add(n, "logging: the driver %s "+composeLogRule, v)
		}
	case key == "image" && place == "container":
		c.image(n, value)
	case slices.Contains(composeNamespaces, key):
		if given() {
			c.networkMode(key)
			c.namespace(n, key, v)
		}
	case key == "cap_add":
		c.add(n, "cap_add gives the container capabilities beyond Docker's defaults")
	case key == "devices":
		c.add(n, "devices gives the container the host's devices")
	case key == "security_opt" && value != "" && value[0] != '[':
		c.securityOpt(n, value)
	case (key == "type" || key == "source") && c.itemOf(parent, "volumes"):
		if !given() {
			return
		}
		if key == "type" {
			parent.typ = strings.ToLower(v)
		} else {
			parent.source, parent.sourceLine = value, n
		}
	case key == "host_ip" && c.itemOf(parent, "ports"):
		switch {
		case value == "":
			c.unreadable(n, "host_ip: give its value on its line")
		case !ok:
			c.unreadable(n, "host_ip: an escape (\\) in a quoted value. Write it plainly")
		default:
			parent.hostIP, parent.hostIPLine = v, n
		}
	}
}

// namespace: no namespace shared with the host or with a container outside the file (container:NAME); service:NAME is
// checked when the file ends.
func (c *composeScan) namespace(n int, key, v string) {
	low := strings.ToLower(v)
	switch {
	case low == "host":
		c.add(n, "%s: host shares the host's namespace with the container", key)
	case strings.HasPrefix(low, "container:"):
		c.add(n, "%s: %s shares the namespace of a container outside this file (another extension's, or any of the box's). Name a service of this file instead (service:NAME)", key, v)
	case strings.HasPrefix(low, "service:"):
		c.shared = append(c.shared, composeShared{line: n, key: key, name: v[len("service:"):]})
	case key == "network_mode" && v != "none":
		c.add(n, "network_mode: %s puts the container on a network outside the extension's project. Leave network_mode out for the project's own network, or give none or service:NAME", v)
	}
}

func (c *composeScan) scalar(n int, parent *composeFrame, value string) {
	if c.underNetworks() && !parent.read {
		c.networkProblem(n, "%s", value)
		return
	}
	if c.flow(n, "", value); c.stop {
		return
	}
	if parent != nil && parent.read {
		c.unreadable(n, "a value that goes on past its line. Keep it on one line")
		return
	}
	in := func(key string) bool { return c.itemOf(parent, key) || c.parentKey(parent) == key }
	if slices.ContainsFunc(composeScalars, in) {
		if parent.read = true; composeBlockHeader.MatchString(value) {
			c.unreadable(n, "a block scalar (| or >) under a key abox checks. Write the value on one line")
			return
		}
	}
	switch {
	case c.serviceNetworks(parent):
		c.serviceNetwork(n, value)
	case in("volumes"):
		v, ok := unquoteCompose(value)
		if !ok {
			c.unreadable(n, "an escape (\\) in a quoted volume. Write it plainly")
			return
		}
		// (a variable may hold the :, and so a source)
		if src, bound := composeSource(v); (bound || strings.Contains(v, "$")) && bindLike(src) {
			c.bind(n, src)
		}
	case slices.ContainsFunc(composeFiles, in) && value[0] != '[':
		if v, ok := unquoteCompose(value); ok {
			c.hostPath(n, "env_file or label_file: the host file", v)
		} else {
			c.unreadable(n, "an escape (\\) in a quoted file name. Write it plainly")
		}
	case in("volumes_from"):
		v, ok := unquoteCompose(value)
		switch {
		case !ok || strings.Contains(v, "$"):
			c.unreadable(n, "volumes_from: %q holds an escape or a variable. Write it plainly", v)
		case strings.HasPrefix(strings.ToLower(v), "container:"):
			c.add(n, "volumes_from: %s mounts the volumes of a container outside this file (another extension's, or any of the box's). Name a service of this file instead", v)
		}
	case in("security_opt") && value[0] != '[':
		c.securityOpt(n, value)
	case in("ports") && value[0] != '[' && value[0] != '{':
		// (an empty flow publishes nothing)
		v, ok := unquoteCompose(value)
		if !ok {
			c.unreadable(n, "an escape (\\) in a quoted port. Write it plainly")
			return
		}
		c.published(n, fmt.Sprintf("the port %q", v), portAddress(v))
	}
}

// published: a published port binds the loopback, 127.0.0.1 or [::1]; ip "" names none (Docker would publish on every
// address).
func (c *composeScan) published(n int, port, ip string) {
	var what string
	switch {
	case ip == "127.0.0.1" || ip == "::1":
		return
	case strings.Contains(ip, "$"):
		what = "takes its address from a variable, known only when Compose runs"
	case ip == "" || ip == "0.0.0.0" || ip == "::":
		what = "publishes on every address"
	default:
		what = "binds an address other than the loopback"
	}
	c.add(n, "%s %s: a published port binds 127.0.0.1. A person opens it from their computer with an SSH tunnel (ssh -L)", port, what)
}

// portAddress: a short port's host address (before its last two :s outside ${…}, IPv6 brackets cut); "" for none.
func portAddress(v string) string {
	parts := composeParts(v)
	if len(parts) < 3 {
		return ""
	}
	return unbracket(strings.Join(parts[:len(parts)-2], ":"))
}

func unbracket(ip string) string {
	if len(ip) >= 2 && ip[0] == '[' && ip[len(ip)-1] == ']' {
		return ip[1 : len(ip)-1]
	}
	return ip
}

func (c *composeScan) securityOpt(n int, value string) {
	v, ok := unquoteCompose(value)
	switch {
	case !ok:
		c.unreadable(n, "security_opt: an escape (\\) in a quoted value. Write it plainly")
	case strings.Contains(v, "$"):
		c.unreadable(n, "security_opt: %q holds a variable, whose value is known only when Compose runs", v)
	case !composeSecurity.MatchString(v):
		c.add(n, "security_opt %q can unconfine the container (its seccomp filter, AppArmor profile, system paths, cgroups or SELinux label). Only no-new-privileges and seccomp:builtin pass. Leave any other out for the engine's defaults", v)
	}
}

func composeSource(v string) (string, bool) {
	parts := composeParts(v)
	return parts[0], len(parts) > 1
}

func composeParts(v string) []string {
	var parts []string
	depth, from := 0, 0
	for i := 0; i < len(v); i++ {
		switch {
		case v[i] == '$' && i+1 < len(v) && v[i+1] == '{':
			depth++
			i++
		case v[i] == '}' && depth > 0:
			depth--
		case v[i] == ':' && depth == 0:
			parts = append(parts, v[from:i])
			from = i + 1
		}
	}
	return append(parts, v[from:])
}

// ComposeFile: an extension's Compose file at its root. It implies Docker access, the service named after the id and
// data folders for its binds; units, hooks and checks get COMPOSE_PROJECT_NAME, COMPOSE_FILE and ABOX_BRIDGE.
const ComposeFile = "compose.yaml"

// composeNames: Compose's other file names, refused at the root.
var composeNames = []string{"compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// composeDefaults: service ID's defaults for a Compose extension: root, oneshot, Compose run and stop.
var composeDefaults = Service{As: AsRoot, Type: ServiceOneshot,
	Run:  []string{"/usr/bin/docker", "compose", "up", "-d", "--wait", "--remove-orphans"},
	Stop: []string{"/usr/bin/docker", "compose", "stop"}}

// applyCompose fills what the Compose file implies into m at load, before Check; the scan is kept for loadOne. A
// recorded manifest gets Compose from its journal's compose entry.
func (m *Manifest) applyCompose(r Reader) {
	for _, name := range composeNames {
		if _, err := r.Lstat(filepath.Join(m.Dir, name)); err == nil {
			m.composeProblems = append(m.composeProblems, fmt.Sprintf("%s: abox reads only one Compose file, %s in the folder's root. Rename this one", name, ComposeFile))
		}
	}
	file := filepath.Join(m.Dir, ComposeFile)
	info, err := r.Lstat(file)
	if err != nil {
		return
	}
	m.Compose = ComposeFile
	if m.ID != DockerExtension && !slices.Contains(m.Requires, DockerExtension) {
		m.Requires = append(m.Requires, DockerExtension)
	}
	if m.Capabilities == nil {
		m.Capabilities = &Capabilities{}
	}
	if m.Capabilities.Docker == nil {
		m.Capabilities.Docker = &DockerAccess{}
	}
	if IsID(m.ID) {
		s := m.Services[m.ID]
		if s.As == "" {
			s.As = composeDefaults.As
		}
		if s.Type == "" {
			s.Type = composeDefaults.Type
		}
		if s.Run == nil {
			s.Run = slices.Clone(composeDefaults.Run)
		}
		if s.Stop == nil {
			s.Stop = slices.Clone(composeDefaults.Stop)
		}
		if m.Services == nil {
			m.Services = map[string]Service{}
		}
		m.Services[m.ID] = s
	}
	var data []byte
	if info.Mode().IsRegular() {
		data, err = r.ReadFile(file)
	}
	switch {
	case !info.Mode().IsRegular():
		m.composeProblems = append(m.composeProblems, ComposeFile+" is not a regular file")
		return
	case err != nil:
		m.composeProblems = append(m.composeProblems, fmt.Sprintf("%s cannot be read: %v", ComposeFile, err))
		return
	case len(data) > OutsideTextLimit:
		m.composeProblems = append(m.composeProblems, fmt.Sprintf("%s is larger than %d KiB", ComposeFile, OutsideTextLimit>>10))
		return
	case !IsText(data):
		m.composeProblems = append(m.composeProblems, ComposeFile+" is not text (UTF-8 with no NUL)")
		return
	}
	c := scanCompose(m.ID, m.RootDataDirs(), string(data))
	for _, line := range c.out {
		m.composeProblems = append(m.composeProblems, ComposeFile+" "+line)
	}
	m.composeApart = c.apart()
	m.composeSteps = c.steps()
	slices.Sort(c.binds)
	for _, b := range c.binds {
		if slices.ContainsFunc(m.DataDirs(), func(d string) bool { return under(b, d) }) {
			continue
		}
		if m.Data == nil {
			m.Data = &Data{}
		}
		m.Data.Dirs = append(m.Data.Dirs, b)
	}
}

func (m *Manifest) checkCompose() []string {
	p := problems{prefix: m.ID}
	for _, line := range m.composeProblems {
		p.add("%s", line)
	}
	return p.list
}
