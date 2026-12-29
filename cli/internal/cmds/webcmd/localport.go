package webcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
)

// assignPorts gives each registered box a local web port of its own, outside a box's own ports, and saves it, saying
// so once. web, web status and web close all run it first, so all three read the same port. A moved box's --detach
// tunnel still listens on the old port, so it is closed here, said once per box.
func (w *web) assignPorts(ctx context.Context, e *cli.Env) {
	reg, err := w.client.Resolver().Registry()
	if err != nil {
		return
	}
	before := map[string]remote.Box{}
	for _, b := range reg.Boxes() {
		before[b.Name] = b
	}
	shared, inBlock := reg.AssignWebPorts()
	if len(shared)+len(inBlock) == 0 {
		return
	}
	if err := reg.Save(); err != nil {
		e.Warnf("each box's tunnel needs a local port of its own, and %s could not be saved: %v", reg.Path(), err)
		return
	}
	if len(inBlock) > 0 {
		fmt.Fprintf(e.Err, "moved the local web port of %s out of a box's own ports (%s), which a VM on this machine can hold. Run abox list to see the ports\n", andList(inBlock), box.PortBlockWords())
	}
	if len(shared) > 0 {
		fmt.Fprintf(e.Err, "gave %s a local web port of its own. Run abox list to see the ports\n", strings.Join(shared, ", "))
	}
	for _, name := range append(append([]string{}, inBlock...), shared...) {
		closeMovedTunnel(ctx, e, before[name])
	}
}

// closeMovedTunnel closes the --detach tunnel a box opened on its old local port: the login link goes to the new one,
// where nothing would listen. The control socket names the box, not the port. A foreground tunnel is not touched.
func closeMovedTunnel(ctx context.Context, e *cli.Env, old remote.Box) {
	if old.Name == "" || !remote.DetachedOpen(ctx, e.Session, old) {
		return
	}
	if _, err := remote.CloseDetached(ctx, e.Session, old); err != nil {
		e.Warnf("the tunnel to %s on its old port %s is still open: %v. Run abox -b %s web close to close it", old.Name, hostPort(localPort(old)), err, old.Name)
		return
	}
	fmt.Fprintf(e.Err, "closed the tunnel to %s on its old port %s. Run abox -b %s web to open it on the new one\n", old.Name, hostPort(localPort(old)), old.Name)
}

// andList: "a", "a and b", "a, b and c".
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// hostPort names a local port without a clickable URL: what holds it may be no page of abox's.
func hostPort(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

// localPort is box's local web port; a box without one of its own (a registry that could not be saved) uses the first
// one. web, web status and web close all use this one answer.
func localPort(box remote.Box) int {
	if box.WebPort == 0 {
		return remote.FirstWebPort
	}
	return box.WebPort
}
