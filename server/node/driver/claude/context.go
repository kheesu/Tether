package claude

import (
	"cmp"
	"encoding/json"
	"path/filepath"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

var contextKinds = map[string]nodev1.ContextCategoryKind{
	"used":     nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_USED,
	"deferred": nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_DEFERRED,
	"buffer":   nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_BUFFER,
	"free":     nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_FREE,
}

// askContext asks how full the context is. The summary answers from the
// last response, without calling the API.
func (c *conn) askContext() {
	c.control(map[string]any{"subtype": "get_context_usage", "detail": "summary"}, func(r *controlResponse) {
		var u contextUsage
		if r.Subtype == "success" && json.Unmarshal(r.Response, &u) == nil {
			c.emit(u.context())
		}
	})
}

// context breaks the window down in the CLI's categories, counting what the
// MCP tools, memory files and skills rows hold.
func (u *contextUsage) context() driver.Context {
	out := driver.Context{UsedTokens: u.TotalTokens, WindowTokens: cmp.Or(u.RawMaxTokens, u.MaxTokens)}
	if u.IsAutoCompactEnabled {
		out.CompactThreshold = u.AutoCompactThreshold
	}
	for _, cat := range u.Categories {
		kind := contextKinds[cat.Kind]
		if cat.IsDeferred && cat.Kind == "" {
			kind = nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_DEFERRED
		}
		category := &nodev1.ContextCategory{Id: cat.ID, Name: cat.Name, Tokens: cat.Tokens, Kind: kind}
		switch cat.ID {
		case "mcp_tools":
			for _, tool := range u.MCPTools {
				if tool.IsLoaded == nil || *tool.IsLoaded {
					category.Count++
				}
			}
		case "memory_files":
			category.Count = int32(len(u.MemoryFiles))
			for _, f := range u.MemoryFiles {
				category.Files = append(category.Files, &nodev1.ContextFile{Path: filepath.ToSlash(f.Path), Tokens: f.Tokens})
			}
		case "skills":
			category.Count = u.Skills.IncludedSkills
		}
		out.Categories = append(out.Categories, category)
	}
	return out
}
