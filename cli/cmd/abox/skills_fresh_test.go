package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/commands"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/skills/firstparty"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The abox skill (cli/internal/skills/firstparty/abox) holds two references generated from the code: abox's commands
// (the registry, as help all groups them) and the configuration's keys (box.Config). TestFirstPartySkillsFresh holds
// each equal to its source (ABOX_GOLDEN_UPDATE=1 writes them again); every `abox …` command the two SKILL.md files name
// is held to the registry.

const firstPartyDir = "../../internal/skills/firstparty"

// releaseRegistry: the release's commands, without the test build's hooks.
func releaseRegistry() *cli.Registry {
	return commands.New(remote.NewClient(remote.NewResolver(sys.OSFS{NoSync: true}, func(string) string { return "" })))
}

// generatedReferences: each generated file by its path below firstPartyDir, written with the version mark.
func generatedReferences(t *testing.T) map[string][]byte {
	t.Helper()
	return map[string][]byte{
		"abox/references/commands.md": commandsReference(t, releaseRegistry()),
		"abox/references/config.md":   configReference(t),
	}
}

func TestFirstPartySkillsFresh(t *testing.T) {
	want := generatedReferences(t)
	update := os.Getenv("ABOX_GOLDEN_UPDATE") == "1"
	for _, rel := range slices.Sorted(maps.Keys(want)) {
		path := filepath.Join(firstPartyDir, filepath.FromSlash(rel))
		if update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, want[rel], 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want[rel]) {
			t.Errorf("%s is stale (cd cli && ABOX_GOLDEN_UPDATE=1 go test ./cmd/abox/ -run FirstPartySkills writes it): %v", rel, err)
		}
	}
}

// ---- abox/references/commands.md: help all's headings, each top-level word's commands under its heading

// helpHeadings: the headings of `abox help all` in order, with the top-level words each lists.
func helpHeadings(t *testing.T, reg *cli.Registry) ([]string, map[string][]string) {
	t.Helper()
	h := clitest.New(nil)
	if code := h.Run(reg, "help", "all"); code != 0 {
		t.Fatalf("help all: exit %d, %s", code, h.Err.String())
	}
	var order []string
	words := map[string][]string{}
	heading := ""
	for _, line := range strings.Split(h.Out.String(), "\n") {
		switch {
		case line == "", strings.HasPrefix(line, "usage:"), strings.HasPrefix(line, "abox "), strings.HasPrefix(line, "-"):
		case !strings.HasPrefix(line, " "):
			heading = line
			order = append(order, heading)
		case strings.HasPrefix(line, "  ") && line[2] != ' ':
			if w := strings.Fields(line)[0]; heading != "" && !slices.Contains(words[heading], w) {
				words[heading] = append(words[heading], w)
			}
		}
	}
	if len(order) < 5 {
		t.Fatalf("help all's headings: %q", order)
	}
	return order, words
}

func commandsReference(t *testing.T, reg *cli.Registry) []byte {
	t.Helper()
	order, words := helpHeadings(t, reg)
	infos := reg.Describe(false)
	var b strings.Builder
	b.WriteString("# abox's commands (abox " + firstparty.VersionMark + ")\n\n")
	b.WriteString("Every command, grouped as `abox help all` groups them: its words and arguments, where it runs and " +
		"what it does. WHERE: `box` runs on the box (from a client: `abox -b BOX COMMAND`, or the default box), " +
		"`client` on this machine, `both` on this machine then the box, `anywhere` here or on the box named. Every " +
		"command takes `--json` (one JSON object) and `-v` (the details); `abox COMMAND -h` prints its options and " +
		"examples. Generated from the command registry.\n")
	listed := map[string]bool{}
	for _, heading := range order {
		fmt.Fprintf(&b, "\n## %s\n\n| Command | Where | What |\n|---|---|---|\n", heading)
		for _, w := range words[heading] {
			for _, c := range infos {
				if first, _, _ := strings.Cut(c.Command, " "); first != w || listed[c.Command] {
					continue
				}
				listed[c.Command] = true
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", mdCell(strings.TrimSpace("abox "+c.Command+" "+c.Args)), c.Where,
					mdCell(c.Summary))
			}
		}
	}
	for _, c := range infos {
		if !listed[c.Command] {
			t.Errorf("%s is under no heading of help all", c.Command)
		}
	}
	return []byte(b.String())
}

func mdCell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

// ---- abox/references/config.md: box.Config's keys (the table Validate's unknown-key check walks)

