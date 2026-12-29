package flow

import (
	"flag"
	"strings"
)

// Word is one word of a command line as ParseArgs reads it: a position, or an option with its value.
type Word struct {
	Args     []string // as written: an option's value may be the next argument
	Position bool
	End      bool       // "--": every word after it is a position
	Name     string     // the option's, as the rest
	Flag     *flag.Flag // nil when the command has none of that name
	Value    string
	HasValue bool
}

// Verbose: -v or --verbose, the global option, which may come among the command's own, unless the command has its own of
// that name.
func (w Word) Verbose() bool {
	return !w.Position && w.Flag == nil && !w.HasValue && (w.Name == "v" || w.Name == "verbose")
}

// Boolean: an option that takes no value from the next argument.
func (w Word) Boolean() bool {
	b, ok := w.Flag.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// Words reads args with fs's options: options and positions mix, a lone "-" is a position, "--" ends the options, and an
// option with a value takes the next argument whatever it is (`--source -`).
func Words(fs *flag.FlagSet, args []string) []Word {
	var words []Word
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			words = append(words, Word{Args: args[i : i+1], End: true})
			for i++; i < len(args); i++ {
				words = append(words, Word{Args: args[i : i+1], Position: true})
			}
			break
		}
		w := Word{Args: args[i : i+1], Position: arg == "-" || !strings.HasPrefix(arg, "-")}
		if !w.Position {
			w.Name, w.Value, w.HasValue = strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
			w.Flag = fs.Lookup(w.Name)
			if w.Flag != nil && !w.HasValue && !w.Boolean() && i+1 < len(args) {
				w.Args, w.Value, w.HasValue = args[i:i+2], args[i+1], true
				i++
			}
		}
		words = append(words, w)
	}
	return words
}

// ParseArgs is the CLI's parser (cli runs every command's words through it; a proposal of abox ask is read by it too):
// it sets fs's options from args and gives the positions. The standard parser stops at the first position.
func ParseArgs(fs *flag.FlagSet, args []string) (positional []string, verbose bool, err error) {
	for _, w := range Words(fs, args) {
		switch {
		case w.End:
			continue
		case w.Position:
			positional = append(positional, w.Args[0])
			continue
		case w.Name == "h" || w.Name == "help":
			return nil, false, flag.ErrHelp
		case w.Verbose():
			verbose = true
			continue
		case w.Flag == nil:
			return nil, false, Usagef("unknown option: %s", w.Args[0])
		case !w.HasValue && !w.Boolean():
			return nil, false, Usagef("option %s needs a value", optionName(w.Name))
		case !w.HasValue:
			w.Value = "true"
		}
		if err := w.Flag.Value.Set(w.Value); err != nil {
			return nil, false, Usagef("bad value %q for %s: %v", w.Value, optionName(w.Name), err)
		}
	}
	return positional, verbose, nil
}

func optionName(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}
