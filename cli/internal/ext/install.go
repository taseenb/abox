package ext

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

// InstallFile, beside the release's extensions' folders: the installer's choices. The loader reads folders only, so it
// never sees it; outside extensions have no say.
const InstallFile = "install.json"

// Install: the question an interactive install without --ext asks, or Default: every install adds it and prints its
// risk. One of the two.
type Install struct {
	Ask     string `json:"ask,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// Installs: the installer's choices by id, and under "harness" the choosable harnesses and default.
type Installs struct {
	Exts    map[string]Install
	Harness HarnessChoice
}

// HarnessChoice: install.json's "harness": the choosable harnesses, the one an install that asks nothing and names none
// adds (Default), and a line on each for the install's question (About: what it runs, how it signs in).
type HarnessChoice struct {
	Choices []string          `json:"choices"`
	Default string            `json:"default"`
	About   map[string]string `json:"about,omitempty"`
}

const HarnessKey = "harness"

// HarnessNone: --harness none: no harness (the doctor fails, agentd waits).
const HarnessNone = "none"

// HarnessContract: the contract a harness provides.
const HarnessContract = "agent-harness@1"

const AskMax = 160

// ReadInstalls reads dir's InstallFile (none: no choices) and checks it against cat: known ids, ask or default,
// one-line questions of at most AskMax.
func ReadInstalls(r Reader, dir string, cat Catalog) (Installs, []string) {
	file := filepath.Join(dir, InstallFile)
	data, err := r.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return Installs{Exts: map[string]Install{}}, nil
	}
	if err != nil {
		return Installs{}, []string{err.Error()}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return Installs{}, []string{fmt.Sprintf("%s: %s", file, strings.TrimPrefix(err.Error(), "json: "))}
	}
	var out Installs
	var problems []string
	if h, ok := top[HarnessKey]; ok {
		delete(top, HarnessKey)
		if err := jsonx.Strict(h, &out.Harness); err != nil {
			problems = append(problems, fmt.Sprintf("%s: harness: %s", file, strings.TrimPrefix(err.Error(), "json: ")))
		}
		problems = append(problems, out.Harness.check(file, cat)...)
		if data, err = json.Marshal(top); err != nil {
			return Installs{}, []string{err.Error()}
		}
	}
	var in map[string]Install
	if p := decodeProblems(data, file, reflect.TypeOf(in)); p != nil {
		return Installs{}, append(problems, p...)
	}
	if err := jsonx.Strict(data, &in); err != nil {
		return Installs{}, append(problems, fmt.Sprintf("%s: %s", file, strings.TrimPrefix(err.Error(), "json: ")))
	}
	for _, id := range sortedKeys(in) {
		say := func(format string, args ...any) {
			problems = append(problems, fmt.Sprintf("%s: %s: ", file, id)+fmt.Sprintf(format, args...))
		}
		if m := cat[id]; m == nil || m.Origin != OriginAbox {
			say("not one of the release's extensions")
		}
		switch e := in[id]; {
		case e.Default && e.Ask != "":
			say("ask or default, not both (a default extension is added without a question)")
		case e.Default:
		case strings.TrimSpace(e.Ask) == "":
			say("ask is empty")
		case strings.IndexFunc(e.Ask, isControl) >= 0:
			say("ask is not one line of text (it holds a control character)")
		case len([]rune(e.Ask)) > AskMax:
			say("ask has %d characters (%d at most)", len([]rune(e.Ask)), AskMax)
		}
	}
	out.Exts = in
	if out.Exts == nil {
		out.Exts = map[string]Install{}
	}
	return out, problems
}

func (h HarnessChoice) check(file string, cat Catalog) []string {
	var problems []string
	for _, id := range h.Choices {
		m := cat[id]
		if m == nil || m.Origin != OriginAbox {
			problems = append(problems, fmt.Sprintf("%s: harness.choices: %s is not one of the release's extensions", file, id))
			continue
		}
		if _, ok := m.Provides[HarnessContract]; !ok {
			problems = append(problems, fmt.Sprintf("%s: harness.choices: %s provides no %s", file, id, HarnessContract))
		}
	}
	if h.Default != "" && !slices.Contains(h.Choices, h.Default) {
		problems = append(problems, fmt.Sprintf("%s: harness.default %s is not one of harness.choices", file, h.Default))
	}
	for _, id := range sortedKeys(h.About) {
		switch line := h.About[id]; {
		case !slices.Contains(h.Choices, id):
			problems = append(problems, fmt.Sprintf("%s: harness.about.%s: not one of harness.choices", file, id))
		case strings.TrimSpace(line) == "":
			problems = append(problems, fmt.Sprintf("%s: harness.about.%s is empty", file, id))
		case strings.IndexFunc(line, isControl) >= 0:
			problems = append(problems, fmt.Sprintf("%s: harness.about.%s is not one line of text (it holds a control character)", file, id))
		case len([]rune(line)) > AskMax:
			problems = append(problems, fmt.Sprintf("%s: harness.about.%s has %d characters (%d at most)", file, id, len([]rune(line)), AskMax))
		}
	}
	return problems
}

// Harnesses: the choosable harnesses; DefaultHarness: the one added without --harness ("" none).
func (in Installs) Harnesses() []string    { return in.Harness.Choices }
func (in Installs) DefaultHarness() string { return in.Harness.Default }

func (in Installs) Question(id string) string { return in.Exts[id].Ask }

// HarnessAbout: the install question's line on the harness id ("" none).
func (in Installs) HarnessAbout(id string) string { return in.Harness.About[id] }

func (in Installs) Default(id string) bool { return in.Exts[id].Default }
