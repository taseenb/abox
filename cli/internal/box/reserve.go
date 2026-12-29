package box

// abox's own names, which no extension may take; tests hold each list to what the tree and the code make.

func CoreUnits() []string {
	return []string{
		"abox-admin.socket", "abox-admin@.service", "abox-agentd.service", "abox-agentd.socket", "abox-backup.service", "abox-backup.timer",
		"abox-control.socket", "abox-dev-scratch.service", "abox-dev-scratch.timer", "abox-firewall.service", "abox-gateway.service", "abox-gateway.socket", "abox-restart-owed.path", "abox-restart-owed.service", "abox-secrets-proxy.service", "abox-secrets-proxy.socket",
		"abox-web.service", "abox-web.socket", "abox-workspace.socket", "abox-workspace@.service", ExtSliceUnit,
	}
}

// CoreUnitPrefixes: the transient units abox starts (runs, clones, hooks, ops, checks, probes, harness exports), and the
// harnesses' groups (abox-harness-ID): no extension's namespace covers them.
var CoreUnitPrefixes = []string{"abox-run-", "abox-clone-", "abox-hook-", "abox-op-", "abox-exports-", "abox-check-", "abox-probe-",
	"abox-call-", "abox-harness-"}

func CoreCredentials() []string {
	return []string{SecretsCAKey, GatewaySecretCredential}
}

var CoreCredentialPrefixes = []string{"provider_"}

var CoreDataDirs = []string{"/var/lib/abox", "/var/lib/abox-web", "/var/backups/abox"}

// BackupsDir holds the whole-box archives and, per extension, ID/ with its own.
func BackupsDir(p Paths) string { return p.Root + "/var/backups/abox" }

// AgentsOwnPaths are the agents' home paths abox writes or its units read; a harness's own are its reserved_home, and
// ~/.ID is extension ID's own: ext keeps every other extension out of both.
var AgentsOwnPaths = []string{
	"~/workspace", "~/.local/share/abox", "~/.config/systemd", "~/.config/environment.d",
	"~/.local/share/systemd", "~/.agents", "~/.bun", "~/.ssh", "~/.profile", "~/.bashrc", "~/.bash_profile", "~/.bash_login",
	"~/.bash_logout",
}

// AboxPlugins are abox's own harness plugins (/etc/abox/DIR/plugins/NAME.js): no extension's plugin is one.
var AboxPlugins = []string{"abox-repo-env"}

// ExtensionCache is where the engine keeps what it fetched for extension id: root's, 0700, hidden from every sandbox.
func ExtensionCache(p Paths, id string) string { return p.StateDir + "/extension-cache/" + id }