// configKeyText: one line per key of config.json. A key the code adds needs its line here, and a line whose key the
// code dropped fails.
var configKeyText = map[string]string{
	"schema_version":                           "the file's schema; `abox install` writes it, never edit it",
	"admin_user":                               "the box's admin account (the one that ran the install); written by the install",
	"repos":                                    "the repositories the box serves, one entry each; managed with `abox repos add`, `repos set`, `repos remove`",
	"repos[].slug":                             "`owner/name`, the repository; listed once",
	"repos[].base":                             "the branch the pull requests target (a valid git branch name)",
	"repos[].setup":                            "the commands that prepare the clone (its dependencies), run in order before `test`",
	"repos[].test":                             "the commands that check a change, run in order; a run delivers only when they pass",
	"repos[].timeout_min":                      "a run's time limit in minutes (more than 0); past it the run times out",
	"repos[].enabled":                          "`false` keeps the repository configured but takes no new work for it",
	"repos[].max_parallel_runs":                "how many runs of this repository may go at once, 1 to 4 (default 1), never more than the box's",
	"repos[].harness":                          "the harness its runs start on when the task names none (an installed harness's id); default its project's, else the box's default",
	"repos[].new_thread_hint":                  "`false`: a new issue with no command gets no reply saying how to start (default `true`)",
	"repos[].handoff_tokens":                   "the context size (tokens) at which the lead hands off to a fresh session: 20000 to 2000000 (default 300000; at most 70% of the model's window)",
	"repos[].plan_first":                       "`true`: a command with no verb that starts a task plans first, as `plan` (default `false`)",
	"repos[].plan_folder":                      "the folder of the plan files on the branch: a relative path, no `..`, not `.git` (default `plans`)",
	"repos[].keep_plan":                        "`false`: the last phase's commit removes the plan's folder (default `true`: kept in the merged pull request)",
	"projects":                                 "optional: repositories worked on together, one entry each; a repository is in at most one project",
	"projects[].name":                          "the project's name: 2 to 32 of a-z, 0-9 and -, starting with a letter; no abox command word, harness alias verb or repository's name",
	"projects[].repos":                         "its repositories: one or more of `repos[]`, each listed once",
	"projects[].max_parallel_runs":             "how many of the project's runs may go at once, 1 to 4 (default 1)",
	"projects[].timeout_min":                   "a run's time limit in minutes (more than 0); default the largest of its repositories'",
	"projects[].harness":                       "the harness its runs start on when neither the task nor the repository names one (an installed harness's id); default the box's",
	"projects[].handoff_tokens":                "the project's `handoff_tokens` for its tasks, as a repository's (default 300000)",
	"projects[].plan_first":                    "the project's `plan_first` for its tasks; set, it replaces its repositories' (default `false`)",
	"projects[].people":                        "optional: the project's own people list, which replaces the box's for its repositories (as `people`)",
	"projects[].people[].name":                 "the person's name (as `people[].name`)",
	"projects[].people[].ids":                  "the person's ids (as `people[].ids`)",
	"people":                                   "who may start, steer or stop a run: one entry per person; nobody else is acted on (empty: nobody); `abox doctor` warns when nobody is listed",
	"people[].name":                            "the person's name: 1 to 64 printable characters",
	"people[].ids":                             "the person's ids, one or more: `<source>:<handle>` (the source's id and the person's login there), compared without case; an id is listed once",
	"bindings":                                 "links a source's channel to a repository or a project, for the messages that name none (a chat's); a channel is bound once per source",
	"bindings[].source":                        "the source's id: a-z, 0-9 and -",
	"bindings[].channel":                       "the channel's id in the source: 1 to 200 printable characters",
	"bindings[].repo":                          "the repository its messages are for (owner/repo); set this or `project`",
	"bindings[].project":                       "the project its messages are for (its first repository is the task's home); set this or `repo`",
	"mentions":                                 "how a comment starts or steers work",
	"mentions.prefix":                          "the comment prefix (default `/abox`): `/` and a lowercase word",
	"providers":                                "the model providers' settings by provider id; a catalog provider needs none (its key: `abox provider login`)",
	"providers.ID.settings":                    "a custom provider's settings",
	"providers.ID.settings.baseURL":            "a custom provider's endpoint",
	"providers.ID.models":                      "a custom provider's models by key",
	"providers.ID.models.KEY.modelID":          "the model's id at the provider",
	"providers.ID.models.KEY.name":             "the model's name as shown",
	"providers.ID.models.KEY.limit":            "the model's token limits",
	"providers.ID.models.KEY.limit.context":    "the context window, in tokens",
	"providers.ID.models.KEY.limit.input":      "the most input tokens",
	"providers.ID.models.KEY.limit.output":     "the most output tokens",
	"providers.ID.models.KEY.cost":             "the model's price in USD per million tokens: what the budgets count",
	"providers.ID.models.KEY.cost.input":       "per million input tokens",
	"providers.ID.models.KEY.cost.output":      "per million output tokens",
	"providers.ID.models.KEY.cost.cache":       "the cache's prices",
	"providers.ID.models.KEY.cost.cache.read":  "per million tokens read from the cache",
	"providers.ID.models.KEY.cost.cache.write": "per million tokens written to the cache",
	"providers.ID.env":                         "the variable names that carry the provider's key, overriding the catalog's; never a reserved name",
	"limits":                                   "the spend and work limits",
	"limits.max_fix_loops":                     "review rounds before the lead must stop and deliver (default 2; `0` disables)",
	"limits.max_cost_per_run_usd":              "the most one run may cost in USD (default 2; `0` disables); a signed-in harness is unpriced",
	"limits.max_cost_per_day_usd":              "the most abox may spend in one UTC day across every repository (default 15; `0` disables)",
	"limits.trail_retention_days":              "days a run's trail is kept (default 30; `0` keeps them)",
	"limits.trail_max_mb":                      "the size cap of all trails together (default 1024; `0` disables)",
	"limits.max_parallel_runs":                 "runs the box carries at once: `\"auto\"` (default, from the cores, memory and disk) or 1 to 16",
	"limits.max_builders_per_run":              "builders a run's lead may run at once, 1 to 6 (default 1)",
	"limits.stall_min":                         "minutes an agent turn may stay silent before abox interrupts it and nudges the agent once, then blocks the run (default 10; fractions allowed; `0` disables)",
	"limits.stall_nudge":                       "whether a silent turn is nudged once before its run is blocked (default `true`; `false` blocks at the first window)",
	"limits.max_run_min":                       "the most minutes one run may take from its start (default `0`: no limit)",
	"limits.max_sessions":                      "the most sessions a task may use before it pauses (default 50)",
	"limits.max_question_rounds":               "the question rounds a task may ask, triage and the lead together: 0 to 10 (default 5; `0`: none)",
	"extensions":                               "the installed extensions by id, each with its options (`{}` for the defaults); managed with `abox ext add`, `ext set`, `ext remove`",
	"extensions.ID":                            "an extension's options, as its manifest declares them (`abox ext set ID KEY=VALUE`)",
	"extensions.HARNESS.models":                "the harness's models (HARNESS: the harness extension's id, which `abox status` names); set with `abox model set`",
	"extensions.HARNESS.models.default":        "the default model (`provider/model`, or `provider/model#variant`): every role without its own; no work starts without one",
	"extensions.HARNESS.models.small":          "the small model: session titles, and an extension's model when it has none of its own; unset: the default",
	"extensions.HARNESS.models.abox":           "the abox agent's model, the one `abox ask` uses; unset: the default",
	"extensions.HARNESS.models.roles":          "a model per role (`abox model set --role ROLE`); a role without one runs on the default",
	"backup":                                   "the whole-box backup",
	"backup.scheduled":                         "the nightly backup (default `true`); `false` turns it off",
	"harness":                                  "the box's default harness: the id of a harness under `extensions`; the first harness's `abox ext add` sets it, `abox harness default ID` changes it",
}

