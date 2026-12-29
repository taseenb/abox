// Package ask is `abox ask` on the box: the context a question is answered with (Build: abox's skills and
// allow-listed facts of the box and of the client, never a file dumped, never a secret) and the client of the harness's
// ask operation (Harness).
package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/skills/firstparty"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's bounds (agent-harness@1's ask): a question of at most QuestionMax characters, a context of at most
// ContextMax bytes.
const (
	QuestionMax = 4000
	ContextMax  = 262144
)

// The skills a context holds: abox's always, the extension developer's when the question is about extensions.
const (
	SkillAbox      = "abox"
	SkillDeveloper = "abox-extension-developer"
)

// aboxRefs: the abox skill's references a context holds (its command and configuration references).
var aboxRefs = []string{"references/commands.md", "references/config.md"}

// ExtensionWords: a question holding one of these words (or phrases) is about extensions, and its context holds the
// extension developer's skill.
var ExtensionWords = []string{"extension", "extensions", "extension.json", "manifest", "manifests", "hook", "hooks",
	"page", "pages", "contract", "contracts", "service", "services", "abox ext", "ext add", "provides", "payload"}

var questionWord = regexp.MustCompile(`[a-z0-9][a-z0-9._-]*`)

// AboutExtensions: the question names an extension word (ExtensionWords), case aside.
func AboutExtensions(question string) bool {
	q := strings.ToLower(question)
	words := map[string]bool{}
	for _, w := range questionWord.FindAllString(q, -1) {
		words[strings.TrimRight(w, ".-_")] = true
	}
	spaced := " " + strings.Join(strings.Fields(q), " ") + " "
	for _, w := range ExtensionWords {
		if strings.Contains(w, " ") {
			if strings.Contains(spaced, " "+w+" ") {
				return true
			}
		} else if words[w] {
			return true
		}
	}
	return false
}

// Client is the machine a question comes from, as its request says it: plain words, bounded (Check).
type Client struct {
	Version string   `json:"version,omitempty"`
	OS      string   `json:"os,omitempty"`
	Arch    string   `json:"arch,omitempty"`
	Boxes   []string `json:"boxes,omitempty"`
	Box     string   `json:"box,omitempty"`
}

var clientWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// clientBoxesMax: the boxes a client names, at most.
const clientBoxesMax = 64

// Check refuses a field that is not a plain word of at most 64 characters, or more than 64 boxes (never quoting one).
func (c *Client) Check() error {
	if c == nil {
		return nil
	}
	for name, v := range map[string]string{"version": c.Version, "os": c.OS, "arch": c.Arch, "box": c.Box} {
		if v != "" && !clientWord.MatchString(v) {
			return fmt.Errorf("client.%s is not a plain word of at most 64 characters", name)
		}
	}
	if len(c.Boxes) > clientBoxesMax {
		return fmt.Errorf("client.boxes names more than %d boxes", clientBoxesMax)
	}
	for _, b := range c.Boxes {
		if !clientWord.MatchString(b) {
			return errors.New("client.boxes holds a name that is not a plain word of at most 64 characters")
		}
	}
	return nil
}

// Inputs: what Build reads. Skill nil: the binary's own skills (bundledSkill).
type Inputs struct {
	Ctx      context.Context
	S        sys.Session
	P        box.Paths
	Question string
	// Ext: the extension developer's skill too, whatever the question's words.
	Ext    bool
	Client *Client
	// Web: asked in the box's web UI; a Client's facts win (the CLI asks through the web server too).
	Web   bool
	Skill func(name string) (text string, refs map[string]string, err error)
}

// part is one block of the context; a reference may be left out to keep the context within ContextMax.
type part struct {
	tag, attrs, body string
	ref              bool
}

func (p part) text() string {
	body := p.body
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return "<" + p.tag + p.attrs + ">\n" + body + "</" + p.tag + ">\n"
}

