package main

import (
	"errors"
	"flag"
	"fmt"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"os"

	"github.com/1molchuan/trizano/server/hub"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// runRoster runs `trizano-carbon roster reset`.
func runRoster(defaultData string, args []string) error {
	if len(args) == 0 || args[0] != "reset" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fs := flag.NewFlagSet("roster reset", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "the hub's state directory")
	var drop []string
	fs.Func("drop", "a member to leave out, as devices/ID, nodes/ID or entries/ID; repeatable",
		func(s string) error { drop = append(drop, s); return nil })
	origin := fs.String("origin", "", "this entry's new address, like https://code.example.com, for a hub that moved")
	fs.Parse(args[1:])
	if fs.NArg() != 0 {
		return errors.New("usage: trizano-carbon roster reset [--data DIR] [--origin URL] [--drop devices/ID|nodes/ID|entries/ID ...]")
	}
	if *origin != "" {
		norm, err := nodeauth.NormalizeOrigin(*origin, false)
		if err != nil {
			return err
		}
		*origin = norm
	}
	r, err := hub.ResetRoster(*dataDir, drop, *origin)
	if err != nil {
		return err
	}
	fmt.Printf(l10n.T("Started roster epoch %d; the hub pushes it to the nodes the next time it starts\n"), r.Epoch)
	return nil
}
