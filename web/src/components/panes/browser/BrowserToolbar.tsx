import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CrosshairIcon,
  ExternalLinkIcon,
  MonitorIcon,
  RotateCwIcon,
  SmartphoneIcon,
  TabletIcon,
} from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";

import { PaneButton } from "~/components/panes/PaneFrame";
import { Button } from "~/components/ui/button";
import { Menu, MenuPopup, MenuRadioGroup, MenuRadioItem, MenuTrigger } from "~/components/ui/menu";
import { cn } from "~/lib/utils";
import type { ForwardViewportPreset } from "~/state/forwardTabs";
import { tr } from "~/lib/i18n";

export interface ViewportPreset {
  id: ForwardViewportPreset;
  label: string;
  width?: number;
  height?: number;
  dpr?: number;
  mobile?: boolean;
}

export const VIEWPORT_PRESETS: ViewportPreset[] = [
  { id: "auto", label: tr("Auto") },
  { id: "mobile", label: tr("Phone 390×844"), width: 390, height: 844, dpr: 2, mobile: true },
  { id: "tablet", label: tr("Tablet 820×1180"), width: 820, height: 1180, dpr: 2, mobile: true },
  { id: "desktop", label: tr("Desktop 1280×800"), width: 1280, height: 800, dpr: 1, mobile: false },
];

export interface BrowserToolbarProps {
  hasActiveTab: boolean;
  tabKey: string | null;
  url: string;
  canGoBack: boolean;
  canGoForward: boolean;
  loading: boolean;
  presetId: ForwardViewportPreset;
  annotating: boolean;
  spaceHeld: boolean;
  showOpenExternal: boolean;
  onBack: () => void;
  onForward: () => void;
  onReload: () => void;
  onSubmitUrl: (rawUrl: string) => void;
  onSelectPreset: (id: ForwardViewportPreset) => void;
  onToggleAnnotating: () => void;
  onExitAnnotating: () => void;
  onOpenExternal: () => void;
}

export function BrowserToolbar(p: BrowserToolbarProps) {
  const [address, setAddress] = useState("");
  const [focused, setFocused] = useState(false);

  useEffect(() => {
    if (!focused) {
      setAddress(p.url && p.url !== "about:blank" ? p.url : "");
    }
  }, [p.url, p.tabKey, focused]);

  const presetObj = VIEWPORT_PRESETS.find((item) => item.id === p.presetId)!;
  const PresetIcon = p.presetId === "mobile" ? SmartphoneIcon : p.presetId === "tablet" ? TabletIcon : MonitorIcon;

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    (document.activeElement as HTMLElement | null)?.blur();
    p.onSubmitUrl(address);
  };

  return (
    <div className="hairline-b flex shrink-0 flex-col border-divider border-b">
      <div className="flex h-10 items-center gap-1 px-2">
        <PaneButton icon={ArrowLeftIcon} label={tr("Go back")} disabled={!p.canGoBack} onClick={p.onBack} />
        <PaneButton icon={ArrowRightIcon} label={tr("Forward")} disabled={!p.canGoForward} onClick={p.onForward} />
        <PaneButton
          icon={RotateCwIcon}
          label={tr("Refresh")}
          disabled={!p.hasActiveTab}
          className={cn(p.loading && "[&_svg]:animate-spin")}
          onClick={p.onReload}
        />
        <form onSubmit={handleSubmit} className="min-w-0 flex-1">
          <input
            value={address}
            onChange={(e) => setAddress(e.target.value)}
            onFocus={(e) => {
              setFocused(true);
              e.currentTarget.select();
            }}
            onBlur={() => setFocused(false)}
            placeholder={tr("Enter a URL, e.g. http://127.0.0.1:5173")}
            aria-label={tr("Browser address bar")}
            className="h-7 w-full rounded-lg border border-border bg-card px-2.5 font-mono text-xs text-foreground outline-none transition-colors focus:border-border-strong focus:ring-2 focus:ring-ring/25"
          />
        </form>
        {p.showOpenExternal && (
          <PaneButton icon={ExternalLinkIcon} label={tr("Open in system browser")} onClick={p.onOpenExternal} />
        )}
        <Menu>
          <MenuTrigger
            disabled={!p.hasActiveTab}
            aria-label={tr("Change viewport size")}
            className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-lg border border-border bg-card px-2 text-xs text-foreground/85 outline-none hover:bg-accent disabled:opacity-50"
          >
            <PresetIcon className="size-3.5" />
            <span className="hidden sm:inline">{presetObj.label}</span>
          </MenuTrigger>
          <MenuPopup align="end" className="w-44">
            <MenuRadioGroup
              value={p.presetId}
              onValueChange={(v) => p.onSelectPreset(v as ForwardViewportPreset)}
            >
              {VIEWPORT_PRESETS.map((preset) => (
                <MenuRadioItem key={preset.id} value={preset.id}>
                  {preset.label}
                </MenuRadioItem>
              ))}
            </MenuRadioGroup>
          </MenuPopup>
        </Menu>
        <Button
          type="button"
          variant={p.annotating ? "default" : "outline"}
          size="xs"
          disabled={!p.hasActiveTab}
          aria-pressed={p.annotating}
          onClick={p.onToggleAnnotating}
          className="h-7 shrink-0 gap-1"
        >
          <CrosshairIcon className="size-3.5" />
          <span>{tr("Annotate")}</span>
        </Button>
      </div>
      {p.annotating && (
        <div className="flex items-center justify-between gap-2 bg-primary/10 px-3 py-1.5 text-primary text-xs">
          <span>
            {p.spaceHeld
              ? tr("Space is held: input goes to the page; release to resume annotating")
              : tr("Click anywhere to add an annotation, or drag to select an area. Hold Space to use the page")}
          </span>
          <button
            type="button"
            onClick={p.onExitAnnotating}
            className="shrink-0 cursor-pointer rounded px-1.5 py-0.5 font-medium hover:bg-primary/15"
          >{tr("Exit")}</button>
        </div>
      )}
    </div>
  );
}
