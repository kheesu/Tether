package terminal

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// ShellKind chooses how script path variables are quoted before typing them
// into the terminal's login shell.
type ShellKind int

const (
	ShellPOSIX ShellKind = iota
	ShellPowerShell
)

var fileScriptVars = []string{
	"${file}",
	"${relativeFile}",
	"${fileDirname}",
	"${fileBasenameNoExtension}",
	"${lineNumber}",
}

func shellKind(exe string) ShellKind {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(exe), ".exe"))
	if base == "pwsh" || base == "powershell" {
		return ShellPowerShell
	}
	return ShellPOSIX
}

func quoteForShell(s string, shell ShellKind) string {
	if shell == ShellPowerShell {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return shellQuoteSingle(s)
}

// ExpandScriptCommand replaces workspace and file variables in command, quoting
// path values for shell. relFile is slash-separated and already validated to
// stay inside workspaceDir; empty when no file was supplied.
func ExpandScriptCommand(command, workspaceDir, relFile string, line int32, shell ShellKind) (string, error) {
	if relFile == "" {
		for _, v := range fileScriptVars {
			if strings.Contains(command, v) {
				return "", connect.Errorf(connect.CodeInvalidArgument, l10n.T("The script uses the file variable %s, so a file must be given"), v)
			}
		}
	}
	wsDir := filepath.ToSlash(workspaceDir)
	if wsDir != "/" {
		wsDir = strings.TrimRight(wsDir, "/")
	}
	pairs := []string{
		"${workspaceFolder}", quoteForShell(wsDir, shell),
	}
	if relFile != "" {
		absFile := path.Join(wsDir, relFile)
		fileDir := path.Dir(absFile)
		base := path.Base(relFile)
		ext := path.Ext(base)
		baseNoExt := base
		if ext != "" && ext != base {
			baseNoExt = strings.TrimSuffix(base, ext)
		}
		lineStr := strconv.Itoa(max(int(line), 1))
		pairs = append(pairs,
			"${file}", quoteForShell(absFile, shell),
			"${relativeFile}", quoteForShell(relFile, shell),
			"${fileDirname}", quoteForShell(fileDir, shell),
			"${fileBasenameNoExtension}", quoteForShell(baseNoExt, shell),
			"${lineNumber}", lineStr,
		)
	}
	return strings.NewReplacer(pairs...).Replace(command), nil
}
