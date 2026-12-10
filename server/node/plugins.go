package node

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

type pluginManifest struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"` // fallback when id is omitted
	Title       string                 `json:"title"`
	Version     string                 `json:"version"`
	Description string                 `json:"description"`
	MCP         *pluginMCPManifest     `json:"mcp"`
	Service     *pluginServiceManifest `json:"service"`
	// Node API procedures the service may call: "Service" or "Service/Method".
	Permissions []string                `json:"permissions"`
	Skill       string                  `json:"skill"`
	Settings    []pluginSettingManifest `json:"settings"`
}

// pluginServiceManifest is a process the node keeps running while the
// plugin is enabled. Its settings reach it in their env variables.
type pluginServiceManifest struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

type pluginMCPManifest struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

type pluginSettingManifest struct {
	Key         string                 `json:"key"`
	Env         string                 `json:"env"`
	Label       string                 `json:"label"`
	Description string                 `json:"description"`
	Type        string                 `json:"type"`
	Required    bool                   `json:"required"`
	Default     string                 `json:"default"`
	Placeholder string                 `json:"placeholder"`
	Options     []pluginOptionManifest `json:"options"`
}

type pluginOptionManifest struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type loadedPlugin struct {
	ID             string
	Dir            string
	Manifest       pluginManifest
	Proto          *nodev1.Plugin
	MCPCommand     string
	ServiceCommand string
	SkillContent   string
}

// pluginDirs returns the directories scanned for <dir>/*/plugin.json:
// <node-root>/plugins first, then any extra directories in TETHER_PLUGIN_DIRS.
func (n *Node) pluginDirs() []string {
	dirs := []string{n.layout.Plugins()}
	if extra := os.Getenv("TETHER_PLUGIN_DIRS"); extra != "" {
		for _, d := range filepath.SplitList(extra) {
			if d = strings.TrimSpace(d); d != "" {
				dirs = append(dirs, d)
			}
		}
	}
	return dirs
}

// ListPlugins rescans installed plugins on disk and returns their descriptors.
func (n *Node) ListPlugins() *nodev1.ListPluginsResponse {
	loaded := loadPlugins(n.pluginDirs())
	out := make([]*nodev1.Plugin, 0, len(loaded))
	for _, p := range loaded {
		if p.Proto.HasService {
			p.Proto.ServiceState, p.Proto.ServiceError = n.plugins.status(p.ID)
		}
		out = append(out, p.Proto)
	}
	return &nodev1.ListPluginsResponse{
		Plugins:    out,
		PluginsDir: filepath.ToSlash(n.layout.Plugins()),
	}
}

// applyPluginsLocked resolves active plugin MCP servers (merging hub fleet
// defaults with per-node overrides) and syncs plugin skills into standard
// agent skill directories. Caller holds n.settings.mu or is in open().
func (n *Node) applyPluginsLocked(ns *nodev1.NodeSettings, fleet *nodev1.FleetConfig) {
	loaded := loadPlugins(n.pluginDirs())
	n.sessions.SetExtraMCPServers(resolvePluginMCPServers(loaded, ns, fleet))
	n.plugins.set(resolvePluginServices(loaded, ns, fleet))
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		syncPluginSkills(home, loaded, ns, fleet)
	}
}

