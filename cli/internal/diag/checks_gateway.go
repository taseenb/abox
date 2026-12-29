package diag

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkGateway: the git gateway and its socket are enabled and active, 127.0.0.1:49383 is the only address of its port
// and root's (systemd's socket holds it, not an agent's process), its secret is sealed, and the person's copy is there
// (0600, the account's) and the same secret: compared through root's fingerprint, neither copy read out or printed.
func (d *Doctor) checkGateway() {
	if m := d.manifestInfo(); !m.exists || !m.valid {
		return // no manifest, no person's account: as the dev account's line
	}
	const again = ". Run sudo abox upgrade to make the gateway again"
	unit := filepath.Join(d.p.Systemd, box.GatewayUnit)
	if !isRegular(d.s.FS, unit) {
		d.fail("gateway", box.GatewayUnit+" is missing"+again)
		return
	}
	if sys.Systemctl(d.ctx, d.s.Runner, "is-enabled", "--quiet", box.GatewayUnit) != nil || sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", box.GatewayUnit) != nil {
		d.fail("gateway", box.GatewayUnit+" is not enabled and active"+again+", and sudo journalctl -u abox-gateway to see why it stopped")
		return
	}
	if problem := d.socketProblem(box.GatewaySocketUnit, "gateway", again); problem != "" {
		d.fail("gateway", problem)
		return
	}
	if d.test() && !isRegular(d.s.FS, filepath.Join(d.p.Root, "proc", "net", "tcp")) {
		// a test root with no TCP table (the replays): nothing listens there, as with the web's live probe
		if problem := d.gatewaySecretProblem(); problem != "" {
			d.fail("gateway", problem+again)
			return
		}
		d.ok("gateway", "unit active, its secret sealed and the same in the person's "+box.GatewayCredentialsFile+" (0600); live probe skipped (test mode)")
		return
	}
	port := strconv.Itoa(box.GatewayPort)
	addrs := sys.ListeningOn(d.s.FS, d.p.Root, port)
	for _, addr := range addrs {
		if addr != box.GatewayAddr() {
			d.fail("gateway", "port "+port+" is open on "+addr+". The gateway must listen on "+box.GatewayAddr()+" only. Stop that listener, then run sudo systemctl restart "+box.GatewayUnit)
			return
		}
	}
	if len(addrs) == 0 {
		d.fail("gateway", "nothing is listening on "+box.GatewayAddr()+". Run sudo journalctl -u abox-gateway to see why")
		return
	}
	if problem := d.portOwner(box.GatewaySocketUnit, box.GatewayAddr()); problem != "" {
		d.fail("gateway", problem)
		return
	}
	if problem := d.gatewaySecretProblem(); problem != "" {
		d.fail("gateway", problem+again)
		return
	}
	d.ok("gateway", "active on "+box.GatewayAddr()+", its secret sealed and the same in the person's "+box.GatewayCredentialsFile+" (0600)")
}

// gatewaySecretProblem answers what is wrong with the secret's copies, or "": never a value.
func (d *Doctor) gatewaySecretProblem() string {
	if !d.ab.Store.Has(box.GatewaySecretCredential) {
		return "its secret " + box.GatewaySecretCredential + " is not sealed"
	}
	fingerprint, err := d.s.FS.ReadFile(box.GatewayFingerprintFile(d.p))
	if err != nil {
		return box.GatewayFingerprintFile(d.p) + " is missing"
	}
	name := d.manifestInfo().in.DevAccount.Name
	if name == "" {
		return "the instance manifest has no person's account"
	}
	entry, ok := sys.LookupPasswd(d.ctx, d.s.Runner, name)
	home := strings.TrimSpace(entry.Home)
	if !ok || home == "" {
		return "the person's account " + name + " does not exist"
	}
	path := filepath.Join(home, box.GatewayCredentialsFile)
	h, err := sys.OpenHome(home, -1, -1)
	if err != nil {
		return "cannot open " + home
	}
	defer h.Close()
	data, info, err := h.ReadRegular(path, box.GatewayCredentialsMax)
	if err != nil {
		return path + " is missing or not a regular file"
	}
	defer clear(data)
	if info.Mode().Perm() != 0o600 {
		return path + " is mode " + strconv.FormatUint(uint64(info.Mode().Perm()), 8) + ", not 600"
	}
	if uid, _, ok := sys.FileOwner(info); !d.test() && (!ok || strconv.Itoa(uid) != entry.UID) {
		return path + " is not " + name + "'s"
	}
	sec, ok := box.GatewaySecretIn(data, name)
	if !ok {
		return path + " holds no gateway secret of " + name
	}
	if !box.GatewayFingerprintMatches(fingerprint, sec) {
		return path + " holds another secret than the sealed one"
	}
	return ""
}
