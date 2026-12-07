package discussion

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/tailscale/hujson"
	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// ManifestFilename is the JSONC manifest listing discussion modes.
	ManifestFilename = "discussion-modes.json"
	// HelperModule is the only Starlark module that mode scripts may load in P1.
	HelperModule = "@trizano//discussion.star"
)

// StarlarkOptions configures the Starlark dialect used by discussion mode scripts.
var StarlarkOptions = syntax.FileOptions{
	Set:            true,
	While:          true,
	GlobalReassign: true,
	Recursion:      true,
}

//go:embed modes/*
var builtinModesFS embed.FS

var (
	modeIDRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	helperExports = mustParseHelperExports()
)

func mustParseHelperExports() map[string]bool {
	src, err := builtinModesFS.ReadFile("modes/discussion.star")
	if err != nil {
		panic(fmt.Sprintf("read embedded discussion.star: %v", err))
	}
	file, err := StarlarkOptions.Parse("discussion.star", src, 0)
	if err != nil {
		panic(fmt.Sprintf("parse embedded discussion.star: %v", err))
	}
	predeclared := func(name string) bool { return name == "normalize_stance" }
	if err := resolve.File(file, predeclared, starlark.Universe.Has); err != nil {
		panic(fmt.Sprintf("resolve embedded discussion.star: %v", err))
	}
	exports := make(map[string]bool)
	for _, stmt := range file.Stmts {
		if def, ok := stmt.(*syntax.DefStmt); ok && !strings.HasPrefix(def.Name.Name, "_") {
			exports[def.Name.Name] = true
		}
	}
	return exports
}

// Guide returns the embedded authoring guide printed by `discuss modes --guide`.
func Guide() string {
	b, err := builtinModesFS.ReadFile("modes/GUIDE.md")
	if err != nil {
		panic(fmt.Sprintf("read embedded GUIDE.md: %v", err))
	}
	return string(b)
}

// HelperScript returns the embedded `@trizano//discussion.star` source.
func HelperScript() string {
	b, err := builtinModesFS.ReadFile("modes/discussion.star")
	if err != nil {
		panic(fmt.Sprintf("read embedded discussion.star: %v", err))
	}
	return string(b)
}

// LoadModes reads discussion modes from built-in assets, `<nodeRoot>/discussion-modes.json`,
// and `<workspaceDir>/.trizano/discussion-modes.json`, overriding by id with
// precedence workspace > user > builtin. Invalid entries are returned with a
// non-empty Error without affecting sibling modes.
func LoadModes(nodeRoot, workspaceDir string) []*nodev1.DiscussionModeInfo {
	var out []*nodev1.DiscussionModeInfo
	indexByID := make(map[string]int)
	builtins := loadBuiltinModes()
	builtinIDs := make(map[string]bool, len(builtins))
	for _, info := range builtins {
		if id := info.GetMode().GetId(); id != "" {
			builtinIDs[id] = true
		}
	}

	merge := func(layer []*nodev1.DiscussionModeInfo) {
		seenInLayer := make(map[string]bool, len(layer))
		for _, info := range layer {
			id := info.GetMode().GetId()
			if info.Source != "builtin" && builtinIDs[id] {
				info.OverridesBuiltin = true
			}
			if id == "" || seenInLayer[id] {
				out = append(out, info)
				continue
			}
			seenInLayer[id] = true
			if idx, exists := indexByID[id]; exists {
				out[idx] = info
			} else {
				indexByID[id] = len(out)
				out = append(out, info)
			}
		}
	}

	merge(builtins)
	if nodeRoot != "" {
		merge(loadDiskModes(filepath.Join(nodeRoot, ManifestFilename), "user"))
	}
	if workspaceDir != "" {
		merge(loadDiskModes(filepath.Join(workspaceDir, ".trizano", ManifestFilename), "workspace"))
	}
	return out
}

// BuiltinMode returns a resolved snapshot (including script_source) of a
// built-in mode by id.
func BuiltinMode(id string) (*nodev1.DiscussionMode, bool) {
	mode, err := ResolveMode(loadBuiltinModes(), id)
	if err != nil {
		return nil, false
	}
	return mode, true
}