func loadPlugins(dirs []string) []loadedPlugin {
	seen := make(map[string]bool)
	var out []loadedPlugin
	for _, root := range dirs {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			pdir := filepath.Join(root, ent.Name())
			if !ent.IsDir() {
				// Follow symlinks to plugin directories.
				info, serr := os.Stat(pdir)
				if serr != nil || !info.IsDir() {
					continue
				}
			}
			manifestPath := filepath.Join(pdir, "plugin.json")
			raw, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}
			p := parsePlugin(pdir, ent.Name(), raw)
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b loadedPlugin) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func parsePlugin(dir, fallbackID string, raw []byte) loadedPlugin {
	var m pluginManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		id := fallbackID
		return loadedPlugin{
			ID:  id,
			Dir: dir,
			Proto: &nodev1.Plugin{
				Id:    id,
				Title: id,
				Dir:   filepath.ToSlash(dir),
				Error: fmt.Sprintf("invalid plugin.json: %v", err),
			},
		}
	}
	id := strings.TrimSpace(m.ID)
	if id == "" {
		id = strings.TrimSpace(m.Name)
	}
	if id == "" {
		id = fallbackID
	}
	title := strings.TrimSpace(m.Title)
	if title == "" {
		title = id
	}

	p := loadedPlugin{
		ID:       id,
		Dir:      dir,
		Manifest: m,
		Proto: &nodev1.Plugin{
			Id:          id,
			Title:       title,
			Version:     m.Version,
			Description: m.Description,
			Dir:         filepath.ToSlash(dir),
		},
	}

	var errs []string
	if m.MCP != nil && strings.TrimSpace(m.MCP.Command) != "" {
		p.Proto.HasMcp = true
		cmdPath, err := resolvePluginCommand(dir, m.MCP.Command)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			p.MCPCommand = cmdPath
		}
	}
	if m.Service != nil && strings.TrimSpace(m.Service.Command) != "" {
		p.Proto.HasService = true
		p.Proto.Permissions = slices.Clone(m.Permissions)
		cmdPath, err := resolvePluginCommand(dir, m.Service.Command)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			p.ServiceCommand = cmdPath
		}
		for _, perm := range m.Permissions {
			if !validPluginPermission(perm) {
				errs = append(errs, fmt.Sprintf("permission %q: want \"Service\" or \"Service/Method\" of tether.node.v1", perm))
			}
		}
	}
	if s := strings.TrimSpace(m.Skill); s != "" {
		skillPath := s
		if !filepath.IsAbs(skillPath) {
			skillPath = filepath.Join(dir, skillPath)
		}
		data, err := os.ReadFile(skillPath)
		if err != nil {
			errs = append(errs, fmt.Sprintf("skill %q: %v", s, err))
		} else {
			p.Proto.HasSkill = true
			p.SkillContent = string(data)
		}
	}
	for _, f := range m.Settings {
		if strings.TrimSpace(f.Key) == "" {
			continue
		}
		typ := strings.TrimSpace(f.Type)
		if typ == "" {
			typ = "string"
		}
		label := strings.TrimSpace(f.Label)
		if label == "" {
			label = f.Key
		}
		pf := &nodev1.PluginSettingField{
			Key:          f.Key,
			Label:        label,
			Description:  f.Description,
			Type:         typ,
			Required:     f.Required,
			DefaultValue: f.Default,
			Placeholder:  f.Placeholder,
		}
		for _, opt := range f.Options {
			ol := opt.Label
			if ol == "" {
				ol = opt.Value
			}
			pf.Options = append(pf.Options, &nodev1.PluginSettingOption{
				Value: opt.Value,
				Label: ol,
			})
		}
		p.Proto.Settings = append(p.Proto.Settings, pf)
	}
	if len(errs) > 0 {
		p.Proto.Error = strings.Join(errs, "; ")
	}
	return p
}

