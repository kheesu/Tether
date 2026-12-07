// Language detection (path + shebang first line), language catalog, and
// per-model manual override helpers (docs/ide.md §17.3).

import { langOf } from "~/lib/fileIcon";
import { tr } from "~/lib/i18n";

export interface EditorLanguage {
  id: string;
  label: string;
}

export const EDITOR_LANGUAGES: readonly EditorLanguage[] = [
  { id: "plaintext", label: tr("Plain text") },
  { id: "typescript", label: "TypeScript" },
  { id: "tsx", label: "TypeScript JSX" },
  { id: "javascript", label: "JavaScript" },
  { id: "jsx", label: "JavaScript JSX" },
  { id: "go", label: "Go" },
  { id: "python", label: "Python" },
  { id: "rust", label: "Rust" },
  { id: "c", label: "C" },
  { id: "cpp", label: "C++" },
  { id: "csharp", label: "C#" },
  { id: "java", label: "Java" },
  { id: "kotlin", label: "Kotlin" },
  { id: "swift", label: "Swift" },
  { id: "dart", label: "Dart" },
  { id: "ruby", label: "Ruby" },
  { id: "php", label: "PHP" },
  { id: "lua", label: "Lua" },
  { id: "perl", label: "Perl" },
  { id: "r", label: "R" },
  { id: "scala", label: "Scala" },
  { id: "elixir", label: "Elixir" },
  { id: "clojure", label: "Clojure" },
  { id: "julia", label: "Julia" },
  { id: "zig", label: "Zig" },
  { id: "haskell", label: "Haskell" },
  { id: "groovy", label: "Groovy" },
  { id: "html", label: "HTML" },
  { id: "css", label: "CSS" },
  { id: "scss", label: "SCSS" },
  { id: "less", label: "Less" },
  { id: "vue", label: "Vue" },
  { id: "svelte", label: "Svelte" },
  { id: "astro", label: "Astro" },
  { id: "xml", label: "XML" },
  { id: "json", label: "JSON" },
  { id: "jsonc", label: "JSONC" },
  { id: "json5", label: "JSON5" },
  { id: "yaml", label: "YAML" },
  { id: "toml", label: "TOML" },
  { id: "ini", label: "INI" },
  { id: "dotenv", label: "Dotenv" },
  { id: "markdown", label: "Markdown" },
  { id: "mdx", label: "MDX" },
  { id: "bash", label: "Shell / Bash" },
  { id: "zsh", label: "Zsh" },
  { id: "fish", label: "Fish" },
  { id: "powershell", label: "PowerShell" },
  { id: "bat", label: "Batch" },
  { id: "awk", label: "AWK" },
  { id: "sql", label: "SQL" },
  { id: "graphql", label: "GraphQL" },
  { id: "proto", label: "Protobuf" },
  { id: "dockerfile", label: "Dockerfile" },
  { id: "makefile", label: "Makefile" },
  { id: "cmake", label: "CMake" },
  { id: "just", label: "Just" },
  { id: "hcl", label: "HCL / Terraform" },
  { id: "nix", label: "Nix" },
  { id: "nginx", label: "Nginx" },
  { id: "viml", label: "VimL" },
  { id: "systemd", label: "Systemd" },
  { id: "git-commit", label: "Git Commit" },
  { id: "git-rebase", label: "Git Rebase" },
  { id: "ssh-config", label: "SSH Config" },
  { id: "codeowners", label: "CODEOWNERS" },
  { id: "diff", label: "Diff" },
];

const LANGUAGE_ALIASES: Record<string, string> = {
  ts: "typescript",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  py: "python",
  rs: "rust",
  rb: "ruby",
  md: "markdown",
  yml: "yaml",
  sh: "bash",
  shell: "bash",
  kt: "kotlin",
  kts: "kotlin",
  cs: "csharp",
  pl: "perl",
  ex: "elixir",
  exs: "elixir",
  clj: "clojure",
  ps1: "powershell",
  tf: "hcl",
  protobuf: "proto",
};

const LABEL_MAP = new Map(EDITOR_LANGUAGES.map((l) => [l.id, l.label]));

const SHEBANG_LANGS: Record<string, string> = {
  sh: "bash",
  bash: "bash",
  dash: "bash",
  ash: "bash",
  ksh: "bash",
  zsh: "zsh",
  fish: "fish",
  python: "python",
  pypy: "python",
  node: "javascript",
  nodejs: "javascript",
  deno: "javascript",
  bun: "javascript",
  "ts-node": "typescript",
  tsx: "typescript",
  ruby: "ruby",
  perl: "perl",
  php: "php",
  lua: "lua",
  luajit: "lua",
  pwsh: "powershell",
  powershell: "powershell",
  rscript: "r",
  awk: "awk",
  gawk: "awk",
  mawk: "awk",
  elixir: "elixir",
  groovy: "groovy",
};

/** Returns the first line of text without a trailing CR. */
export function firstLineOf(text: string): string {
  const nl = text.indexOf("\n");
  const line = nl === -1 ? text : text.slice(0, nl);
  return line.endsWith("\r") ? line.slice(0, -1) : line;
}

/** Recognizes a Shiki language id from a `#!` shebang line, or undefined. */
export function langFromShebang(firstLine: string): string | undefined {
  const line = firstLine.startsWith("\uFEFF") ? firstLine.slice(1) : firstLine;
  if (!line.startsWith("#!")) return undefined;
  const tokens = line.slice(2).trim().split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return undefined;
  const baseOf = (tok: string) => tok.slice(tok.lastIndexOf("/") + 1).toLowerCase();
  let interp = baseOf(tokens[0]!);
  if (interp === "env") {
    const found = tokens.slice(1).find((t) => !t.startsWith("-") && !t.includes("="));
    if (!found) return undefined;
    interp = baseOf(found);
  }
  return SHEBANG_LANGS[interp] ?? SHEBANG_LANGS[interp.replace(/\d+(?:\.\d+)*$/, "")];
}

/** Resolves a language from path first, then shebang when the path has no known language. */
export function detectLanguage(path: string, firstLine?: string): string | undefined {
  return langOf(path) ?? (firstLine ? langFromShebang(firstLine) : undefined);
}

/** Normalizes Shiki language aliases to a canonical id from EDITOR_LANGUAGES when known. */
export function canonicalLanguageId(langId: string): string {
  const lower = langId.trim().toLowerCase();
  return LANGUAGE_ALIASES[lower] ?? lower;
}

/** Human-readable status-bar label for a Monaco/Shiki language id. */
export function languageLabel(langId: string): string {
  const id = canonicalLanguageId(langId);
  return LABEL_MAP.get(id) ?? id;
}