// ResolveMode looks up id in infos, validates that it has no errors, and
// returns a cloned DiscussionMode snapshot with script_source populated.
func ResolveMode(infos []*nodev1.DiscussionModeInfo, id string) (*nodev1.DiscussionMode, error) {
	key := strings.ToLower(strings.TrimSpace(id))
	var match *nodev1.DiscussionModeInfo
	for _, info := range infos {
		if info.GetMode().GetId() == key {
			match = info
			break
		}
	}
	if match == nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Unknown discussion mode %q"), id)
	}
	if match.Error != "" {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Discussion mode %q is invalid: %s"), key, match.Error)
	}
	src, err := readModeScript(match.Source, match.Path, match.Mode.Script)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Couldn't read discussion mode %q's script: %v"), key, err)
	}
	snap := proto.Clone(match.Mode).(*nodev1.DiscussionMode)
	snap.ScriptSource = string(src)
	return snap, nil
}

// ModeRole looks up a role definition by id on mode.
func ModeRole(mode *nodev1.DiscussionMode, id string) (*nodev1.DiscussionRole, bool) {
	for _, r := range mode.GetRoles() {
		if r.Id == id {
			return r, true
		}
	}
	return nil, false
}

func loadBuiltinModes() []*nodev1.DiscussionModeInfo {
	raw, err := builtinModesFS.ReadFile("modes/" + ManifestFilename)
	if err != nil {
		panic(fmt.Sprintf("read embedded %s: %v", ManifestFilename, err))
	}
	return parseManifest(raw, "builtin", "", func(rel string) ([]byte, error) {
		return readEmbeddedScript(rel)
	})
}

func loadDiskModes(manifestPath, source string) []*nodev1.DiscussionModeInfo {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return []*nodev1.DiscussionModeInfo{{
			Mode:   &nodev1.DiscussionMode{},
			Source: source,
			Path:   filepath.ToSlash(manifestPath),
			Error:  err.Error(),
		}}
	}
	dir := filepath.Dir(manifestPath)
	return parseManifest(raw, source, filepath.ToSlash(manifestPath), func(rel string) ([]byte, error) {
		return readDiskScript(dir, rel)
	})
}

func readModeScript(source, manifestPath, rel string) ([]byte, error) {
	if source == "builtin" {
		return readEmbeddedScript(rel)
	}
	return readDiskScript(filepath.Dir(filepath.FromSlash(manifestPath)), rel)
}

func readEmbeddedScript(rel string) ([]byte, error) {
	return builtinModesFS.ReadFile(path.Join("modes", rel))
}

func readDiskScript(baseDir, rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(baseDir, filepath.FromSlash(rel)))
}

