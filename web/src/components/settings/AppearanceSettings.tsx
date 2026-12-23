import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { RotateCcwIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { Button } from "~/components/ui/button";
import { Segmented, SegmentedItem } from "~/components/ui/segmented";
import { useTheme, type Theme, type ThemeVariant } from "~/hooks/useTheme";
import { committedHex, isDarkColor } from "~/lib/colorTheme";
import { cn, isComposing } from "~/lib/utils";

import { SettingInput, SettingNumber, SettingSelect, SettingSwitch } from "./controls";
import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

interface Palette {
  background: string;
  sidebar: string;
  bubble: string;
  accent: string;
}

/** Curated theme presets spanning Codex, Pure OLED Black, Claude, Neutral, and T3code families. */
const VARIANTS: { id: ThemeVariant; title: string; light: Palette; dark: Palette }[] = [
  {
    id: "codex",
    title: tr("Starlight (Codex)"),
    light: { background: "#ffffff", sidebar: "#f6f7f9", bubble: "#e9f1ff", accent: "#2563eb" },
    dark: { background: "#141518", sidebar: "#0e0f12", bubble: "#22304a", accent: "#5b8ef4" },
  },
  {
    id: "oled",
    title: tr("Polar night (pure black)"),
    light: { background: "#ffffff", sidebar: "#f5f5f7", bubble: "#eceef3", accent: "#1d4ed8" },
    dark: { background: "#000000", sidebar: "#070709", bubble: "#182338", accent: "#60a5fa" },
  },
  {
    id: "claude",
    title: tr("Warm paper (Claude)"),
    light: { background: "#faf9f5", sidebar: "#f0eee6", bubble: "#e8e6dc", accent: "#d97757" },
    dark: { background: "#262624", sidebar: "#1f1e1d", bubble: "#141413", accent: "#d97757" },
  },
  {
    id: "claude-code",
    title: tr("Clear gray (Code)"),
    light: { background: "#ffffff", sidebar: "#f5f5f5", bubble: "#ececec", accent: "#191919" },
    dark: { background: "#191919", sidebar: "#1f1f1f", bubble: "#2b2b2b", accent: "#efefef" },
  },
  {
    id: "ocean",
    title: tr("Deep sea (Ocean)"),
    light: { background: "#f5f9ff", sidebar: "#eaf2fd", bubble: "#dcebff", accent: "#0284c7" },
    dark: { background: "#0b1220", sidebar: "#070d18", bubble: "#143252", accent: "#38bdf8" },
  },
  {
    id: "grove",
    title: tr("Forest shade (Grove)"),
    light: { background: "#f4f9f6", sidebar: "#e9f3ed", bubble: "#d9f2e4", accent: "#059669" },
    dark: { background: "#0d1612", sidebar: "#08100d", bubble: "#143628", accent: "#34d399" },
  },
  {
    id: "iris",
    title: tr("Iris (Iris)"),
    light: { background: "#f7f5fc", sidebar: "#efeaf9", bubble: "#e8dfff", accent: "#7c3aed" },
    dark: { background: "#13101d", sidebar: "#0d0a15", bubble: "#2d214f", accent: "#a78bfa" },
  },
  {
    id: "ember",
    title: tr("Ember (Ember)"),
    light: { background: "#fdf7f3", sidebar: "#f6ebe3", bubble: "#fde4d4", accent: "#ea580c" },
    dark: { background: "#18110e", sidebar: "#110c09", bubble: "#3f2214", accent: "#fb923c" },
  },
];

const ACCENT_SWATCHES = [
  { label: tr("Cobalt"), hex: "#2563eb" },
  { label: tr("Terracotta"), hex: "#d97757" },
  { label: tr("Emerald"), hex: "#10b981" },
  { label: tr("Violet"), hex: "#8b5cf6" },
  { label: tr("Azure"), hex: "#0ea5e9" },
  { label: tr("Rose"), hex: "#e11d48" },
  { label: tr("Amber"), hex: "#d97706" },
  { label: tr("Black"), hex: "#18181b" },
];

const BACKGROUND_SWATCHES = [
  { label: tr("OLED black"), hex: "#000000" },
  { label: tr("Starlight black"), hex: "#141518" },
  { label: tr("Deep sea blue"), hex: "#0b1220" },
  { label: tr("Dark forest"), hex: "#0d1612" },
  { label: tr("Dark clay"), hex: "#1f1e1d" },
  { label: tr("White"), hex: "#ffffff" },
  { label: tr("Warm paper white"), hex: "#faf9f5" },
  { label: tr("Ice white"), hex: "#f4f8ff" },
];

function Swatch({ palette }: { palette: Palette }) {
  return (
    <span className="flex flex-1" style={{ background: palette.background }}>
      <span className="w-1/3" style={{ background: palette.sidebar }} />
      <span className="flex flex-1 flex-col items-end justify-between p-1.5">
        <span className="h-2 w-3/5 rounded-full" style={{ background: palette.bubble }} />
        <span className="size-2.5 rounded-full" style={{ background: palette.accent }} />
      </span>
    </span>
  );
}

function ColorControl({
  label,
  value,
  fallback,
  swatches,
  onChange,
  onClear,
}: {
  label: string;
  value: string | undefined;
  fallback: string;
  swatches: { label: string; hex: string }[];
  onChange: (hex: string) => void;
  onClear: () => void;
}) {
  const activeHex = value ?? fallback;
  const [draft, setDraft] = useState(value ?? "");

  useEffect(() => {
    setDraft(value ?? "");
  }, [value]);

  const commit = (text: string, done: boolean) => {
    const hex = committedHex(text, done);
    if (hex && hex !== value) onChange(hex);
    else if (done) setDraft(value ?? "");
  };

  return (
    <div className="mt-2.5 flex flex-col gap-2.5">
      <div className="flex flex-wrap items-center gap-2">
        {swatches.map((s) => {
          const picked = value?.toLowerCase() === s.hex.toLowerCase();
          return (
            <button
              key={s.hex}
              type="button"
              title={`${s.label} (${s.hex})`}
              aria-label={tr("{0}: {1}", label, s.label)}
              aria-pressed={picked}
              onClick={() => onChange(s.hex)}
              className={cn(
                "relative flex size-7 cursor-pointer items-center justify-center rounded-full border border-border/80 transition-transform hover:scale-110",
                picked && "ring-2 ring-ring ring-offset-2 ring-offset-background",
              )}
              style={{ background: s.hex }}
            />
          );
        })}

        <label
          className="inline-flex h-8 cursor-pointer items-center gap-2 rounded-lg border border-border bg-card px-2.5 text-xs text-foreground hover:bg-accent/50"
          title={tr("Custom {0}", label)}
        >
          <input
            type="color"
            aria-label={tr("Custom {0}", label)}
            value={activeHex}
            onChange={(e) => onChange(e.currentTarget.value)}
            className="size-4 cursor-pointer border-0 bg-transparent p-0"
          />
          <span>{tr("Custom color")}</span>
        </label>

        <input
          type="text"
          aria-label={tr("{0} hex value", label)}
          value={draft}
          placeholder={fallback}
          onChange={(e) => {
            setDraft(e.currentTarget.value);
            commit(e.currentTarget.value, false);
          }}
          onBlur={() => commit(draft, true)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !isComposing(e.nativeEvent)) commit(draft, true);
          }}
          className="h-8 w-24 rounded-lg border border-input bg-card px-2 font-mono text-xs text-foreground outline-none focus:border-ring"
        />

        {value ? (
          <Button type="button" variant="ghost" size="xs" onClick={onClear} className="gap-1 text-muted-foreground">
            <RotateCcwIcon className="size-3" />{tr("Restore default")}</Button>
        ) : null}
      </div>
    </div>
  );
}