// configRow is one key of config.json: its path and type.
type configRow struct{ key, kind string }

// configRows: box.Config's keys (its config tags) depth first, then the harness's models (box.HarnessModels).
func configRows() []configRow {
	var rows []configRow
	var walk func(prefix string, t reflect.Type)
	walk = func(prefix string, t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("config")
			if tag == "" || tag == "-" {
				continue
			}
			key := prefix + tag
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			switch {
			case ft.Kind() == reflect.Slice && isNamedType(ft.Elem()):
				item := ft.Elem().Field(1).Type
				name := "ID"
				if tag == "models" {
					name = "KEY"
				}
				rows = append(rows, configRow{key, "object of " + plural(kindOf(item)) + " by " + strings.ToLower(name)})
				if item.Kind() == reflect.Struct {
					walk(key+"."+name+".", item)
				} else {
					rows = append(rows, configRow{key + "." + name, kindOf(item)})
				}
			case ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct:
				rows = append(rows, configRow{key, "list of objects"})
				walk(key+"[].", ft.Elem())
			case ft.Kind() == reflect.Struct && ft != reflect.TypeOf(box.Number("")) && ft != reflect.TypeOf(box.ParallelRuns{}):
				rows = append(rows, configRow{key, "object"})
				walk(key+".", ft)
			default:
				rows = append(rows, configRow{key, kindOf(ft)})
			}
		}
	}
	walk("", reflect.TypeOf(box.Config{}))
	rows = append(rows, configRow{"extensions.HARNESS.models", "object"})
	models := reflect.TypeOf(box.HarnessModels{})
	for i := range models.NumField() {
		f := models.Field(i)
		key := "extensions.HARNESS.models." + strings.ToLower(f.Name)
		if f.Type == reflect.TypeOf(box.RoleModels(nil)) {
			rows = append(rows, configRow{key, "object of model references by role: " + strings.Join(box.Roles, ", ")})
			continue
		}
		rows = append(rows, configRow{key, "model reference"})
	}
	return rows
}

