package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/hubserver"
)

// hubCommand is `hortix hub`: the API and the gateway agents connect to.
// SIGHUP reloads the config file.
func hubCommand(d Deps) Command {
	return Command{
		Summary: "run the hub (web API and agent gateway)",
		Run: func(ctx context.Context, args []string, _, errOut io.Writer) error {
			if len(args) != 0 {
				return usagef("usage: hortix hub")
			}
			f, err := loadProcessConfig(d)
			if err != nil {
				return err
			}
			if f.Hub.GRPCPublicAddr == "" {
				return errors.New("hub.grpc_public_addr is required (the address agents dial, e.g. hub.example.com:8443)")
			}
			sighup, stop := notifyReload()
			defer stop()
			return hubserver.Run(ctx, f, hubDeps(d, newLogger(errOut), sighup))
		},
	}
}

// loadProcessConfig loads the config file of a long-running mode, every
// problem on its own line.
func loadProcessConfig(d Deps) (config.File, error) {
	f, err := loadFileConfig(d)
	if err != nil {
		return config.File{}, fmt.Errorf("load config: %w", errors.Join(splitErrors(err)...))
	}
	return f, nil
}

func hubDeps(d Deps, log *slog.Logger, signals <-chan os.Signal) hubserver.Deps {
	return hubserver.Deps{
		Now: d.Now, Log: log, Version: buildinfo.Version,
		Getenv: d.Getenv, ReadFile: readConfigFile, Signals: signals,
	}
}

// notifyReload delivers SIGHUP until stop is called.
func notifyReload() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	return ch, func() { signal.Stop(ch) }
}

// newLogger is the log of the long-running modes: text lines on w.
func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, nil))
}