func resolvePluginCommand(dir, cmd string) (string, error) {
	cmd = strings.TrimSpace(cmd)
	if strings.ContainsAny(cmd, `/\`) || strings.HasPrefix(cmd, ".") {
		abs := cmd
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(dir, cmd)
		}
		if _, err := os.Stat(abs); err == nil {
			return abs, nil
		}
		if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(abs), ".exe") {
			if _, err := os.Stat(abs + ".exe"); err == nil {
				return abs + ".exe", nil
			}
		}
		return "", fmt.Errorf("executable not found: %s", filepath.ToSlash(abs))
	}
	found, err := exec.LookPath(cmd)
	if err != nil {
		return "", fmt.Errorf("executable %q not found on PATH", cmd)
	}
	return found, nil
}

func effectivePluginSettings(id string, ns *nodev1.NodeSettings, fleet *nodev1.FleetConfig) (enabled bool, values map[string]string) {
	var fleetDef, nodeOwn *nodev1.PluginSettings
	if fleet != nil {
		fleetDef = fleet.PluginDefaults[id]
	}
	if ns != nil {
		nodeOwn = ns.Plugins[id]
	}
	if nodeOwn != nil {
		enabled = nodeOwn.Enabled
	} else if fleetDef != nil {
		enabled = fleetDef.Enabled
	}
	values = make(map[string]string)
	if fleetDef != nil {
		for k, v := range fleetDef.Values {
			if strings.TrimSpace(v) != "" {
				values[k] = v
			}
		}
	}
	if nodeOwn != nil {
		for k, v := range nodeOwn.Values {
			if strings.TrimSpace(v) != "" {
				values[k] = v
			}
		}
	}
	return enabled, values
}

func resolvePluginMCPServers(plugins []loadedPlugin, ns *nodev1.NodeSettings, fleet *nodev1.FleetConfig) []driver.MCPServer {
	if len(plugins) == 0 {
		return nil
	}
	var out []driver.MCPServer
	for _, p := range plugins {
		enabled, vals := effectivePluginSettings(p.ID, ns, fleet)
		if !enabled || !p.Proto.HasMcp || p.MCPCommand == "" || p.Proto.Error != "" {
			continue
		}
		env, ok := pluginSettingsEnv(p.Manifest.Settings, p.Manifest.MCP.Env, vals)
		if !ok {
			continue
		}
		name := strings.TrimSpace(p.Manifest.MCP.Name)
		if name == "" {
			name = p.ID
		}
		out = append(out, driver.MCPServer{
			Name:    name,
			Command: p.MCPCommand,
			Args:    slices.Clone(p.Manifest.MCP.Args),
			Env:     env,
		})
	}
	return out
}

// pluginSettingsEnv maps setting values (or their defaults) onto the
// settings' env variables, over base. ok is false while a required
// setting has no value.
func pluginSettingsEnv(settings []pluginSettingManifest, base, vals map[string]string) (env map[string]string, ok bool) {
	env = make(map[string]string)
	maps.Copy(env, base)
	for _, f := range settings {
		val := strings.TrimSpace(vals[f.Key])
		if val == "" {
			val = strings.TrimSpace(f.Default)
		}
		if f.Required && val == "" {
			return nil, false
		}
		if f.Env != "" && val != "" {
			env[f.Env] = val
		}
	}
	return env, true
}

// resolvePluginServices returns the services that should run: those of
// enabled plugins without errors whose required settings have values.
func resolvePluginServices(plugins []loadedPlugin, ns *nodev1.NodeSettings, fleet *nodev1.FleetConfig) []pluginServiceSpec {
	var out []pluginServiceSpec
	for _, p := range plugins {
		enabled, vals := effectivePluginSettings(p.ID, ns, fleet)
		if !enabled || !p.Proto.HasService || p.Proto.Error != "" {
			continue
		}
		env, ok := pluginSettingsEnv(p.Manifest.Settings, p.Manifest.Service.Env, vals)
		if !ok {
			continue
		}
		out = append(out, pluginServiceSpec{
			id:          p.ID,
			command:     p.ServiceCommand,
			args:        slices.Clone(p.Manifest.Service.Args),
			env:         env,
			permissions: slices.Clone(p.Manifest.Permissions),
		})
	}
	return out
}

// validPluginPermission tells whether perm names a tether.node.v1 service,
// or one of its methods, that plugins may be given.
func validPluginPermission(perm string) bool {
	service, method, hasMethod := strings.Cut(perm, "/")
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName("tether.node.v1." + service))
	if err != nil {
		return false
	}
	sd, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return false
	}
	if !hasMethod {
		return true
	}
	return sd.Methods().ByName(protoreflect.Name(method)) != nil && !pluginForbidden[perm]
}

func syncPluginSkills(homeDir string, plugins []loadedPlugin, ns *nodev1.NodeSettings, fleet *nodev1.FleetConfig) {
	roots := []string{
		filepath.Join(homeDir, ".agents", "skills"),
		filepath.Join(homeDir, ".claude", "skills"),
	}
	for _, p := range plugins {
		if !p.Proto.HasSkill || p.SkillContent == "" {
			continue
		}
		effEnabled, _ := effectivePluginSettings(p.ID, ns, fleet)
		enabled := effEnabled && p.Proto.Error == ""
		for _, root := range roots {
			dir := filepath.Join(root, p.ID)
			if enabled {
				if err := installManagedSkill(dir, p.SkillContent); err != nil {
					slog.Warn("install managed plugin skill", "plugin", p.ID, "dir", dir, "err", err)
				}
			} else {
				removeManagedSkill(dir)
			}
		}
	}
}