func isNamedType(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && strings.HasPrefix(t.Name(), "Named[")
}

func kindOf(t reflect.Type) string {
	switch {
	case t == reflect.TypeOf(box.Number("")):
		return "number"
	case t == reflect.TypeOf(box.ParallelRuns{}):
		return "`\"auto\"` or number"
	case t.Kind() == reflect.String:
		return "string"
	case t.Kind() == reflect.Bool:
		return "boolean"
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String:
		return "list of strings"
	case t.Kind() == reflect.Interface:
		return "object"
	case t.Kind() == reflect.Struct:
		return "object"
	}
	return t.String()
}

func plural(s string) string { return strings.TrimSuffix(s, "s") + "s" }

func configReference(t *testing.T) []byte {
	t.Helper()
	rows := configRows()
	var b strings.Builder
	b.WriteString("# config.json, key by key (abox " + firstparty.VersionMark + ")\n\n")
	b.WriteString("`~/.abox/config.json` on the client is the configuration the box runs (`/etc/abox/config.json` " +
		"its deployed copy). Edit it, then `abox config sync` sends it to the box and applies it; `abox config " +
		"edit` edits the box's copy; `abox config validate` checks it. Any key not below is refused, with its JSON " +
		"path. In a key, `[]` is each item of a list, `ID` and `KEY` any name, `HARNESS` the harness extension's id " +
		"(`abox status` names it). Generated from the configuration's type.\n\n")
	b.WriteString("| Key | Type | What |\n|---|---|---|\n")
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.key] = true
		text, ok := configKeyText[r.key]
		if !ok {
			t.Errorf("config.json's key %s has no line in configKeyText", r.key)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", r.key, r.kind, mdCell(text))
	}
	for _, k := range slices.Sorted(maps.Keys(configKeyText)) {
		if !seen[k] {
			t.Errorf("configKeyText names %s, a key config.json no longer has", k)
		}
	}
	return []byte(b.String())
}

// ---- every `abox …` the SKILL.md files name is a command

// A command line in a SKILL.md: inline code, or a line of a fenced block (after an optional `$ ` and `sudo `).
var (
	aboxInline  = regexp.MustCompile("`(?:sudo )?abox ([^`]+)`")
	fencedBlock = regexp.MustCompile("(?ms)^[ \t]*```[a-z]*\n(.*?)^[ \t]*```")
	aboxBlock   = regexp.MustCompile(`(?m)^\s*(?:\$ )?(?:sudo )?abox (.+)$`)
	plainWord   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// placeholder: a line that names a command in general (`abox COMMAND -h`, `abox …`)
	placeholder = regexp.MustCompile(`^(…|[A-Z][A-Z_-]*)$`)
)

// commandProblem: why `abox LINE` names no command, "" when it does: its leading plain words are a command (its
// arguments after it, when it takes some) or a group's words.
func commandProblem(reg *cli.Registry, line string) string {
	fields := strings.Fields(line)
	for len(fields) > 0 && (fields[0] == "-v" || fields[0] == "-b" || fields[0] == "--box") {
		if fields[0] != "-v" && len(fields) > 1 {
			fields = fields[1:]
		}
		fields = fields[1:]
	}
	if len(fields) > 0 && placeholder.MatchString(fields[0]) {
		return ""
	}
	var words []string
	for _, f := range fields {
		if !plainWord.MatchString(f) {
			break
		}
		words = append(words, f)
	}
	if len(words) == 0 {
		return "no command word"
	}
	known := map[string]cli.CommandInfo{}
	groups := map[string]bool{}
	for _, c := range reg.Describe(true) {
		known[c.Command] = c
		parts := strings.Fields(c.Command)
		for n := 1; n < len(parts); n++ {
			groups[strings.Join(parts[:n], " ")] = true
		}
	}
	for k := len(words); k > 0; k-- {
		name := strings.Join(words[:k], " ")
		if c, ok := known[name]; ok {
			if k < len(words) && strings.TrimSpace(c.Args) == "" {
				return fmt.Sprintf("%q is not a command under abox %s", words[k], name)
			}
			return ""
		}
		if groups[name] {
			if k < len(words) {
				return fmt.Sprintf("%q is not a command under abox %s", words[k], name)
			}
			return ""
		}
	}
	return fmt.Sprintf("%q is not a command", words[0])
}