func parseManifest(raw []byte, source, displayPath string, readScript func(rel string) ([]byte, error)) []*nodev1.DiscussionModeInfo {
	failFile := func(msg string) []*nodev1.DiscussionModeInfo {
		return []*nodev1.DiscussionModeInfo{{
			Mode:   &nodev1.DiscussionMode{},
			Source: source,
			Path:   displayPath,
			Error:  msg,
		}}
	}

	std, err := hujson.Standardize(raw)
	if err != nil {
		return failFile(fmt.Sprintf(l10n.T("JSONC syntax error: %v"), err))
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(std, &top); err != nil {
		return failFile(fmt.Sprintf(l10n.T("The manifest's top level must be a JSON object: %v"), err))
	}
	for k := range top {
		if k != "$schema" && k != "modes" {
			return failFile(fmt.Sprintf(l10n.T("Unknown top-level field %q (only $schema and modes are allowed)"), k))
		}
	}
	modesRaw, ok := top["modes"]
	if !ok {
		return failFile(l10n.T("The modes field is missing"))
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(modesRaw, &entries); err != nil {
		return failFile(fmt.Sprintf(l10n.T("modes must be an array: %v"), err))
	}

	seenIDs := make(map[string]bool, len(entries))
	infos := make([]*nodev1.DiscussionModeInfo, 0, len(entries))
	unmarshal := protojson.UnmarshalOptions{DiscardUnknown: false}

	for _, entryRaw := range entries {
		info := parseModeEntry(entryRaw, source, displayPath, unmarshal, readScript)
		if id := info.GetMode().GetId(); id != "" {
			if seenIDs[id] && info.Error == "" {
				info.Error = fmt.Sprintf(l10n.T("Duplicate mode id %q in the same file"), id)
			}
			seenIDs[id] = true
		}
		infos = append(infos, info)
	}
	return infos
}

func parseModeEntry(entryRaw []byte, source, displayPath string, unmarshal protojson.UnmarshalOptions, readScript func(rel string) ([]byte, error)) *nodev1.DiscussionModeInfo {
	var peek struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	_ = json.Unmarshal(entryRaw, &peek)

	fail := func(msg string) *nodev1.DiscussionModeInfo {
		return &nodev1.DiscussionModeInfo{
			Mode:   &nodev1.DiscussionMode{Id: peek.ID, Title: peek.Title},
			Source: source,
			Path:   displayPath,
			Error:  msg,
		}
	}

	mode := &nodev1.DiscussionMode{}
	if err := unmarshal.Unmarshal(entryRaw, mode); err != nil {
		return fail(fmt.Sprintf(l10n.T("Invalid manifest field: %v"), err))
	}
	if mode.ScriptSource != "" {
		return fail(l10n.T("scriptSource can't be set in a manifest"))
	}
	if err := validateModeFields(mode); err != nil {
		return fail(err.Error())
	}
	src, err := readScript(mode.Script)
	if err != nil {
		return fail(fmt.Sprintf(l10n.T("Couldn't read script %q: %v"), mode.Script, err))
	}
	if err := validateScript(mode.Script, src); err != nil {
		return fail(err.Error())
	}
	return &nodev1.DiscussionModeInfo{
		Mode:   mode,
		Source: source,
		Path:   displayPath,
	}
}

func validateModeFields(mode *nodev1.DiscussionMode) error {
	if !modeIDRe.MatchString(mode.Id) {
		return fmt.Errorf(l10n.T("Invalid mode id %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)"), mode.Id)
	}
	if strings.TrimSpace(mode.Title) == "" {
		return errors.New(l10n.T("title can't be empty"))
	}
	if strings.TrimSpace(mode.Script) == "" {
		return errors.New(l10n.T("script can't be empty"))
	}
	if len(mode.Roles) == 0 {
		return errors.New(l10n.T("roles can't be empty"))
	}
	seenRoles := make(map[string]bool, len(mode.Roles))
	for i, r := range mode.Roles {
		if strings.TrimSpace(r.Id) == "" {
			return fmt.Errorf(l10n.T("roles[%d].id can't be empty"), i)
		}
		if seenRoles[r.Id] {
			return fmt.Errorf(l10n.T("Duplicate role id %q"), r.Id)
		}
		seenRoles[r.Id] = true
		if r.MinCount < 0 {
			return fmt.Errorf(l10n.T("Role %q's minCount can't be negative"), r.Id)
		}
		if r.MaxCount < 0 {
			return fmt.Errorf(l10n.T("Role %q's maxCount can't be negative"), r.Id)
		}
		if r.MaxCount > 0 && r.MinCount > r.MaxCount {
			return fmt.Errorf(l10n.T("Role %q's minCount (%d) is greater than its maxCount (%d)"), r.Id, r.MinCount, r.MaxCount)
		}
	}
	if mode.Defaults == nil || mode.Defaults.MaxRounds < 1 {
		return errors.New(l10n.T("defaults.maxRounds must be ≥ 1"))
	}
	if mode.Defaults.MaxWallSeconds < 0 || mode.Defaults.MaxCostUsd < 0 {
		return errors.New(l10n.T("Budget fields in defaults can't be negative"))
	}
	return nil
}

func validateScript(filename string, src []byte) error {
	file, err := StarlarkOptions.Parse(filename, src, 0)
	if err != nil {
		var synErr syntax.Error
		if errors.As(err, &synErr) && strings.HasPrefix(synErr.Msg, "got newline") && synErr.Pos.Line > 1 {
			lines := strings.Split(string(src), "\n")
			prevLine := synErr.Pos.Line - 1
			col := len([]rune(strings.TrimSuffix(lines[prevLine-1], "\r"))) + 1
			return fmt.Errorf(l10n.T("Script syntax error: %s:%d:%d: %s"), synErr.Pos.Filename(), prevLine, col, synErr.Msg)
		}
		return fmt.Errorf(l10n.T("Script syntax error: %v"), err)
	}
	if err := resolve.File(file, func(string) bool { return false }, starlark.Universe.Has); err != nil {
		return fmt.Errorf(l10n.T("Script static check failed: %v"), err)
	}

	var hasRun, hasFinale bool
	var runDef, finaleDef *syntax.DefStmt

	for _, stmt := range file.Stmts {
		switch s := stmt.(type) {
		case *syntax.LoadStmt:
			mod, ok := s.Module.Value.(string)
			if !ok || mod != HelperModule {
				return fmt.Errorf(l10n.T("%s: load may only load %q (got %q)"), s.Load.String(), HelperModule, s.Module.Raw)
			}
			for _, sym := range s.From {
				if !helperExports[sym.Name] {
					return fmt.Errorf(l10n.T("%s: %s doesn't export the symbol %q"), sym.NamePos.String(), HelperModule, sym.Name)
				}
			}
		case *syntax.DefStmt:
			switch s.Name.Name {
			case "run":
				hasRun = true
				runDef = s
			case "finale":
				hasFinale = true
				finaleDef = s
			}
		}
	}

	if !hasRun {
		return fmt.Errorf(l10n.T("%s: missing top-level function def run(room)"), filename)
	}
	if !isSingleParamDef(runDef) {
		return fmt.Errorf(l10n.T("%s: def run must take 1 parameter"), runDef.Def.String())
	}
	if hasFinale && !isSingleParamDef(finaleDef) {
		return fmt.Errorf(l10n.T("%s: def finale must take 1 parameter"), finaleDef.Def.String())
	}
	return nil
}

func isSingleParamDef(def *syntax.DefStmt) bool {
	if len(def.Params) != 1 {
		return false
	}
	_, ok := def.Params[0].(*syntax.Ident)
	return ok
}

// CreateMode writes either a workspace override of a built-in/user mode or a
// brand-new workspace mode into `<workspaceDir>/.trizano/`.
func CreateMode(nodeRoot, workspaceDir string, req *nodev1.CreateDiscussionModeRequest) (*nodev1.CreateDiscussionModeResponse, error) {
	infos := LoadModes(nodeRoot, workspaceDir)
	from := strings.ToLower(strings.TrimSpace(req.From))

	var (
		id          string
		entry       *nodev1.DiscussionMode
		scriptBytes []byte
	)

	if req.Override {
		if from == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Overriding a mode needs a template id (from)"))
		}
		var match *nodev1.DiscussionModeInfo
		for _, info := range infos {
			if info.GetMode().GetId() == from {
				match = info
				break
			}
		}
		if match == nil {
			return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Template mode %q doesn't exist"), req.From)
		}
		if match.Source == "workspace" {
			return nil, connect.Errorf(connect.CodeAlreadyExists, l10n.T("Mode %q already exists in this repo"), from)
		}
		mode, err := ResolveMode(infos, from)
		if err != nil {
			return nil, err
		}
		id = mode.Id
		entry = proto.Clone(mode).(*nodev1.DiscussionMode)
		scriptBytes = []byte(mode.ScriptSource)
	} else {
		id = strings.TrimSpace(req.Id)
		if !modeIDRe.MatchString(id) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid mode id %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)"), id)
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The mode name can't be empty"))
		}
		for _, info := range infos {
			if info.GetMode().GetId() == id {
				return nil, connect.Errorf(connect.CodeAlreadyExists, l10n.T("Mode id %q already exists"), id)
			}
		}
		if from == "" {
			src, err := builtinModesFS.ReadFile("modes/skeleton.star")
			if err != nil {
				panic(fmt.Sprintf("read embedded skeleton.star: %v", err))
			}
			entry = &nodev1.DiscussionMode{
				Id:          id,
				Title:       title,
				Description: l10n.T("Custom discussion mode."),
				Roles: []*nodev1.DiscussionRole{
					{
						Id:       "member",
						Label:    l10n.T("Member"),
						Prompt:   l10n.T("You're a member of this discussion. Think independently and base your views on facts or the code."),
						MinCount: 2,
						MaxCount: 6,
					},
				},
				Defaults: &nodev1.DiscussionBudget{
					MaxRounds:      3,
					MaxWallSeconds: 1800,
				},
			}
			scriptBytes = src
		} else {
			tmpl, err := ResolveMode(infos, from)
			if err != nil {
				return nil, err
			}
			entry = proto.Clone(tmpl).(*nodev1.DiscussionMode)
			entry.Id = id
			entry.Title = title
			scriptBytes = []byte(tmpl.ScriptSource)
		}
	}

	scriptRel := "modes/" + strings.ReplaceAll(id, "-", "_") + ".star"
	wsScriptPath := ".trizano/" + scriptRel
	cfgDir := filepath.Join(workspaceDir, ".trizano")
	scriptDisk := filepath.Join(cfgDir, filepath.FromSlash(scriptRel))
	if _, err := os.Stat(scriptDisk); err == nil {
		return nil, connect.Errorf(connect.CodeAlreadyExists, l10n.T("Script file %q already exists"), wsScriptPath)
	}

	entry.Script = scriptRel
	entry.ScriptSource = ""
	rawEntry, err := protojson.Marshal(entry)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't serialize the mode config: %v"), err)
	}

	manifestDisk := filepath.Join(cfgDir, ManifestFilename)
	outManifest, err := appendManifestMode(manifestDisk, rawEntry)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(scriptDisk), 0o755); err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't create the directory: %v"), err)
	}
	if err := os.WriteFile(scriptDisk, scriptBytes, 0o644); err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't write the script file: %v"), err)
	}
	if err := os.WriteFile(manifestDisk, outManifest, 0o644); err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't write the manifest file: %v"), err)
	}

	return &nodev1.CreateDiscussionModeResponse{
		ManifestPath: ".trizano/" + ManifestFilename,
		ScriptPath:   wsScriptPath,
		Id:           id,
	}, nil
}

