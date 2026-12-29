package diag

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Each recorded OpenCode plugin is listed in opencode.jsonc and imports as the agents (only root can).
func TestTheDoctorChecksEachRecordedPluginsFolderAndImport(t *testing.T) {
	w := newDoctorWorld(t)
	manifest := `{"id":"docker","version":"1.0.0","name":"Docker","description":"Docker.","harness":{"opencode":{"plugins":[{"name":"docker-oc",` +
		`"url":"https://registry.test/docker-oc.tgz","sha256":"` + strings.Repeat("a", 64) + `","dir":"~/.docker/oc","entry":"index.js"}]}}}`
	w.writeManifest(`,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"","status":"installed",` +
		`"digest":"sha256:0","manifest":` + manifest + `,"journal":[{"n":1,"kind":"plugin","key":"docker-oc","data":{"sha256":"` +
		strings.Repeat("a", 64) + `","dir":"~/.docker/oc"},"undo":"remove","gen":1}]}}`)
	w.run.On("systemctl", "is-active", "docker.service").Prints("active\n")
	unit := ok("extension docker", "docker.service is active")
	config := filepath.Join(w.p.Etc, "opencode", "opencode.jsonc")
	folder := filepath.Join(w.agentsHome(), ".docker", "oc")
	entry := filepath.Join(folder, "index.js")
	checks := func(root bool) []Check {
		w.newDoctorAs(root)
		return w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks
	}

	w.write("etc/abox/opencode/opencode.jsonc", "// abox\n{\"plugins\": [\"/elsewhere\"]}\n", 0o444)
	wantChecks(t, checks(true), unit,
		fail("extension docker", "plugin docker-oc: "+config+" does not list "+folder+" in its plugins. Run sudo abox config sync to render it"))

	w.write("etc/abox/opencode/opencode.jsonc", "// abox\n{\"plugins\": [\""+folder+"\"]}\n", 0o444)
	wantChecks(t, checks(false), unit, warn("extension docker", "plugin docker-oc: not checked. Run sudo abox doctor to check it"))

	var imported string
	w.run.On("env").Responds(func(c sys.Cmd) sys.Result {
		imported = c.Args[len(c.Args)-1]
		return sys.Result{Stdout: []byte("docker-oc\n")}
	}).Once()
	wantChecks(t, checks(true), unit, ok("extension docker", "plugin docker-oc imports as the agents (docker-oc)"))
	if imported != entry {
		t.Errorf("imported %q, not the entry", imported)
	}

	w.run.On("env").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{ExitCode: 1, Stderr: []byte("Error [ERR_MODULE_NOT_FOUND]: Cannot find module '" + entry + "'\n")}
	}).Once()
	wantChecks(t, checks(true), unit, fail("extension docker", "plugin docker-oc: "+entry+
		" does not import as the agents (exit 1): Error [ERR_MODULE_NOT_FOUND]: Cannot find module '"+entry+"'"))
}

// A plugin given to another harness than the active one is never asked of opencode.jsonc.
func TestTheDoctorAsksTheActiveHarnessOnlyForItsOwnPlugins(t *testing.T) {
	w := newDoctorWorld(t)
	manifest := `{"id":"docker","version":"1.0.0","name":"Docker","description":"Docker.","harness":{"claude-code":{"plugins":[{"name":"docker-cc",` +
		`"url":"https://registry.test/docker-cc.tgz","sha256":"` + strings.Repeat("a", 64) + `","dir":"~/.docker/cc","entry":"index.js"}]}}}`
	w.writeManifest(`,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"","status":"installed",` +
		`"digest":"sha256:0","manifest":` + manifest + `,"journal":[{"n":1,"kind":"plugin","key":"docker-cc","data":{"sha256":"` +
		strings.Repeat("a", 64) + `","dir":"~/.docker/cc"},"undo":"remove","gen":1}]}}`)
	w.run.On("systemctl", "is-active", "docker.service").Prints("active\n")
	w.write("etc/abox/opencode/opencode.jsonc", "// abox\n{\"plugins\": [\"/elsewhere\"]}\n", 0o444)
	w.newDoctorAs(false)
	wantChecks(t, w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks, ok("extension docker", "docker.service is active"),
		warn("extension docker", "plugin docker-cc: not checked. Run sudo abox doctor to check it"))
}

// With a project configured, an installed extension whose plugin maps the projects' folders to banks names
// each project's bank once; with no project, no line.
func TestTheDoctorNamesTheProjectsBanks(t *testing.T) {
	w := newDoctorWorld(t)
	manifest := `{"id":"docker","version":"1.0.0","name":"Docker","description":"Docker.","harness":{"opencode":{"plugins":[{"name":"docker-oc",` +
		`"url":"https://registry.test/docker-oc.tgz","sha256":"` + strings.Repeat("a", 64) + `","dir":"~/.docker/oc","entry":"index.js",` +
		`"config":{"content":{},"target":"~/.docker/oc.json","folders":{"key":"mapPathToBank","name":"coding-agent::{name}"}}}]}}}`
	w.writeManifest(`,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"","status":"installed",` +
		`"digest":"sha256:0","manifest":` + manifest + `,"journal":[{"n":1,"kind":"plugin","key":"docker-oc","data":{"sha256":"` +
		strings.Repeat("a", 64) + `","dir":"~/.docker/oc"},"undo":"remove","gen":1}]}}`)
	w.run.On("systemctl", "is-active", "docker.service").Prints("active\n")
	folder := filepath.Join(w.agentsHome(), ".docker", "oc")
	w.write("etc/abox/opencode/opencode.jsonc", "// abox\n{\"plugins\": [\""+folder+"\"]}\n", 0o444)
	unit := ok("extension docker", "docker.service is active")
	plugin := warn("extension docker", "plugin docker-oc: not checked. Run sudo abox doctor to check it")
	checks := func() []Check {
		w.newDoctorAs(false)
		return w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks
	}
	wantChecks(t, checks(), unit, plugin)

	w.write("etc/abox/config.json", projectsConfig(t, `[
      {"slug":"o/a","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/b","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/c","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`,
		`[{"name":"shop","repos":["o/a","o/b"]},{"name":"tools","repos":["o/c"]}]`), 0o644)
	wantChecks(t, checks(), unit, plugin,
		ok("extension docker", "each project uses its own bank: coding-agent::project.shop, coding-agent::project.tools"))
	// A renamed project's line names the bank it uses, its first name's
	w.write("etc/abox/project-renames.json", `{"renames": [{"from": "first", "to": "tools", "at": "x"}]}`, 0o644)
	wantChecks(t, checks(), unit, plugin,
		ok("extension docker", "each project uses its own bank: coding-agent::project.shop, coding-agent::project.first"))
}
