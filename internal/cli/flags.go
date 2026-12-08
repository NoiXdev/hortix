package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

// usageError marks a mistake in how a command was invoked; it maps to exit
// code 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{msg: fmt.Sprintf(format, a...)} }

// stringList is a repeatable string flag; the environment supplies a
// comma-separated list.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// flagSet is a flag.FlagSet whose unset flags fall back to HORTIX_<NAME>.
type flagSet struct {
	*flag.FlagSet
	getenv func(string) string
	// flagOnly names flags that never fall back to the environment.
	flagOnly map[string]bool
}

func newFlagSet(name string, errOut io.Writer, getenv func(string) string) *flagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	return &flagSet{FlagSet: fs, getenv: getenv}
}

func envName(flagName string) string {
	return "HORTIX_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

func (f *flagSet) list(name, usage string) *stringList {
	l := &stringList{}
	f.Var(l, name, usage)
	return l
}

// noEnv marks flags that must be given explicitly on the command line.
func (f *flagSet) noEnv(names ...string) {
	f.flagOnly = map[string]bool{}
	for _, n := range names {
		f.flagOnly[n] = true
	}
}

// parseNoArgs is parse for commands without positional arguments.
func (f *flagSet) parseNoArgs(args []string) error {
	pos, err := f.parse(args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("unexpected argument %q", pos[0])
	}
	return nil
}

// parse parses args (flags may follow positional arguments), then applies
// the environment to every flag that was not given. It returns the
// positional arguments. flag.ErrHelp is returned unchanged.
func (f *flagSet) parse(args []string) ([]string, error) {
	var positional []string
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, &usageError{msg: err.Error()}
		}
		if f.NArg() == 0 {
			break
		}
		positional = append(positional, f.Arg(0))
		args = f.Args()[1:]
	}
	given := map[string]bool{}
	f.Visit(func(fl *flag.Flag) { given[fl.Name] = true })
	var err error
	f.VisitAll(func(fl *flag.Flag) {
		env := envName(fl.Name)
		v := f.getenv(env)
		if given[fl.Name] || v == "" || err != nil || f.flagOnly[fl.Name] {
			return
		}
		if l, ok := fl.Value.(*stringList); ok {
			for part := range strings.SplitSeq(v, ",") {
				if part = strings.TrimSpace(part); part != "" {
					_ = l.Set(part)
				}
			}
			return
		}
		if serr := f.Set(fl.Name, v); serr != nil {
			err = usagef("invalid value for %s (--%s): %q is not valid", env, fl.Name, v)
		}
	})
	return positional, err
}

// helpOrErr turns flag.ErrHelp (usage already printed) into success.
func helpOrErr(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}
