package box

import "encoding/json"

// The admin owns ~/.abox/config.json, the box's configuration source of truth; /etc/abox follows it.

func AdminConfigPath(home string) string { return home + "/.abox/config.json" }

// AdminUser is ABOX_ADMIN_USER; as root SUDO_USER, else the manifest's admin, else the deployed config's; "" unknown.
func AdminUser(getenv func(string) string, root bool, manifest, deployed func() []byte, current func() string) string {
	if name := getenv("ABOX_ADMIN_USER"); name != "" {
		return name
	}
	if !root {
		return current()
	}
	if name := getenv("SUDO_USER"); name != "" && name != "root" {
		return name
	}
	if data := manifest(); data != nil {
		if in, err := ReadInstance(data); err == nil && in.Admin.Name != "" && in.Admin.Name != "root" {
			return in.Admin.Name
		}
	}
	var c struct {
		AdminUser any `json:"admin_user"`
	}
	if data := deployed(); data != nil && json.Unmarshal(data, &c) == nil {
		if name, ok := c.AdminUser.(string); ok {
			return name
		}
	}
	return ""
}

// The admin helper: a root socket unit running `abox admin serve`; its socket's group is the web account's.
const (
	AdminSocketUnit  = "abox-admin.socket"
	AdminServiceUnit = "abox-admin@.service"
	AdminSocket      = "/run/abox-admin/socket"
	AdminSocketEnv   = "ABOX_ADMIN_SOCKET"
	// AdminMemoryMax: apt and git run in the helper's cgroup (ext.add, repos.add); twice the largest peak measured.
	AdminMemoryMax = "640M"
)

// agentd's control API: a root socket unit handed to agentd (`FileDescriptorName=control`), root's alone.
const (
	ControlSocketUnit = "abox-control.socket"
	ControlSocket     = "/run/abox-control/socket"
)
