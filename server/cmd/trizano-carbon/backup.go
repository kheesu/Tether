package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"golang.org/x/term"

	"github.com/1molchuan/trizano/server/hub"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const backupPassphraseEnv = "TRIZANO_BACKUP_PASSPHRASE"

func runBackup(defaultData string, args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "the hub's state directory")
	outFile := fs.String("out", "", "output backup archive file")
	fs.Parse(args)
	if *outFile == "" || fs.NArg() != 0 {
		return errors.New("usage: trizano-carbon backup [--data DIR] --out FILE")
	}
	pass, err := readPassphrase(true)
	if err != nil {
		return err
	}
	if err := hub.Backup(*dataDir, *outFile, pass); err != nil {
		return err
	}
	fmt.Printf(l10n.T("Backup written to %s\n"), *outFile)
	return nil
}

func runRestore(defaultData string, args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "the hub's state directory")
	inFile := fs.String("in", "", "input backup archive file")
	force := fs.Bool("force", false, "move existing non-empty data directory aside before restoring")
	fs.Parse(args)
	if *inFile == "" || fs.NArg() != 0 {
		return errors.New("usage: trizano-carbon restore [--data DIR] --in FILE [--force]")
	}
	pass, err := readPassphrase(false)
	if err != nil {
		return err
	}
	if err := hub.Restore(*dataDir, *inFile, pass, *force); err != nil {
		return err
	}
	fmt.Printf(l10n.T("Restored to %s\n"), *dataDir)
	return nil
}

func readPassphrase(confirm bool) (string, error) {
	if p := os.Getenv(backupPassphraseEnv); p != "" {
		return p, nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", fmt.Errorf(l10n.T("When not interactive, give the backup passphrase in the environment variable %s"), backupPassphraseEnv)
	}
	fmt.Fprint(os.Stderr, l10n.T("Backup passphrase: "))
	p1, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if len(p1) == 0 {
		return "", errors.New(l10n.T("The backup passphrase can't be empty"))
	}
	if !confirm {
		return string(p1), nil
	}
	fmt.Fprint(os.Stderr, l10n.T("Backup passphrase again: "))
	p2, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", errors.New(l10n.T("The passphrases don't match"))
	}
	return string(p1), nil
}
