// yaml2json prints Titus's rule files (pkg/rule/rules/*.yml) as one JSON array, the fields the generator reads
// (scripts/secret-rules.sh). It is its own module so that the YAML reader never joins the CLI's dependencies
// (cli/ALLOWED_DEPS).
//
//	go run . DIR > rules.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

type requirements struct {
	MinDigits        int      `yaml:"min_digits" json:"min_digits,omitempty"`
	MinUppercase     int      `yaml:"min_uppercase" json:"min_uppercase,omitempty"`
	MinLowercase     int      `yaml:"min_lowercase" json:"min_lowercase,omitempty"`
	MinSpecialChars  int      `yaml:"min_special_chars" json:"min_special_chars,omitempty"`
	SpecialChars     string   `yaml:"special_chars" json:"special_chars,omitempty"`
	IgnoreIfContains []string `yaml:"ignore_if_contains" json:"ignore_if_contains,omitempty"`
	Luhn             bool     `yaml:"luhn" json:"luhn,omitempty"`
}

type rule struct {
	File         string        `yaml:"-" json:"file"`
	Name         string        `yaml:"name" json:"name"`
	ID           string        `yaml:"id" json:"id"`
	Pattern      string        `yaml:"pattern" json:"pattern"`
	Examples     []string      `yaml:"examples" json:"examples"`
	Negatives    []string      `yaml:"negative_examples" json:"negatives"`
	Categories   []string      `yaml:"categories" json:"categories"`
	MinEntropy   float64       `yaml:"min_entropy" json:"min_entropy"`
	Requirements *requirements `yaml:"pattern_requirements" json:"requirements,omitempty"`
	SecretGroup  string        `yaml:"secret_group" json:"secret_group"`
	Noisy        bool          `yaml:"noisy" json:"noisy"`
	Visible      *bool         `yaml:"visible" json:"visible"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: yaml2json DIR")
		os.Exit(2)
	}
	files, err := filepath.Glob(filepath.Join(os.Args[1], "*.yml"))
	if err != nil || len(files) == 0 {
		fmt.Fprintln(os.Stderr, "yaml2json: no rule files in", os.Args[1])
		os.Exit(1)
	}
	sort.Strings(files)
	out := []rule{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, "yaml2json:", err)
			os.Exit(1)
		}
		var doc struct {
			Rules []rule `yaml:"rules"`
		}
		if err := yaml.Unmarshal(b, &doc); err != nil {
			fmt.Fprintf(os.Stderr, "yaml2json: %s: %v\n", f, err)
			os.Exit(1)
		}
		for _, r := range doc.Rules {
			r.File = filepath.Base(f)
			out = append(out, r)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, "yaml2json:", err)
		os.Exit(1)
	}
}
