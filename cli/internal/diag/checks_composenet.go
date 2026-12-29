package diag

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// checkComposeExtension: the installed extension m with a Compose file: Docker is new enough, its model's server is
// where its containers reach it, and (only root can ask Docker) its network is on its marked bridge, which the firewall
// holds.
func (d *Doctor) checkComposeExtension(m *ext.Manifest, options map[string]any) {
	project := m.ComposeProject()
	if project == "" {
		return
	}
	name, unit := "extension "+m.ID, m.UnitBase(m.ID)+".service"
	if why := apply.OldDocker(d.ctx, d.s.Runner, m); why != "" {
		d.fail(name, why)
	}
	if why := apply.LocalModel(d.ctx, d.s.Runner, m, m.SelectModels(d.providerConfig(), options, d.cat, d.ab.Keys())); why != "" {
		d.fail(name, why)
	}
	if !d.root {
		return
	}
	networks, err := apply.ComposeNetworks(d.ctx, d.s.Runner, project)
	unmarked := apply.Unmarked(m, networks)
	switch {
	case err != nil:
		d.fail(name, "its network was not checked: "+err.Error()+". Run sudo systemctl status docker to see why")
	case len(unmarked) > 0:
		d.fail(name, fmt.Sprintf("its network %s is not on abox's bridge %s, so its containers can reach the local network. Run sudo docker "+
			"compose -p %s down --remove-orphans, then sudo systemctl restart %s", strings.Join(unmarked, " "), m.ComposeBridge(), project, unit))
	case len(networks) > 0:
		d.ok(name, "its network "+networks[0].Name+" is on its bridge "+m.ComposeBridge())
	case m.NoNetwork():
		d.ok(name, "its containers have no network")
	case d.idle(unit):
		// started on use: its first start makes the network
	default:
		d.fail(name, "its network, on the bridge "+m.ComposeBridge()+", is missing. Run sudo systemctl restart "+unit+" to make it")
	}
}

// engineSettings: the container engine's settings, the admin's own file.
const engineSettings = "/etc/docker/daemon.json"

// checkContainerDNS: with a dns list in its settings, the engine asks those servers from the container's network, so with only
// addresses that the firewall closes there, an extension's containers resolve no name.
func (d *Doctor) checkContainerDNS(records ext.State, cat ext.Catalog) {
	if !slices.ContainsFunc(records.IDs(), func(id string) bool {
		m := cat[id]
		return m != nil && records[id].Status == ext.StatusInstalled && m.ComposeProject() != "" && !m.NoNetwork()
	}) {
		return
	}
	data, err := d.s.FS.ReadFileLimit(filepath.Join(d.p.Root, engineSettings), 1<<20)
	var settings struct {
		DNS []string `json:"dns"`
	}
	if err != nil || json.Unmarshal(data, &settings) != nil || len(settings.DNS) == 0 {
		return
	}
	if slices.ContainsFunc(settings.DNS, func(s string) bool {
		addr, err := netip.ParseAddr(s)
		return err != nil || !box.ClosedAddress(addr)
	}) {
		return
	}
	d.warn("container dns", fmt.Sprintf("dns in %s names only private addresses (%s), which an extension's containers do not reach, so they resolve no "+
		"names. Take dns out of the file or name a public server, then run sudo systemctl restart docker", engineSettings, strings.Join(settings.DNS, ", ")))
}
