package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The engine's credential, Compose and image rules, on the test catalog's ext-test.

// A credential guarding data (unless_data) is never generated while that path holds data: the converge fails and says
// how to supply it. An empty path gets one generated; a sealed one stays.
func TestACredentialIsNeverGeneratedOverItsData(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", func(m map[string]any) {
		object(object(m, "credentials"), "ext_test_db")["unless_data"] = "/var/lib/ext-test/db"
	})
	db := filepath.Join(w.root, "var/lib/ext-test/db")
	writeTestFile(t, filepath.Join(db, "PG_VERSION"), "18\n", 0o600)
	err := w.e.Apply(w.desired(extTestConfig))
	if want := "ext_test_db is not sealed, but /var/lib/ext-test/db holds data made with it. Run sudo abox auth set ext_test_db --secret-file FILE"; err == nil ||
		!strings.HasSuffix(reason(err), want) {
		t.Fatalf("over data: %v", err)
	}
	if w.e.B.Store.Has("ext_test_db") {
		t.Fatal("a credential was generated over the data")
	}
	if err := os.Remove(filepath.Join(db, "PG_VERSION")); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(extTestConfig))
	if !w.e.B.Store.Has("ext_test_db") || !w.e.B.Store.Has("ext_test_secret") {
		t.Fatal("an empty folder: no credential generated")
	}
	writeTestFile(t, filepath.Join(db, "PG_VERSION"), "18\n", 0o600)
	sealed := func() int {
		n := 0
		for _, c := range w.run.Calls() {
			if strings.HasPrefix(c, "systemd-creds encrypt") && strings.Contains(c, "ext_test_db") {
				n++
			}
		}
		return n
	}
	before := sealed()
	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.0.1" })
	w.mustApply(w.desired(extTestConfig))
	if sealed() != before {
		t.Error("a sealed credential was generated again")
	}
}

// Hooks and command checks of an extension with compose.yaml get COMPOSE_PROJECT_NAME and COMPOSE_FILE; others neither.
func TestTheHooksOfAComposeExtensionGetItsProject(t *testing.T) {
	w := newExtWorld(t)
	writeTestFile(t, filepath.Join(w.catalog, "docker", ext.ManifestFile), `{"id": "docker", "version": "1.0.0", "name": "Docker",
  "description": "The engine, for the engine's tests.", "icon": "icon.png"}`, 0o644)
	writeIcon(t, filepath.Join(w.catalog, "docker"))
	writeTestFile(t, filepath.Join(w.catalog, "ext-test", ext.ComposeFile), "services:\n  a:\n    image: x\n"+ext.ComposeNetworks, 0o644)
	w.edit("ext-test", func(m map[string]any) {})
	file := "COMPOSE_FILE=" + filepath.Join(w.e.Cat["ext-test"].Dir, ext.ComposeFile)
	for _, role := range []string{ext.HookBackup, CheckRole} {
		if env := w.e.hookEnv(w.e.Cat["ext-test"], role, nil).List(); !slices.Contains(env, "COMPOSE_PROJECT_NAME=abox-ext-test") ||
			!slices.Contains(env, "ABOX_BRIDGE="+ext.Bridge("ext-test")) ||
			!slices.Contains(env, file) {
			t.Errorf("%s: %q", role, env)
		}
	}
	if env := w.e.hookEnv(w.e.Cat["docker"], ext.HookBackup, nil).List(); slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "COMPOSE_PROJECT_NAME=") }) {
		t.Errorf("an extension without Compose files: %q", env)
	}
}

// Hooks get the images as ABOX_EXT_IMAGES; a purge docker-rmis those present, once each.
func TestThePurgeRemovesTheManifestsImages(t *testing.T) {
	w := newExtWorld(t)
	writeTestFile(t, filepath.Join(w.catalog, "docker", ext.ManifestFile), `{"id": "docker", "version": "1.0.0", "name": "Docker",
  "description": "The engine, for the engine's tests.", "icon": "icon.png"}`, 0o644)
	writeIcon(t, filepath.Join(w.catalog, "docker"))
	const app, db = "ghcr.io/o/app:1.0@sha256:" + testDigest, "docker.io/o/db:18@sha256:" + testDigest
	w.edit("ext-test", func(m map[string]any) {
		m["requires"] = []any{"docker"}
		m["capabilities"] = map[string]any{"docker": map[string]any{"images": map[string]any{"app": app, "db": db}}}
	})
	if env := w.e.hookEnv(w.e.Cat["ext-test"], ext.HookBackup, nil).List(); !slices.Contains(env, `ABOX_EXT_IMAGES={"app":"`+app+`","db":"`+db+`"}`) {
		t.Errorf("the hooks' environment %q", env)
	}
	if env := w.e.hookEnv(w.e.Cat["docker"], ext.HookBackup, nil).List(); slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "ABOX_EXT_IMAGES=") }) {
		t.Errorf("an extension without images: %q", env)
	}
	w.run.On("docker", "image", "inspect", app).Once() // present: nothing to pull
	w.run.On("docker", "image", "inspect", db).Once()
	w.mustApply(w.desired(`{"extensions": {"docker": {}, "ext-test": {}}}`))
	for _, ref := range []string{app, db} { // the converge enters them, a purge's
		if e, ok := w.state()["ext-test"].Journal.Get(ext.KindImage, ref); !ok || e.Undo != ext.UndoPurge {
			t.Errorf("the image %s: %+v", ref, e)
		}
	}
	w.run.On("docker", "info")
	w.run.On("docker", "image", "inspect", app)
	w.run.On("docker", "image", "inspect", db).Exits(1)
	w.run.On("docker", "rmi")
	paths, images, _, err := w.e.PurgeTargets("ext-test")
	if err != nil || !slices.Equal(images, []string{app}) || len(paths) == 0 {
		t.Fatalf("purge targets %q %q %v", paths, images, err)
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if !w.run.Called("docker rmi "+app) || w.run.Called("docker rmi "+db) {
		t.Errorf("the images removed: %q", w.run.Calls())
	}
}

const testDigest = "c29f30688a9ad961691bdf0ec1650717cc132a5814619d80f80463d6e4c42e47"

// CredentialOwner names the installed extension whose recorded manifest declares the credential.
func TestTheCredentialsOwner(t *testing.T) {
	w := newExtWorld(t)
	if _, err := CredentialOwner(sys.OSFS{}, w.p, "ext_test_db"); err == nil || !strings.Contains(err.Error(), "is not a credential of an installed extension") {
		t.Fatalf("nothing installed: %v", err)
	}
	w.mustApply(w.desired(extTestConfig))
	if id, err := CredentialOwner(sys.OSFS{}, w.p, "ext_test_db"); err != nil || id != "ext-test" {
		t.Errorf("installed: %q %v", id, err)
	}
	if _, err := CredentialOwner(sys.OSFS{}, w.p, "github_token"); err == nil {
		t.Error("abox's own credential is an extension's")
	}
}
