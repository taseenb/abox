package box

import (
	"encoding/json"
	"regexp"
	"strings"
)

// The setup and test commands the `repos add` wizard proposes; nothing runs without the admin.

type RepoFiles struct {
	Names map[string]bool
	Text  map[string]string
}

var DetectFiles = []string{"package.json", "Makefile", "pyproject.toml"}

type Proposal struct {
	Stacks []string `json:"stacks"`
	Setup  []string `json:"setup"`
	Test   []string `json:"test"`
	Needs  []string `json:"needs"`
	// Pins says the repository pins its runtimes (mise.toml, .tool-versions, .nvmrc): the mise extension installs them.
	Pins bool `json:"pins"`
}

const npmNoTest = `echo "Error: no test specified" && exit 1`

var (
	makeTest     = regexp.MustCompile(`(?m)^test[ \t]*:`)
	pytestConfig = regexp.MustCompile(`(?m)^\[tool\.pytest|\bpytest\b`)
	pinFiles     = []string{"mise.toml", ".mise.toml", ".tool-versions", ".nvmrc", ".node-version", ".python-version"}
)

func DetectCommands(f RepoFiles) Proposal {
	p := Proposal{Stacks: []string{}, Setup: []string{}, Test: []string{}, Needs: []string{}}
	var tests []string
	add := func(stack, setup, test string, needs ...string) {
		p.Stacks = append(p.Stacks, stack)
		if setup != "" {
			p.Setup = append(p.Setup, setup)
		}
		if test != "" {
			tests = append(tests, test)
		}
		for _, n := range needs {
			if n != "" {
				p.Needs = append(p.Needs, n)
			}
		}
	}
	if f.Names["package.json"] {
		setup, test, need := nodeCommands(f)
		add("node", setup, test, need)
	}
	if f.Names["go.mod"] {
		add("go", "go mod download", "go test ./...", "go")
	}
	if f.Names["pyproject.toml"] {
		setup, test, need := pythonCommands(f)
		add("python", setup, test, need)
	}
	if f.Names["Cargo.toml"] {
		add("rust", "cargo fetch", "cargo test", "cargo")
	}
	switch {
	case f.Names["Makefile"] && makeTest.MatchString(f.Text["Makefile"]):
		p.Test = []string{"make test"}
	case len(tests) > 0:
		p.Test = []string{tests[0]}
	}
	for _, name := range pinFiles {
		p.Pins = p.Pins || f.Names[name]
	}
	return p
}

func nodeCommands(f RepoFiles) (setup, test, need string) {
	var pkg struct {
		PackageManager string            `json:"packageManager"`
		Scripts        map[string]string `json:"scripts"`
	}
	_ = json.Unmarshal([]byte(f.Text["package.json"]), &pkg)
	pm, version, _ := strings.Cut(pkg.PackageManager, "@")
	switch pm {
	case "npm", "pnpm", "yarn", "bun":
	default:
		pm, version = "", ""
		switch {
		case f.Names["pnpm-lock.yaml"]:
			pm = "pnpm"
		case f.Names["yarn.lock"]:
			pm = "yarn"
		case f.Names["bun.lock"] || f.Names["bun.lockb"]:
			pm = "bun"
		default:
			pm = "npm"
		}
	}
	locked := map[string]bool{
		"npm":  f.Names["package-lock.json"] || f.Names["npm-shrinkwrap.json"],
		"pnpm": f.Names["pnpm-lock.yaml"],
		"yarn": f.Names["yarn.lock"],
		"bun":  f.Names["bun.lock"] || f.Names["bun.lockb"],
	}[pm]
	switch {
	case pm == "npm" && locked:
		setup = "npm ci"
	case pm == "npm":
		setup = "npm install"
	case pm == "yarn" && locked && !strings.HasPrefix(version, "1.") && version != "":
		setup = "yarn install --immutable"
	case locked:
		setup = pm + " install --frozen-lockfile"
	default:
		setup = pm + " install"
	}
	if script := strings.TrimSpace(pkg.Scripts["test"]); script != "" && script != npmNoTest {
		test = pm + " test"
	}
	if pm != "npm" {
		need = pm
	}
	return setup, test, need
}

// pythonCommands: uv or poetry by their lockfile, else a venv of the repository's own (system pip refuses, PEP 668).
func pythonCommands(f RepoFiles) (setup, test, need string) {
	pytest := f.Names["pytest.ini"] || f.Names["conftest.py"] || pytestConfig.MatchString(f.Text["pyproject.toml"])
	switch {
	case f.Names["uv.lock"]:
		setup, need = "uv sync", "uv"
		if pytest {
			test = "uv run pytest"
		}
	case f.Names["poetry.lock"]:
		setup, need = "poetry install", "poetry"
		if pytest {
			test = "poetry run pytest"
		}
	default:
		setup = "python3 -m venv .venv && .venv/bin/pip install -e ."
		if pytest {
			test = ".venv/bin/python -m pytest"
		}
	}
	return setup, test, need
}
