// How the context window is spent, as the popover over the composer shows it.

import { ContextCategoryKind, type ContextCategory, type ContextFile, type ContextUsage } from "@trizano/proto/node/v1/session";
import { tr } from "~/lib/i18n";

interface Look {
  title: string;
  color: string;
  hint?: string;
}

const OTHER = "var(--ctx-other)";

const LOOKS: Record<string, Look> = {
  messages: { title: tr("Messages"), color: "var(--ctx-messages)", hint: tr("Messages, tool calls and results in the conversation") },
  mcp_tools: { title: tr("MCP tools"), color: "var(--ctx-mcp)", hint: tr("Loaded MCP tool definitions") },
  system_tools: { title: tr("System tools"), color: "var(--ctx-tools)", hint: tr("Definitions of the agent's built-in tools") },
  system_prompt: { title: tr("System prompt"), color: "var(--ctx-system)", hint: tr("The agent's system prompt") },
  skills: { title: tr("Skills"), color: OTHER, hint: tr("Loaded skill descriptions") },
  mcp_instructions: { title: tr("MCP server instructions"), color: OTHER, hint: tr("Usage instructions that come with MCP servers") },
  memory_files: { title: tr("Memory files"), color: OTHER, hint: tr("CLAUDE.md and other memory files") },
  custom_agents: { title: tr("Custom agents"), color: OTHER },
  autocompact_buffer: { title: tr("Autocompact buffer"), color: "var(--ctx-buffer)", hint: tr("Space reserved for autocompaction") },
  compact_buffer: { title: tr("Autocompact buffer"), color: "var(--ctx-buffer)", hint: tr("Space reserved for autocompaction") },
  // The bar's track is the free space, so its swatch is the track's color.
  free_space: { title: tr("Free space"), color: "var(--ctx-track)" },
};

/** The title, color and explanation of a category; ids it does not know keep the agent's name. */
export function categoryLook(c: Pick<ContextCategory, "id" | "name">): Look {
  return LOOKS[c.id] ?? { title: c.name, color: OTHER };
}

export interface CategoryRow extends Look {
  id: string;
  tokens: number;
  /** Of the whole window, 0..1. */
  share: number;
  count: number;
  files: ContextFile[];
}

export interface Breakdown {
  used: CategoryRow[];
  /** Held back for compaction. */
  buffer: CategoryRow[];
  free: CategoryRow[];
  /** Categories holding countable things: MCP tools, memory files, skills. */
  counted: CategoryRow[];
}

/** The categories of a usage whose window is known, sorted into the popover's groups. Deferred ones are left out. */
export function breakdown(usage: ContextUsage): Breakdown {
  const size = Number(usage.windowTokens);
  const row = (c: ContextCategory): CategoryRow => ({
    ...categoryLook(c),
    id: c.id,
    tokens: Number(c.tokens),
    share: Number(c.tokens) / size,
    count: c.count,
    files: c.files,
  });
  const of = (kind: ContextCategoryKind) => usage.categories.filter((c) => c.kind === kind).map(row);
  return {
    used: of(ContextCategoryKind.USED),
    buffer: of(ContextCategoryKind.BUFFER),
    free: of(ContextCategoryKind.FREE),
    counted: usage.categories.filter((c) => c.kind !== ContextCategoryKind.DEFERRED && c.count > 0).map(row),
  };
}
