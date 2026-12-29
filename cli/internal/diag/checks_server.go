package diag

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/look"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// checkServer asks the harness through the runner's probe: health, then the configured models. The core holds no
// harness credential: the probe runs as root, which reaches the socket.
func (d *Doctor) checkServer() {
	// a harness without a password has its extension's own checks; none is checkHarnessFiles's failure
	if !apply.HarnessServesPort(d.s.FS, d.p) || !isRegular(d.s.FS, filepath.Join(d.p.Systemd, d.harnessUnit())) {
		return
	}
	defer d.aboutHarness(apply.ReadConfig(d.s.FS, d.p.ConfigDeployed).Harness)()
	name := d.harnessLabel()
	if d.idle(d.harnessUnit()) {
		d.ok(name+" server", apply.IdleWords+": not asked, which would start it. agentd checks its models at its first run")
		return
	}
	if d.test() && testhooks.Getenv(d.s.Getenv, "ABOX_TEST_SERVER_LIVE") != "1" {
		d.ok(name+" server", "unit installed, live probe skipped (test mode)")
		return
	}
	var args []string
	if !d.defaultProviderHasKey() {
		// no key for the default model's provider: the model is a warning below
		args = append(args, "--no-model-check")
	}
	output, ok := d.probeServer(args...)
	if !ok {
		detail := probeErrorDetail(output)
		if detail == "" {
			detail = output[strings.LastIndexByte(output, '\n')+1:]
		}
		if detail == "" {
			detail = "no output"
		}
		d.fail(name+" server", "harness probe failed: "+detail)
		return
	}
	reply := "{}"
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "{") {
			reply = line
			break
		}
	}
	doc, _ := parseDoc([]byte(reply))
	version := jqString(box.FieldOf(doc, "version"))
	instance := jqString(box.FieldOf(doc, "instance"))
	model := jqString(box.FieldOf(doc, "model"))
	if version == "" || instance == "" {
		detail := output
		if detail == "" {
			detail = "no output"
		}
		d.fail(name+" server", "probe returned no usable version/instance: "+detail)
		return
	}
	if model == "" {
		d.ok(name+" server", "v"+version+", instance "+instance+" (health answered)")
		if d.providerConfig().DefaultProviderID() != "" {
			d.warn(name+" model", "no key for the default model's provider, so the configured model is not verified. Add one with sudo abox provider login <provider>")
		} else if !d.said("model") { // with no model at all the model row says it, once
			d.warn(name+" model", "no default model is configured. Set one with sudo abox model set default <provider/model>")
		}
		return
	}
	d.ok(name+" server", "v"+version+", instance "+instance+", model "+model)
	if roles := rolesLine(box.FieldOf(doc, "models")); roles != "" {
		d.ok(name+" role models", roles+" (each usable by the harness)")
	}
}

// probeServer runs the runner's harness probe; one writer for output and errors keeps their order.
func (d *Doctor) probeServer(args ...string) (string, bool) {
	var out bytes.Buffer
	tsx := filepath.Join(d.p.Tree, "runner", "node_modules", ".bin", "tsx")
	res, err := sys.RunNode(d.ctx, d.s, sys.Cmd{
		Name: tsx,
		Args: append([]string{filepath.Join(d.p.Tree, "runner", "src", "doctor.ts")}, args...),
		Env: []string{"ABOX_AGENTD_CONFIG=" + d.p.ConfigDeployed, "ABOX_HARNESS=" + apply.HarnessAt(d.s.FS, d.p), "ABOX_SVC_DIR=" + d.p.Root + ext.SvcRoot,
			"PATH=" + filepath.Join(d.p.Tree, "node", "current", "bin") + ":/usr/local/bin:/usr/bin:/bin", "NO_COLOR=1"},
		CleanEnv: true,
		Stdout:   &out,
		Stderr:   &out,
	})
	if err != nil {
		fmt.Fprintf(&out, "%v", err)
		return strings.TrimRight(out.String(), "\n"), false
	}
	return strings.TrimRight(out.String(), "\n"), res.OK()
}

var probeError = regexp.MustCompile(`^.*"error":"([^"]*)".*$`)

func probeErrorDetail(output string) string {
	detail := ""
	for _, line := range strings.Split(output, "\n") {
		if m := probeError.FindStringSubmatch(line); m != nil {
			detail = m[1]
		}
	}
	return detail
}

func (d *Doctor) defaultProviderHasKey() bool {
	id := d.providerConfig().DefaultProviderID()
	return box.ValidProviderID(id) && d.ab.Keys().HasKey(id)
}

func rolesLine(v any) string {
	models, ok := v.(*box.Object)
	if !ok {
		return ""
	}
	interp := func(v any) string {
		if v == nil {
			return "null"
		}
		return box.Text(v)
	}
	distinct := map[string]bool{}
	for _, key := range models.Keys() {
		value, _ := models.Get(key)
		distinct[fmt.Sprintf("%T\x00%s", value, interp(value))] = true
	}
	if len(distinct) <= 1 {
		return ""
	}
	role := func(key string) string {
		value, _ := models.Get(key)
		return interp(value)
	}
	named := func(key string) string { return look.RoleName(key) + " " + role(key) }
	return named("triage") + ", " + named("lead") + ", " + named("builder") + ", " + named("reviewer")
}