// DeleteMode removes a workspace mode from `<workspaceDir>/.trizano/discussion-modes.json`
// using a hujson Patch (preserving comments and formatting), removes the manifest
// when no modes remain, deletes the script file when it lives inside `.trizano/`
// and is unreferenced by siblings, and prunes empty `.trizano/modes/` and
// `.trizano/` directories. It returns the workspace-relative paths modified or deleted.
func DeleteMode(workspaceDir, id string) ([]string, error) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The mode id can't be empty"))
	}

	cfgDir := filepath.Join(workspaceDir, ".trizano")
	manifestDisk := filepath.Join(cfgDir, ManifestFilename)
	raw, err := os.ReadFile(manifestDisk)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Mode %q doesn't exist in this repo"), id)
		}
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't read the manifest file: %v"), err)
	}

	doc, err := hujson.Parse(raw)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Manifest JSONC syntax error: %v"), err)
	}
	std := doc.Clone()
	std.Standardize()

	var parsed struct {
		Modes []struct {
			ID     string `json:"id"`
			Script string `json:"script"`
		} `json:"modes"`
	}
	if err := json.Unmarshal(std.Pack(), &parsed); err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid manifest format: %v"), err)
	}

	targetIdx := -1
	var targetScript string
	for i, m := range parsed.Modes {
		if m.ID == key {
			targetIdx = i
			targetScript = m.Script
			break
		}
	}
	if targetIdx < 0 {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Mode %q doesn't exist in this repo"), id)
	}

	paths := []string{".trizano/" + ManifestFilename}
	if len(parsed.Modes) == 1 {
		if err := os.Remove(manifestDisk); err != nil {
			return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't delete the manifest file: %v"), err)
		}
	} else {
		patch := fmt.Sprintf(`[{"op":"remove","path":"/modes/%d"}]`, targetIdx)
		if err := doc.Patch([]byte(patch)); err != nil {
			return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't update the manifest: %v"), err)
		}
		if err := os.WriteFile(manifestDisk, doc.Pack(), 0o644); err != nil {
			return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't write the manifest file: %v"), err)
		}
	}

	if targetScript != "" {
		targetDisk := filepath.Clean(filepath.Join(cfgDir, filepath.FromSlash(targetScript)))
		rel, rerr := filepath.Rel(cfgDir, targetDisk)
		inside := rerr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		if inside {
			referenced := false
			for i, m := range parsed.Modes {
				if i == targetIdx || m.Script == "" {
					continue
				}
				if filepath.Clean(filepath.Join(cfgDir, filepath.FromSlash(m.Script))) == targetDisk {
					referenced = true
					break
				}
			}
			if !referenced {
				if err := os.Remove(targetDisk); err == nil {
					paths = append(paths, ".trizano/"+filepath.ToSlash(rel))
				} else if !errors.Is(err, os.ErrNotExist) {
					return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't delete the script file: %v"), err)
				}
			}
		}
	}

	_ = os.Remove(filepath.Join(cfgDir, "modes"))
	_ = os.Remove(cfgDir)
	return paths, nil
}

