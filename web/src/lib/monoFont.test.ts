import { describe, expect, it } from "vitest";

import { monoFontStack } from "./monoFont";

describe("monoFontStack", () => {
  it("quotes a single family ahead of the built-in stack", () => {
    expect(monoFontStack("JetBrains Mono")).toBe('"JetBrains Mono", var(--font-mono-stack)');
  });

  it("keeps a comma-separated list as its own fallback chain", () => {
    expect(monoFontStack("Fira Code, 'Cascadia Code' ,\"Source Code Pro\", monospace")).toBe(
      '"Fira Code", "Cascadia Code", "Source Code Pro", monospace, var(--font-mono-stack)',
    );
  });

  it("leaves generic keywords bare, drops empty entries and escapes quotes", () => {
    expect(monoFontStack("ui-monospace,, My\"Font ")).toBe('ui-monospace, "My\\"Font", var(--font-mono-stack)');
  });

  it("uses the concrete fallback in the editor and terminal, even when the setting is cleared", () => {
    const fallback = '"CaskaydiaMono Nerd Font Mono", monospace';
    expect(monoFontStack("Missing Font, 'DejaVu Sans Mono'", fallback)).toBe('"Missing Font", "DejaVu Sans Mono", "CaskaydiaMono Nerd Font Mono", monospace');
    expect(monoFontStack("  ", fallback)).toBe(fallback);
    expect(monoFontStack("monospace", fallback)).toBe('monospace, "CaskaydiaMono Nerd Font Mono", monospace');
  });
});
