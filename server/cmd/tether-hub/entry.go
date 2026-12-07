package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kheesu/tether/server/hub"
)

// runEntry runs `tether-hub entry join`.
func runEntry(defaultData string, args []string) error {
	if len(args) == 0 || args[0] != "join" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fs := flag.NewFlagSet("entry join", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "the hub's state directory")
	origin := fs.String("origin", "", "the https origin nodes and clients reach this entry at")
	// The URL may come before the flags or after them.
	fs.Parse(args[1:])
	url := fs.Arg(0)
	fs.Parse(fs.Args()[min(1, fs.NArg()):])
	if url == "" || fs.NArg() != 0 {
		return errors.New("usage: tether-hub entry join URL [--data DIR] [--origin ORIGIN]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return hub.JoinEntry(ctx, *dataDir, url, *origin, os.Stdout)
}
