package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/noixdev/hortix/internal/extract"
)

const helperUsage = "usage: hortix helper extract --dest <dir|file> [--clean] [--keep <glob> (repeatable)]"

// helperCommand returns the hidden "helper" command run inside restore helper
// containers. stdin supplies the tar stream for "helper extract".
func helperCommand(stdin io.Reader) Command {
	return Command{
		Summary: "restore helper (internal)",
		Hidden:  true,
		Run: func(_ context.Context, args []string, _, errOut io.Writer) error {
			if len(args) == 0 {
				return errors.New(helperUsage)
			}
			switch args[0] {
			case "extract":
				return helperExtract(args[1:], stdin, errOut)
			default:
				return fmt.Errorf("unknown helper subcommand %q\n%s", args[0], helperUsage)
			}
		},
	}
}

func helperExtract(args []string, stdin io.Reader, errOut io.Writer) error {
	fs := flag.NewFlagSet("helper extract", flag.ContinueOnError)
	fs.SetOutput(errOut)
	dest := fs.String("dest", "", "directory (or single file) to extract into (must exist)")
	clean := fs.Bool("clean", false, "remove everything inside --dest before extracting")
	var keep stringList
	fs.Var(&keep, "keep", "exclude pattern of paths below --dest to leave alone (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dest == "" {
		return fmt.Errorf("missing --dest\n%s", helperUsage)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q\n%s", fs.Arg(0), helperUsage)
	}
	return extract.Into(*dest, stdin, extract.Options{Clean: *clean, Keep: keep})
}
