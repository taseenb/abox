package life

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The gateway's audit folder is a logs folder: kept and named in the retained record, removed with --purge-logs.
func TestTheGatewaysLogsGoWithTheLogs(t *testing.T) {
	for _, purge := range []bool{true, false} {
		u, p, _ := runWorld(t, "")
		audit := box.GatewayAuditFile(p)
		if err := os.MkdirAll(filepath.Dir(audit), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(audit, []byte("{}\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		editInstance(t, p, `"packages":[]`, jqPackage)
		u.Opt = UninstallOptions{Yes: true, PurgeLogs: purge}
		u.Test = true
		if err := u.Run(); err != nil {
			t.Fatalf("purge %v: %v", purge, err)
		}
		_, err := os.Stat(box.GatewayLogDir(p))
		data, _ := os.ReadFile(p.Retained)
		if purge {
			if !os.IsNotExist(err) {
				t.Errorf("--purge-logs kept the gateway's logs: %v", err)
			}
			continue
		}
		if err != nil {
			t.Errorf("the gateway's logs were removed without --purge-logs: %v", err)
		}
		if !strings.Contains(string(data), box.GatewayLogDir(p)) {
			t.Errorf("the kept gateway's logs are not in the retained record:\n%s", data)
		}
	}
}

// The last line names what stays and no purge removes, with the retained record or without: "nothing" only when the
// plan kept nothing.
func TestTheUninstallSaysWhatStaysOutsideTheRecord(t *testing.T) {
	all := UninstallOptions{Yes: true, PurgeData: true, PurgeLogs: true, PurgeConfig: true, PurgePackages: true}
	config, account := all, all
	config.PurgeConfig = false
	account.KeepAccount = true
	kept := UninstallOptions{Yes: true, KeepAccount: true}
	const next = "in a release tree (the abox command is gone).\n"
	shared := `"secrets":{"key":null,"items":[{"name":"theirs","file":"/x","provenance":"adopted"}]}`
	for name, c := range map[string]struct {
		opt     UninstallOptions
		secrets string
		want    string
	}{
		"nothing":     {all, "", "abox is uninstalled. Nothing of it is left.\n"},
		"the config":  {config, "", "abox is uninstalled. What stays: the admin's configuration ADMIN/.abox.\n"},
		"the account": {account, "", "abox is uninstalled. What stays: the account abox.\n"},
		"both": {config, shared, "abox is uninstalled. What stays: the credentials abox found shared or adopted; " +
			"the admin's configuration ADMIN/.abox.\n"},
		"a record, and more": {kept, shared, next + "That command leaves the account abox; the credentials abox found shared or adopted; " +
			"the admin's configuration ADMIN/.abox; the packages abox installed.\n"},
		"a record alone": {UninstallOptions{Yes: true, PurgeConfig: true, PurgePackages: true}, "", next},
	} {
		t.Run(name, func(t *testing.T) {
			u, p, run := runWorld(t, "", withAccount)
			run.On("userdel")
			admin := p.Root + "/home/tester"
			writeTestFile(t, admin+"/.abox/config.json", "{}\n", 0o600)
			editInstance(t, p, `"packages":[]`, `"account":{"name":"abox"},`+jqPackage)
			editInstance(t, p, `"paths":[]`, `"paths":[{"path":"`+p.LogDir+`","kind":"dir","provenance":"created"}]`)
			writeTestFile(t, p.LogDir+"/x.log", "x\n", 0o600)
			if c.secrets != "" {
				editInstance(t, p, `"secrets":{"key":null,"items":[]}`, c.secrets)
			}
			u.Opt, u.Test = c.opt, true
			if err := u.Run(); err != nil {
				t.Fatal(err)
			}
			if out, want := u.S.Out.(*bytes.Buffer).String(), strings.ReplaceAll(c.want, "ADMIN", admin); !strings.HasSuffix(out, want) {
				t.Errorf("want %q at the end of:\n%s", want, out)
			}
		})
	}
}
