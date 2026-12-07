package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/1molchuan/trizano/server/hub/sshx"
	"github.com/1molchuan/trizano/server/node/target"
	"github.com/1molchuan/trizano/server/node/target/tools"
)

// runMCPTarget serves an agent's file and shell tools over MCP on stdio,
// carried out on a target: trizano-h3 mcp-target --target ssh:<host> --root <dir>.
func runMCPTarget(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("mcp-target", flag.ExitOnError)
	id := flags.String("target", "local", `where the tools work: "local" or "ssh:<host>"`)
	root := flags.String("root", "", "the workspace directory on the target")
	sshConfig := flags.String("ssh-config", "", "ssh config file in place of ~/.ssh/config")
	controlDir := flags.String("control-dir", "", "directory of ssh master connection sockets")
	flags.Parse(args)
	if *root == "" {
		return fmt.Errorf("mcp-target: --root is required")
	}
	if *controlDir == "" {
		*controlDir = os.TempDir()
	}
	t, err := target.Open(*id, &sshx.Client{ConfigFile: *sshConfig, ControlDir: *controlDir})
	if err != nil {
		return err
	}
	defer t.Close()
	return tools.New(t, *root).Serve(ctx, os.Stdin, os.Stdout)
}
