package cli

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var wordPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type Registry struct {
	cmds  []*Command
	index map[string]*Command
	help  HelpLayout
}

func NewRegistry() *Registry {
	return &Registry{index: map[string]*Command{}, help: aboxHelp.clone()}
}

// Add panics on a command that breaks the rules: lower-case words; "help" is built in; visible commands have a summary;
// OnBox ones declare a remote form; OnClient ones have none and need neither root nor an installed box; an example is
// one `abox …` line that fits help's width.
func (r *Registry) Add(cmds ...*Command) {
	for _, c := range cmds {
		if err := validate(c); err != nil {
			panic(fmt.Sprintf("cli: invalid command %q: %v", c.Name(), err))
		}
		key := c.Name()
		if _, dup := r.index[key]; dup {
			panic(fmt.Sprintf("cli: command %q registered twice", key))
		}
		r.index[key] = c
		r.cmds = append(r.cmds, c)
	}
}

func validate(c *Command) error {
	if len(c.Path) == 0 {
		return fmt.Errorf("no path")
	}
	for _, word := range c.Path {
		if !wordPattern.MatchString(word) {
			return fmt.Errorf("%q is not a lower-case word", word)
		}
	}
	if c.Path[0] == "help" {
		return fmt.Errorf("help is built in")
	}
	if c.Summary == "" && !c.Hidden {
		return fmt.Errorf("a visible command needs a summary")
	}
	if c.bind == nil {
		return fmt.Errorf("not built with Define or Simple")
	}
	if c.Remote == RemoteDecode && c.Decode == nil {
		return fmt.Errorf("RemoteDecode needs a Decode function (cli.DecodeAs)")
	}
	if c.Remote == RemoteLocal && c.Where != OnBox && c.Where != Both {
		return fmt.Errorf("RemoteLocal is for a command that takes a box (Where OnBox or Both)")
	}
	if c.Where == Both && (c.Remote != RemoteLocal || !c.BoxOptional) {
		return fmt.Errorf("a Both command runs its own code here, then for the box: RemoteLocal and BoxOptional")
	}
	if (c.BoxForm || c.BoxOptional) && c.Remote != RemoteLocal {
		return fmt.Errorf("BoxForm and BoxOptional are for a RemoteLocal command")
	}
	for _, ex := range c.Examples {
		// ./uninstall.sh runs the release tree's own abox: the only way to a command the uninstall left no abox for
		if !strings.HasPrefix(ex, "abox ") && !strings.HasPrefix(ex, "sudo abox ") && !strings.HasPrefix(ex, "sudo ./uninstall.sh ") || strings.Contains(ex, "\n") ||
			len(helpIndent)+utf8.RuneCountInString(ex) > helpWidth {
			return fmt.Errorf("the example %q is not one abox line of at most %d columns", ex, helpWidth-len(helpIndent))
		}
	}
	if c.MinArgs != 0 && !hasTopLevelBar(c.Args) {
		return fmt.Errorf("MinArgs is for Args with alternatives (a | outside brackets); the others count theirs from Args")
	}
	if c.RawArgs && c.Remote != RemotePassthrough && c.Remote != RemoteInteractive {
		return fmt.Errorf("RawArgs is for verbs the client only forwards (RemotePassthrough or RemoteInteractive)")
	}
	switch c.Where {
	case OnBox:
		if c.Remote == RemoteNone {
			return fmt.Errorf("an OnBox command must declare how the client runs it remotely")
		}
	case OnClient:
		if c.Remote != RemoteNone {
			return fmt.Errorf("an OnClient command has no remote form")
		}
		if c.Needs&(NeedRoot|NeedInstalled) != 0 {
			return fmt.Errorf("an OnClient command cannot need root or an installed box")
		}
	}
	return nil
}

func (r *Registry) All() []*Command {
	return append([]*Command(nil), r.cmds...)
}

func (r *Registry) lookup(words []string) (*Command, int) {
	for n := len(words); n >= 1; n-- {
		if c, ok := r.index[strings.Join(words[:n], " ")]; ok {
			return c, n
		}
	}
	return nil, 0
}

func (r *Registry) children(words []string) []*Command {
	prefix := strings.Join(words, " ") + " "
	var kids []*Command
	for _, c := range r.cmds {
		if strings.HasPrefix(c.Name()+" ", prefix) && c.Name()+" " != prefix {
			kids = append(kids, c)
		}
	}
	return kids
}

// HasWord: a box may not be named like a command (confusing in `abox -b NAME VERB`).
func (r *Registry) HasWord(word string) bool {
	for _, c := range r.cmds {
		if c.Path[0] == word {
			return true
		}
	}
	return word == "help"
}
