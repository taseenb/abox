package ext

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// What the Compose scan (compose.go) asks of the keys that make the engine itself, which runs as root in the host's own
// network, open an address (a log driver, an image's registry) or a host path that a container can change.

// composeLogDrivers keep a container's output on the box. Any other sends it to an address, or to a host socket, from
// the engine: the firewall does not see it.
var composeLogDrivers = []string{"json-file", "local", "journald", "none"}

const composeLogRule = "needs a driver that keeps the output on the box: a line driver: with json-file, local, journald or none. Any " +
	"other makes the engine send it to an address or a host socket, and with no driver the engine's own setting decides"

// logging: f is a service's logging.
func (c *composeScan) logging(f *composeFrame) bool {
	i := slices.Index(c.stack, f)
	return i > 0 && c.parentKey(f) == "logging" && c.composePlace(c.stack[i-1]) == "container"
}

// composeImageVar: an image that abox gives, ${ABOX_IMAGE_NAME} or ${ABOX_IMAGE_NAME:?MESSAGE}: checked in the manifest.
var composeImageVar = regexp.MustCompile(`^\$\{` + ImageEnv("") + `[A-Z0-9_]+(:?\?[^${}]*)?\}$`)

// image: the engine pulls from a registry that the file names plainly, and not from the box or its local network.
func (c *composeScan) image(n int, value string) {
	c.checked = n
	v, ok := unquoteCompose(value)
	plain, _, variable := strings.Cut(v, "$")
	switch {
	case value == "" || composeBlockHeader.MatchString(value):
		c.unreadable(n, "image: give its value on its line")
	case !ok:
		c.unreadable(n, "image: an escape (\\) in a quoted value. Write it plainly")
	case composeImageVar.MatchString(v):
	case variable && !strings.Contains(plain, "/"):
		c.add(n, "image: %q may take its registry from a variable, whose value is known only when Compose runs. Name the image in the manifest's images and give it here as ${%s}", v, ImageEnv("NAME"))
	default:
		if host := localRegistry(plain); host != "" {
			c.add(n, "image: %s %s", v, localRegistryRule(host))
		}
	}
}

func localRegistryRule(host string) string {
	return "comes from " + host + ", on the box or its local network, which an extension does not reach. Publish the image on a registry of the internet"
}

// localRegistry: the registry of an image's reference when it is on the box or its local network, else "".
func localRegistry(ref string) string {
	host, _, named := strings.Cut(ref, "/")
	if !named || !strings.ContainsAny(host, ".:") && host != "localhost" && strings.ToLower(host) == host {
		return "" // Docker Hub's
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.HasSuffix(host, "]") {
		host = host[:i]
	}
	if !box.LocalHost(unbracket(host)) {
		return ""
	}
	return host
}

// bind: a mounted host path must be one the extension may name (hostPath); one in its namespace is a data folder.
func (c *composeScan) bind(n int, src string) {
	if !c.hostPath(n, "a bind mount of", src) {
		return
	}
	c.paths[len(c.paths)-1].bind = true
	if slices.ContainsFunc(namespaceData(c.id), func(d string) bool { return under(src, d) }) {
		c.binds = Add(c.binds, src)
	}
}

// hostPath: a host path that the file names must be under the extension's namespace or other data folders, or its
// /run/ID (a containerised provider binds /run/ID/contracts), written literally (a variable's value is the author's
// environment).
func (c *composeScan) hostPath(n int, what, src string) bool {
	if strings.Contains(src, "$") {
		c.add(n, "%s %q holds a variable, whose value is known only when Compose runs. Write the path literally, in %s's data folders", what, src, c.id)
		return false
	}
	dirs := namespaceData(c.id)
	for _, d := range c.data {
		dirs = Add(dirs, d)
	}
	if strings.HasPrefix(src, "/") && plainPath.MatchString(src) && path.Clean(src) == src &&
		slices.ContainsFunc(append(slices.Clone(dirs), "/run/"+c.id), func(d string) bool { return under(src, d) }) {
		c.paths = append(c.paths, composePath{line: n, path: src})
		return true
	}
	c.add(n, "%s %s, which is not one of %s's data folders or below them (%s) nor its /run/%s: a container gets no other host path", what, src, c.id, strings.Join(dirs, ", "), c.id)
	return false
}

func namespaceData(id string) []string { return []string{"/var/lib/" + id, "/var/backups/" + id} }

func bindLike(src string) bool { return src != "" && strings.ContainsRune("/~.$", rune(src[0])) }

// composePath: a host path that the file names: a bind's source, or a file that Compose reads.
type composePath struct {
	line int
	path string
	bind bool
}

// closePaths, at the file's end: no host path is below another bind, whose container could put a link there (it cannot
// replace the folder that it was given, so two services may share one).
func (c *composeScan) closePaths() {
	for _, p := range c.paths {
		for _, b := range c.paths {
			if !b.bind || p.path == b.path || !under(p.path, b.path) {
				continue
			}
			c.add(p.line, "%s is below the bind mount of %s (line %d), whose container can put a link to any path of the host there. "+
				"Mount folders beside each other, or the same folder in both", p.path, b.path, b.line)
			break
		}
	}
}

// steps: each host path of the file, and each folder on the way to it from the extension's data folder.
func (c *composeScan) steps() []string {
	var out []string
	for _, p := range c.paths {
		top := ""
		for _, d := range slices.Concat(namespaceData(c.id), c.data, []string{"/run/" + c.id}) {
			if under(p.path, d) && (top == "" || len(d) < len(top)) {
				top = d
			}
		}
		var way []string
		for at := p.path; at != top; at = path.Dir(at) {
			way = append(way, at)
		}
		slices.Reverse(way)
		for _, at := range way {
			out = Add(out, at)
		}
	}
	return out
}

// ComposeSteps: the paths below the extension's data folders that must not be a link when its Compose project starts,
// each before those below it.
func (m *Manifest) ComposeSteps() []string { return m.composeSteps }