export function AppearanceSettings() {
  const { theme, setTheme, resolvedTheme, variant, setVariant, custom, setCustomColors } = useTheme();
  const activePreset = VARIANTS.find((v) => v.id === variant) ?? VARIANTS[0]!;
  const fallbackBg = resolvedTheme === "dark" ? activePreset.dark.background : activePreset.light.background;
  const fallbackAccent = resolvedTheme === "dark" ? activePreset.dark.accent : activePreset.light.accent;
  const effectiveDark = custom.background ? isDarkColor(custom.background) : resolvedTheme === "dark";

  return (
    <SettingsSection title={tr("Appearance")}>
      <SettingsRow
        id="color-scheme"
        title={tr("Color scheme")}
        description={tr("Light, dark, or follow the system.")}
        control={
          <Segmented<Theme> value={theme} onValueChange={setTheme} aria-label={tr("Color scheme")}>
            <SegmentedItem value="light">{tr("Light")}</SegmentedItem>
            <SegmentedItem value="dark">{tr("Dark")}</SegmentedItem>
            <SegmentedItem value="system">{tr("System")}</SegmentedItem>
          </Segmented>
        }
      />

      <SettingsRow
        id="theme"
        title={tr("Theme preset")}
        description={tr("Built-in Starlight, pure-black Polar night, Claude's Warm paper, Deep sea, Forest shade, Iris and more; text contrast adapts to light and dark automatically.")}
      >
        <RadioGroup
          value={variant}
          onValueChange={(v) => {
            setVariant(v as ThemeVariant);
            if (custom.background || custom.accent) {
              setCustomColors({ background: null, accent: null });
            }
          }}
          aria-label={tr("Theme preset")}
          className="mt-3 grid grid-cols-2 gap-2.5 sm:grid-cols-4"
        >
          {VARIANTS.map((v) => (
            <Radio.Root
              key={v.id}
              value={v.id}
              className="flex min-w-0 cursor-pointer flex-col gap-2 rounded-xl border border-border p-1.5 pb-2 text-left outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring data-[checked]:border-ring data-[checked]:ring-1 data-[checked]:ring-ring"
            >
              <span className="flex h-12 overflow-hidden rounded-lg border border-border/60">
                <Swatch palette={v.light} />
                <Swatch palette={v.dark} />
              </span>
              <span className={cn("truncate px-1 text-xs", variant === v.id && "font-medium")}>{v.title}</span>
            </Radio.Root>
          ))}
        </RadioGroup>
      </SettingsRow>

      <SettingsRow
        id="system-accent-color"
        title={tr("Accent color")}
        description={tr("Pick the color of buttons, focus rings and message bubbles freely, like T3code; button text keeps high contrast automatically.")}
      >
        <ColorControl
          label={tr("Accent color")}
          value={custom.accent}
          fallback={fallbackAccent}
          swatches={ACCENT_SWATCHES}
          onChange={(hex) => setCustomColors({ accent: hex })}
          onClear={() => setCustomColors({ accent: null })}
        />
      </SettingsRow>

      <SettingsRow
        id="system-background-color"
        title={tr("Background")}
        description={
          effectiveDark
            ? tr("Dark background: all body, card and sidebar text switches to high-contrast white.")
            : tr("Light background: all body and card text switches to dark ink; picking black or a dark color flips it to white.")
        }
      >
        <ColorControl
          label={tr("Background")}
          value={custom.background}
          fallback={fallbackBg}
          swatches={BACKGROUND_SWATCHES}
          onChange={(hex) => setCustomColors({ background: hex })}
          onClear={() => setCustomColors({ background: null })}
        />
      </SettingsRow>

      <SettingsRow
        id="chat-width"
        title={tr("Chat width")}
        description={tr("Maximum width of the timeline and the input.")}
        setting="chatWidth"
        control={
          <SettingSelect
            setting="chatWidth"
            options={[
              { value: "comfortable", label: tr("Comfortable") },
              { value: "wide", label: tr("Wide") },
              { value: "full", label: tr("Full width") },
            ]}
          />
        }
      />
      <SettingsRow
        id="ui-font-size"
        title={tr("Interface font size")}
        description={tr("Scales the whole interface.")}
        setting="uiFontSize"
        control={<SettingNumber setting="uiFontSize" min={12} max={18} />}
      />
      <SettingsRow
        id="code-font-size"
        title={tr("Code font size")}
        description={tr("Code blocks, file previews and diffs.")}
        setting="codeFontSize"
        control={<SettingNumber setting="codeFontSize" min={11} max={16} />}
      />
      <SettingsRow
        id="code-font-family"
        title={tr("Code font")}
        description={tr("Name of a monospace font installed on this device; leave empty for the default.")}
        setting="codeFontFamily"
        control={<SettingInput setting="codeFontFamily" placeholder={tr("Default (Cascadia Mono)")} />}
      />
      <SettingsRow
        id="code-wrap"
        title={tr("Wrap code")}
        description={tr("Long lines in code blocks, file previews and diffs wrap to the next line instead of scrolling sideways.")}
        setting="codeWrap"
        control={<SettingSwitch setting="codeWrap" aria-label={tr("Wrap code")} />}
      />
    </SettingsSection>
  );
}
