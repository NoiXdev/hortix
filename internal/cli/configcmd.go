package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/noixdev/hortix/internal/config"
)

// configCommand is `hortix config validate <file>`. It loads the file with
// the real file system and the injected environment, so it also proves that
// every ${VAR} and <field>_file secret resolves.
func configCommand(d Deps) Command {
	return Command{
		Summary: "work with the configuration file (config validate <file>)",
		Run: func(_ context.Context, args []string, out, errOut io.Writer) error {
			if len(args) == 0 || args[0] != "validate" {
				return usagef("usage: hortix config validate <file>")
			}
			if len(args) != 2 {
				return usagef("usage: hortix config validate <file>")
			}
			_, err := config.Load(args[1], true, d.Getenv, readConfigFile)
			if err == nil {
				_, err = fmt.Fprintln(out, "ok")
				return err
			}
			for _, e := range splitErrors(err) {
				_, _ = fmt.Fprintln(errOut, e)
			}
			return errors.New("configuration is invalid")
		},
	}
}

func readConfigFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // the user names the config and secret files
}

// splitErrors flattens an errors.Join tree into its leaves.
func splitErrors(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var all []error
		for _, e := range j.Unwrap() {
			all = append(all, splitErrors(e)...)
		}
		return all
	}
	return []error{err}
}
