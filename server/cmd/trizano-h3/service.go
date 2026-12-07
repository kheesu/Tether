package main

import (
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"

	"github.com/1molchuan/trizano/server/internal/service"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const serviceUsage = `usage:
  trizano-h3 service install [--root DIR]
  trizano-h3 service uninstall
  trizano-h3 service status
`

func runService(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, serviceUsage)
		os.Exit(2)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ExitOnError)
		fs.Usage = func() { fmt.Fprint(os.Stderr, serviceUsage) }
		root := fs.String("root", "", "state directory (default ~/.trizano/node)")
		fs.Parse(rest)
		if fs.NArg() != 0 {
			fmt.Fprint(os.Stderr, serviceUsage)
			os.Exit(2)
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		unitArgs := []string{"serve"}
		if *root != "" {
			absRoot, err := filepath.Abs(*root)
			if err != nil {
				return err
			}
			unitArgs = append(unitArgs, "--root", absRoot)
		}
		if err := service.Install(service.Unit{
			Name: "trizano-h3",
			Exe:  exe,
			Args: unitArgs,
		}); err != nil {
			return err
		}
		st, err := service.Query("trizano-h3")
		if err != nil {
			return err
		}
		fmt.Printf(l10n.T("Installed and started the background service trizano-h3 (%s)\n"), st.Path)
		if !st.Linger {
			printLingerHint()
		}
		return nil
	case "uninstall":
		if len(rest) != 0 {
			fmt.Fprint(os.Stderr, serviceUsage)
			os.Exit(2)
		}
		if err := service.Uninstall("trizano-h3"); err != nil {
			return err
		}
		fmt.Println(l10n.T("Uninstalled the background service trizano-h3"))
		return nil
	case "status":
		if len(rest) != 0 {
			fmt.Fprint(os.Stderr, serviceUsage)
			os.Exit(2)
		}
		st, err := service.Query("trizano-h3")
		if err != nil {
			return err
		}
		printServiceStatus("trizano-h3", st)
		return nil
	default:
		fmt.Fprint(os.Stderr, serviceUsage)
		os.Exit(2)
		return nil
	}
}

func runLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	lines := fs.Int("n", 50, "number of log lines to display")
	follow := fs.Bool("f", false, "follow log output")
	fs.Parse(args)
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: trizano-h3 logs [-n N] [-f]")
		os.Exit(2)
	}
	return service.Logs("trizano-h3", *lines, *follow)
}

func printServiceStatus(name string, st service.Status) {
	if !st.Installed {
		fmt.Printf(l10n.T("%s: not installed (%s)\n"), name, st.Path)
		return
	}
	state := l10n.T("not running")
	if st.Running {
		state = l10n.T("running")
	}
	fmt.Printf(l10n.T("%s: %s (%s)\n"), name, state, st.Path)
	if !st.Linger {
		printLingerHint()
	}
}

func printLingerHint() {
	who := "$USER"
	if u, err := user.Current(); err == nil && u.Username != "" {
		who = u.Username
	}
	fmt.Printf(l10n.T("Note: loginctl linger is off, so the service may stop after you log out; run: sudo loginctl enable-linger %s\n"), who)
}
