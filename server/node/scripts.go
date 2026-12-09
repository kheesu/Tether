package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"

	"github.com/kheesu/tether/server/internal/l10n"
	wstarget "github.com/kheesu/tether/server/node/target"
)

type scriptManifest struct {
	Scripts []manifestScript `json:"scripts"`
}

type manifestScript struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Command    string   `json:"command"`
	Extensions []string `json:"extensions"`
	Icon       string   `json:"icon"`
}

var scriptIcons = map[string]nodev1.ScriptIcon{
	"":          nodev1.ScriptIcon_SCRIPT_ICON_UNSPECIFIED,
	"play":      nodev1.ScriptIcon_SCRIPT_ICON_UNSPECIFIED,
	"test":      nodev1.ScriptIcon_SCRIPT_ICON_TEST,
	"lint":      nodev1.ScriptIcon_SCRIPT_ICON_LINT,
	"build":     nodev1.ScriptIcon_SCRIPT_ICON_BUILD,
	"debug":     nodev1.ScriptIcon_SCRIPT_ICON_DEBUG,
	"configure": nodev1.ScriptIcon_SCRIPT_ICON_CONFIGURE,
}

// maxScriptManifest bounds a manifest read, which may come over ssh.
const maxScriptManifest = 1 << 20

// loadScriptManifest parses a workspace (.tether/scripts.json) or node
// (scripts.json) manifest file of fsys. A missing file means no scripts.
func loadScriptManifest(ctx context.Context, fsys wstarget.FS, path, prefix string, source nodev1.ScriptSource) ([]*nodev1.ProjectScript, error) {
	data, err := fsys.ReadFile(ctx, path, maxScriptManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	file := filepath.ToSlash(path)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s: couldn't read: %v"), file, err)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s: the content must be a JSON object"), file)
	}
	var m scriptManifest
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s: JSON error: %v"), file, err)
	}
	out := make([]*nodev1.ProjectScript, 0, len(m.Scripts))
	seen := make(map[string]bool, len(m.Scripts))
	for i, s := range m.Scripts {
		id := strings.TrimSpace(s.ID)
		label := fmt.Sprintf(l10n.T("item %d"), i+1)
		if id != "" {
			label = fmt.Sprintf(l10n.T("item %d (%s)"), i+1, id)
		}
		if id == "" {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: missing required field id"), file, label)
		}
		if seen[id] {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: duplicate id"), file, label)
		}
		seen[id] = true
		name := strings.TrimSpace(s.Name)
		if name == "" {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: missing required field name"), file, label)
		}
		cmd := strings.TrimSpace(s.Command)
		if cmd == "" {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: missing required field command"), file, label)
		}
		icon, ok := scriptIcons[strings.TrimSpace(s.Icon)]
		if !ok {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: unsupported icon %q"), file, label, s.Icon)
		}
		var exts []string
		for _, raw := range s.Extensions {
			ext := strings.TrimSpace(raw)
			if len(ext) < 2 || ext[0] != '.' {
				return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s %s: invalid extension %q (must start with .)"), file, label, raw)
			}
			exts = append(exts, ext)
		}
		out = append(out, &nodev1.ProjectScript{
			Id:         prefix + id,
			Name:       name,
			Command:    cmd,
			Icon:       icon,
			Extensions: exts,
			Source:     source,
		})
	}
	return out, nil
}
