package apply

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What the engine and the doctor ask of the box for an extension with a Compose file: its project's networks, the
// Docker engine's version, and whether its model's server is where the firewall closes the way.

// ComposeNetwork is a network of a Compose project: its name and its bridge's ("" when Docker chose it).
type ComposeNetwork struct{ Name, Bridge string }

// ComposeNetworks lists the networks that Docker holds for a Compose project; none is no error.
func ComposeNetworks(ctx context.Context, r sys.Runner, project string) ([]ComposeNetwork, error) {
	ids, err := askDocker(ctx, r, "network", "ls", "--quiet", "--filter", "label=com.docker.compose.project="+project)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	lines, err := askDocker(ctx, r, append([]string{"network", "inspect", "--format", `{{.Name}} {{index .Options "` + ext.BridgeOption + `"}}`}, ids...)...)
	if err != nil {
		return nil, err
	}
	var out []ComposeNetwork
	for _, line := range lines {
		name, bridge, _ := strings.Cut(line, " ")
		out = append(out, ComposeNetwork{Name: name, Bridge: strings.TrimSpace(bridge)})
	}
	return out, nil
}

// NetworkGuests names the running containers on network that are not of project. Such a container keeps the network when
// the project is taken down.
func NetworkGuests(ctx context.Context, r sys.Runner, network, project string) ([]string, error) {
	lines, err := askDocker(ctx, r, "ps", "--filter", "network="+network, "--format", `{{.Names}}{{"\t"}}{{.Label "com.docker.compose.project"}}`)
	var out []string
	for _, line := range lines {
		if name, of, _ := strings.Cut(line, "\t"); of != project {
			out = append(out, name)
		}
	}
	return out, err
}

func askDocker(ctx context.Context, r sys.Runner, args ...string) ([]string, error) {
	res, err := r.Run(ctx, sys.Cmd{Name: "docker", Args: args, Stderr: io.Discard, Timeout: sys.TimeoutTool})
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, fmt.Errorf("docker %s failed (exit %d)", strings.Join(args[:min(2, len(args))], " "), res.ExitCode)
	}
	return strings.FieldsFunc(string(res.Stdout), func(c rune) bool { return c == '\n' || c == '\r' }), nil
}

// Unmarked names the networks that are not on m's bridge: the firewall does not hold them.
func Unmarked(m *ext.Manifest, networks []ComposeNetwork) []string {
	var out []string
	for _, n := range networks {
		if n.Bridge != m.ComposeBridge() {
			out = append(out, n.Name)
		}
	}
	return out
}

// DockerLeast: the oldest Docker whose engine asks the box's name server from the box. An older one asks from the
// container's network, where the firewall closes a name server at a private address.
const DockerLeast = 28

// OldDocker says why the box's Docker is too old for m, and what to do; "" when it is not, or when none is installed (the
// docker extension then installs the newest). A held package (hold ok installed) is installed too. dpkg knows the version also when the engine is stopped.
func OldDocker(ctx context.Context, r sys.Runner, m *ext.Manifest) string {
	if m.ComposeProject() == "" {
		return ""
	}
	res, err := r.Run(ctx, sys.Cmd{Name: "dpkg-query", Args: []string{"-W", `-f=${Status}\t${Version}\n`, "docker-ce"}, Stderr: io.Discard, Timeout: sys.TimeoutTool})
	if err != nil || !res.OK() {
		return ""
	}
	status, version, _ := strings.Cut(strings.TrimSpace(string(res.Stdout)), "\t")
	if _, after, epoch := strings.Cut(version, ":"); epoch {
		version = after
	}
	version, _, _ = strings.Cut(version, "-")
	major, _, _ := strings.Cut(version, ".")
	if v, err := strconv.Atoi(major); !strings.HasSuffix(status, " ok installed") || err != nil || v >= DockerLeast {
		return ""
	}
	return fmt.Sprintf("%s runs containers, which needs Docker %d or later, and this box has Docker %s. Run sudo apt-get update, then "+
		"sudo apt-get install --only-upgrade docker-ce docker-ce-cli containerd.io docker-compose-plugin, then try again", m.Name, DockerLeast, version)
}

const lookupWait = 2 * time.Second

// LocalModel says why the model that m would use on these models cannot be reached, and what to choose instead: m's
// containers run it, and its server is on the box or on the local network. "" when each can.
func LocalModel(ctx context.Context, r sys.Runner, m *ext.Manifest, uses []ext.ModelUse) string {
	if m.ComposeProject() == "" {
		return ""
	}
	for _, u := range uses {
		if host := localHost(ctx, r, u.Choice.BaseURL); u.Choice.OK && host != "" {
			return fmt.Sprintf("%s's model %s is at %s, on this box or its local network, which an extension's containers cannot reach. "+
				"Set %s to a model of a provider on the internet", u.Name, u.Choice.Ref, host, u.Option)
		}
	}
	return ""
}

// localHost: base's host when it is an address that the firewall closes, or a name of one; else "". A name that does
// not resolve now is no reason.
func localHost(ctx context.Context, r sys.Runner, base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if box.LocalHost(host) {
		return host
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	res, err := r.Run(ctx, sys.Cmd{Name: "getent", Args: []string{"ahosts", host}, Stderr: io.Discard, Timeout: lookupWait})
	if err != nil || !res.OK() {
		return ""
	}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			if addr, err := netip.ParseAddr(f[0]); err == nil && box.ClosedAddress(addr) {
				return host + " (" + addr.String() + ")"
			}
		}
	}
	return ""
}