// Build: the context of a question: the abox skill (SKILL.md and its command and configuration references), the
// extension developer's skill when asked (Ext) or when the question is about extensions, the box's facts and the
// client's. A JSON reference is held compact. Within ContextMax: the references are left out first, the last one
// first; a SKILL.md never is.
func Build(in Inputs) (string, error) {
	skill := in.Skill
	if skill == nil {
		skill = bundledSkill
	}
	ctx := in.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	names := []string{SkillAbox}
	if in.Ext || AboutExtensions(in.Question) {
		names = append(names, SkillDeveloper)
	}
	var parts []part
	for _, name := range names {
		text, refs, err := skill(name)
		if err != nil {
			return "", fmt.Errorf("the %s skill: %w", name, err)
		}
		parts = append(parts, part{tag: "skill", attrs: ` name="` + name + `" file="SKILL.md"`, body: text})
		for _, path := range referencesOf(name, refs) {
			parts = append(parts, part{tag: "skill", attrs: ` name="` + name + `" file="` + path + `"`, body: compact(path, refs[path]),
				ref: true})
		}
	}
	parts = append(parts,
		part{tag: "box", body: boxFacts(ctx, in.S, in.P)},
		part{tag: "client", body: clientFacts(in.Client, in.Web)})
	for size(parts) > ContextMax {
		i := lastRef(parts)
		if i < 0 {
			return "", fmt.Errorf("the context is %d bytes without its references, more than the harness's limit of %d", size(parts), ContextMax)
		}
		parts = append(parts[:i], parts[i+1:]...)
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.text())
	}
	return b.String(), nil
}

// compact: a JSON reference without its indentation (the manifest's schema is a third smaller), so the context holds
// it within ContextMax; the same text otherwise.
func compact(path, text string) string {
	if !strings.HasSuffix(path, ".json") {
		return text
	}
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(text)); err != nil {
		return text
	}
	return b.String()
}

// bundledSkill: the binary's skill as `abox skills export` writes it (skillscmd's skillFiles): its hand-written files
// (firstparty) and, for the extension developer's, the references made from the extension code (the manifest's
// reference, its schema, ext init's example: ext.DeveloperReferences), which its SKILL.md sends the reader to.
func bundledSkill(name string) (string, map[string]string, error) {
	text, refs, err := firstparty.Skill(name)
	if err != nil || name != SkillDeveloper {
		return text, refs, err
	}
	for _, f := range ext.DeveloperReferences(buildinfo.Version) {
		refs[f.Path] = string(f.Data)
	}
	return text, refs, nil
}

// referencesOf: the references of the skill the context holds, in order: abox's two, the developer's every text file
// but the init example's .d.ts files (types for the author's editor, 25 KB), so the schema fits beside the box's facts
// at their bound.
func referencesOf(name string, refs map[string]string) []string {
	var out []string
	if name == SkillAbox {
		for _, path := range aboxRefs {
			if _, ok := refs[path]; ok {
				out = append(out, path)
			}
		}
		return out
	}
	for path, text := range refs {
		if strings.HasPrefix(path, "references/") && !strings.HasSuffix(path, ".d.ts") && utf8.ValidString(text) {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return dropCopies(out, refs)
}

// dropCopies: a reference that is another's copy (the example's extension.schema.json is references/schema.json) is
// left out, the shallower path kept, so the context holds the text once.
func dropCopies(paths []string, refs map[string]string) []string {
	keep := map[string]string{}
	for _, p := range paths {
		if q, ok := keep[refs[p]]; !ok || strings.Count(p, "/") < strings.Count(q, "/") {
			keep[refs[p]] = p
		}
	}
	return slices.DeleteFunc(paths, func(p string) bool { return keep[refs[p]] != p })
}

func size(parts []part) int {
	n := 0
	for _, p := range parts {
		n += len(p.text())
	}
	return n
}

func lastRef(parts []part) int {
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i].ref {
			return i
		}
	}
	return -1
}

// webFacts: a question asked in the web UI: where its pages do what, and that a command runs from a client.
const webFacts = `the question was asked in this box's web UI (a browser, not an abox client)
the web UI's pages: Overview, Swarm, Runs, Statistics, Search and Logs watch the agents; Health (doctor, audit, backup,
retention), Configuration (repositories, limits, prompts, extensions, skills, the configuration file) and Settings
(models, providers, credentials) manage the box
name the web UI's page when one does what is asked; give a command as on a client: abox COMMAND (abox -b BOX COMMAND
for another box)
`

// clientFacts: the client's facts as its request says them (Check bounds them), or that the question was asked in the
// web UI (web, no client), or on the box itself.
func clientFacts(c *Client, web bool) string {
	if (c == nil || c.Box == "") && web {
		return webFacts
	}
	if c == nil || c.Box == "" {
		return "the question was asked on the box itself, with sudo abox ask\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "abox version: %s\n", or(c.Version, "unknown"))
	fmt.Fprintf(&b, "os and architecture: %s/%s\n", or(c.OS, "unknown"), or(c.Arch, "unknown"))
	fmt.Fprintf(&b, "the box asked: %s. Run abox -b %s COMMAND to run a command on it\n", c.Box, c.Box)
	if len(c.Boxes) > 0 {
		fmt.Fprintf(&b, "the boxes this client registered: %s\n", strings.Join(c.Boxes, ", "))
	}
	return b.String()
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