// manifestWords: the shipped extensions' declared words, each with its verbs: `abox github token` is the
// github extension's, not the core's.
func manifestWords(t *testing.T) map[string]map[string]bool {
	t.Helper()
	paths, err := filepath.Glob("../../../extensions/*/extension.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no manifests: %v", err)
	}
	out := map[string]map[string]bool{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Commands *struct {
				Word  string                     `json:"word"`
				Verbs map[string]json.RawMessage `json:"verbs"`
			} `json:"commands"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if m.Commands != nil {
			out[m.Commands.Word] = map[string]bool{}
			for v := range m.Commands.Verbs {
				out[m.Commands.Word][v] = true
			}
		}
	}
	return out
}

// declaredWord: `abox LINE` is an extension's word alone, or one of its verbs.
func declaredWord(words map[string]map[string]bool, line string) bool {
	fields := strings.Fields(line)
	for len(fields) > 0 && (fields[0] == "-v" || fields[0] == "-b" || fields[0] == "--box") {
		if fields[0] != "-v" && len(fields) > 1 {
			fields = fields[1:]
		}
		fields = fields[1:]
	}
	if len(fields) == 0 || words[fields[0]] == nil {
		return false
	}
	return len(fields) == 1 || !plainWord.MatchString(fields[1]) || words[fields[0]][fields[1]]
}

func TestTheSkillsNameOnlyCommandsThatExist(t *testing.T) {
	reg := releaseRegistry()
	words := manifestWords(t)
	for _, name := range firstparty.Names() {
		text, err := os.ReadFile(filepath.Join(firstPartyDir, name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, m := range aboxInline.FindAllStringSubmatch(string(text), -1) {
			lines = append(lines, m[1])
		}
		for _, block := range fencedBlock.FindAllStringSubmatch(string(text), -1) {
			for _, m := range aboxBlock.FindAllStringSubmatch(block[1], -1) {
				lines = append(lines, m[1])
			}
		}
		if len(lines) < 10 {
			t.Errorf("%s: only %d commands named", name, len(lines))
		}
		for _, line := range lines {
			if problem := commandProblem(reg, line); problem != "" && !declaredWord(words, line) {
				t.Errorf("%s: `abox %s`: %s", name, line, problem)
			}
		}
	}
}

// The check itself: a command, its arguments, a group, a global option pass; a word that is no command fails.
func TestTheCommandCheckRefusesAWordThatIsNoCommand(t *testing.T) {
	reg := releaseRegistry()
	for line, ok := range map[string]bool{
		"status":                   true,
		"-b prod status":           true,
		"repos add acme/api":       true,
		"ext":                      true,
		"ext add hello":            true,
		"model set default p/m":    true,
		"COMMAND -h":               true,
		"stauts":                   false,
		"ext ad":                   false,
		"status now":               false,
		"config frobnicate --json": false,
	} {
		if got := commandProblem(reg, line) == ""; got != ok {
			t.Errorf("abox %s: passes %v, want %v (%s)", line, got, ok, commandProblem(reg, line))
		}
	}
}

// The developer skill's two examples pass validation as written.
func TestTheDeveloperSkillsExamplesValidate(t *testing.T) {
	_, refs, err := firstparty.Skill("abox-extension-developer")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range ext.DeveloperReferences(buildinfo.Version) {
		refs[f.Path] = string(f.Data)
	}
	for _, ex := range []string{"example", "example-tool"} {
		files := map[string][]byte{}
		for p, data := range refs {
			if rel, ok := strings.CutPrefix(p, "references/"+ex+"/"); ok {
				files[rel] = []byte(data)
			}
		}
		if len(files) == 0 {
			t.Fatalf("no references/%s/", ex)
		}
		if v := ext.ValidateOutside(ext.FilesReader("/x/"+ex, files), "/x/"+ex, []string{"docker", "hindsight", "mise"}); !v.OK || v.ID != ex {
			t.Errorf("%s: %+v", ex, v)
		}
	}
}
