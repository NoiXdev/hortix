// Package cli dispatches the hortix subcommands.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
)

// Command is one hortix subcommand.
type Command struct {
	// Summary is the one-line description shown in usage.
	Summary string
	// Hidden commands are runnable but omitted from usage.
	Hidden bool
	// Run executes the command; args excludes the command name.
	Run func(ctx context.Context, args []string, out, errOut io.Writer) error
}

// registry holds the commands known to one dispatcher.
type registry struct {
	mu       sync.RWMutex
	commands map[string]Command
}

func newRegistry() *registry {
	return &registry{commands: map[string]Command{}}
}

func (r *registry) register(name string, cmd Command) {
	if name == "" || cmd.Run == nil {
		panic("cli: command needs a name and a Run function")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.commands[name]; dup {
		panic(fmt.Sprintf("cli: command %q registered twice", name))
	}
	r.commands[name] = cmd
}

func (r *registry) run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		r.usage(stderr)
		return 2
	}
	r.mu.RLock()
	cmd, ok := r.commands[args[0]]
	r.mu.RUnlock()
	if !ok {
		_, _ = fmt.Fprintf(stderr, "hortix: unknown command %q\n\n", args[0])
		r.usage(stderr)
		return 2
	}
	if err := cmd.Run(ctx, args[1:], stdout, stderr); err != nil {
		_, _ = fmt.Fprintf(stderr, "hortix %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func (r *registry) usage(w io.Writer) {
	r.mu.RLock()
	names := make([]string, 0, len(r.commands))
	for name, cmd := range r.commands {
		if !cmd.Hidden {
			names = append(names, name)
		}
	}
	r.mu.RUnlock()
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("Usage: hortix <command> [arguments]\n\nCommands:\n")
	r.mu.RLock()
	for _, name := range names {
		_, _ = fmt.Fprintf(&b, "  %-12s %s\n", name, r.commands[name].Summary)
	}
	r.mu.RUnlock()
	_, _ = io.WriteString(w, b.String())
}

// defaultRegistry backs Run and Register. The built-in commands (version, helper) are
// registered by its constructor; later commands are added through Register
// during process startup, before Run is called (never from init).
var defaultRegistry = newDefaultRegistry()

func newDefaultRegistry() *registry {
	r := newRegistry()
	r.register("version", versionCommand())
	r.register("helper", helperCommand(os.Stdin))
	return r
}

// Register adds a subcommand to the dispatcher used by Run. It must be called
// before Run, during startup, and is not meant for use once commands are
// being dispatched. It panics on an
// empty name, a nil Run, or a duplicate name: those are programming errors.
func Register(name string, cmd Command) { defaultRegistry.register(name, cmd) }

// Run dispatches args[0] to its command and returns the process exit code:
// 0 on success, 1 when the command fails, 2 for unknown or missing commands.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return defaultRegistry.run(ctx, args, stdout, stderr)
}