func appendManifestMode(manifestDisk string, rawEntry []byte) ([]byte, error) {
	raw, err := os.ReadFile(manifestDisk)
	if errors.Is(err, os.ErrNotExist) {
		doc := struct {
			Modes []json.RawMessage `json:"modes"`
		}{Modes: []json.RawMessage{rawEntry}}
		out, merr := json.MarshalIndent(doc, "", "  ")
		if merr != nil {
			return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't serialize the manifest: %v"), merr)
		}
		return append(out, '\n'), nil
	}
	if err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't read the manifest file: %v"), err)
	}

	doc, err := hujson.Parse(raw)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Manifest JSONC syntax error: %v"), err)
	}
	prettyEntry, err := json.MarshalIndent(json.RawMessage(rawEntry), "    ", "  ")
	if err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't serialize the mode config: %v"), err)
	}
	patch := fmt.Sprintf(`[{"op":"add","path":"/modes/-","value":%s}]`, prettyEntry)
	if err := doc.Patch([]byte(patch)); err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Couldn't append the mode to the manifest: %v"), err)
	}
	if arr, ok := doc.Find("/modes").Value.(*hujson.Array); ok && len(arr.Elements) > 0 {
		arr.Elements[len(arr.Elements)-1].BeforeExtra = hujson.Extra("\n    ")
	}
	return doc.Pack(), nil
}
