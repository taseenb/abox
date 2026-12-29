package box

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// Paths is where everything of a box lives, and the only place a path is spelled. Tags: `var` (Assignments' name),
// `env` (overrides, first non-empty wins; "-" derived), `def` (default, may name an earlier {Field}). Only the test
// build reads the overrides: a release's paths are the box's own (testdata/golden/paths.txt pins them).
type Paths struct {
	Root string `var:"ROOT" env:"ABOX_ROOT" def:""`

	// The service account: group, uid and home from the passwd database when it exists, unless the environment says.
	User  string `var:"ABOX_USER" def:"abox"`
	Group string `var:"ABOX_GROUP" def:"{User}" account:"group"`
	UID   string `var:"ABOX_UID_NUM" def:"" account:"uid"`
	Home  string `var:"ABOX_HOME" def:"{Root}/home/{User}" account:"home"`

	AptKeyrings string `var:"ABOX_APT_KEYRINGS" def:"{Root}/etc/apt/keyrings"`
	AptSources  string `var:"ABOX_APT_SOURCES" def:"{Root}/etc/apt/sources.list.d"`

	Tree string `var:"ABOX_TREE" def:"{Root}/opt/abox"`
	Bin  string `var:"ABOX_BIN" env:"-" def:"{Tree}/bin"`

	// NodeVersion: its archives' sums are hostpkg's nodeSHA256.
	NodeVersion string `var:"NODE_VERSION" def:"26.15.1"`

	HarnessPort int    `var:"ABOX_HARNESS_PORT" def:"49380"`
	HarnessURL  string `var:"ABOX_HARNESS_URL" def:"http://127.0.0.1:{HarnessPort}"`
	WebPort     int    `var:"ABOX_WEB_PORT" def:"49381"`

	Etc              string `var:"ABOX_ETC" def:"{Root}/etc/abox"`
	Systemd          string `var:"ABOX_SYSTEMD" def:"{Root}/etc/systemd/system"`
	LocalBin         string `var:"ABOX_LOCAL_BIN" def:"{Root}/usr/local/bin"`
	ComposePluginDir string `var:"ABOX_COMPOSE_PLUGIN_DIR" def:"{Root}/usr/local/lib/docker/cli-plugins"`
	ComposePlugin    string `var:"ABOX_COMPOSE_PLUGIN" def:"{ComposePluginDir}/docker-compose"`

	LogDir         string `var:"ABOX_LOG_DIR" def:"{Root}/var/log/abox"`
	Credstore      string `var:"ABOX_CREDSTORE" def:"{Root}/etc/credstore.encrypted"`
	TmpDir         string `var:"ABOX_TMP_DIR" def:"{Root}/tmp"`
	StateDir       string `var:"ABOX_STATE_DIR" def:"{Root}/var/lib/abox"`
	Instance       string `var:"ABOX_INSTANCE" def:"{Etc}/instance.json"`
	Retained       string `var:"ABOX_RETAINED" def:"{StateDir}/retained.json"`
	ConfigDeployed string `var:"ABOX_CONFIG_DEPLOYED" def:"{Etc}/config.json"`
	Paused         string `var:"ABOX_STANDBY" def:"{Etc}/STANDBY"`
	Marker         string `var:"ABOX_MARKER" def:"abox-service-account"`
}

type Account struct {
	Group string
	UID   string
	Home  string
}

type AccountLookup func(name string) (Account, bool)

var placeholder = regexp.MustCompile(`\{([A-Za-z]+)\}`)

func PathsFromEnv(getenv func(string) string, lookup AccountLookup) (Paths, error) {
	var p Paths
	v := reflect.ValueOf(&p).Elem()
	t := v.Type()
	resolved := map[string]string{}
	var account *Account
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		value := ""
		if envTag := field.Tag.Get("env"); envTag != "-" && testhooks.On {
			chain := []string{field.Tag.Get("var")}
			if envTag != "" {
				chain = strings.Split(envTag, ",")
			}
			for _, name := range chain {
				if value = getenv(name); value != "" {
					break
				}
			}
		}
		if value == "" {
			if kind := field.Tag.Get("account"); kind != "" && lookup != nil {
				if account == nil {
					if found, ok := lookup(resolved["User"]); ok {
						account = &found
					} else {
						account = &Account{}
					}
				}
				value = map[string]string{"group": account.Group, "uid": account.UID, "home": account.Home}[kind]
			}
		}
		if value == "" {
			var missing string
			value = placeholder.ReplaceAllStringFunc(field.Tag.Get("def"), func(m string) string {
				name := m[1 : len(m)-1]
				got, ok := resolved[name]
				if !ok {
					missing = name
				}
				return got
			})
			if missing != "" {
				return Paths{}, fmt.Errorf("box: the default of %s uses %s, which is not defined above it", field.Name, missing)
			}
		}
		resolved[field.Name] = value
		switch field.Type.Kind() {
		case reflect.String:
			v.Field(i).SetString(value)
		case reflect.Int:
			n, err := strconv.Atoi(value)
			if err != nil {
				return Paths{}, fmt.Errorf("%s must be a number, got %q", field.Tag.Get("var"), value)
			}
			v.Field(i).SetInt(int64(n))
		default:
			return Paths{}, fmt.Errorf("box: %s has a type Paths cannot resolve", field.Name)
		}
	}
	return p, nil
}

// exportedVars are the variables Assignments exports; a test-build child computes the others from ABOX_ROOT.
var exportedVars = map[string]bool{"ABOX_APT_KEYRINGS": true, "ABOX_APT_SOURCES": true, "ABOX_BIN": true, "ABOX_COMPOSE_PLUGIN": true, "ABOX_COMPOSE_PLUGIN_DIR": true, "ABOX_GROUP": true, "ABOX_HOME": true,
	"ABOX_HARNESS_PORT": true, "ABOX_HARNESS_URL": true, "ABOX_UID_NUM": true, "ABOX_USER": true,
	"ABOX_WEB_PORT": true}

// Assignments are the paths as `NAME='value'` lines for a suite to eval (`abox internal paths`, tests/paths.sh).
func (p Paths) Assignments() string {
	v := reflect.ValueOf(p)
	t := v.Type()
	type pair struct{ name, value string }
	var pairs []pair
	for i := 0; i < t.NumField(); i++ {
		name := t.Field(i).Tag.Get("var")
		if name == "" {
			continue
		}
		value := ""
		switch f := v.Field(i); f.Kind() {
		case reflect.String:
			value = f.String()
		case reflect.Int:
			value = strconv.Itoa(int(f.Int()))
		}
		pairs = append(pairs, pair{name, value})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].name < pairs[j].name })
	var b strings.Builder
	for _, kv := range pairs {
		if exportedVars[kv.name] {
			b.WriteString("export ")
		}
		b.WriteString(kv.name + "='" + strings.ReplaceAll(kv.value, "'", `'\''`) + "'\n")
	}
	return b.String()
}
