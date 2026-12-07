// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerFooterControls.tsx (ComposerPermissionsSection).

import { HandIcon, LockIcon, PenLineIcon, ShieldCheckIcon, ShieldIcon, ShieldOffIcon, type LucideIcon } from "lucide-react";
import { useRef, useState } from "react";

import { ModeLevel, type Agent } from "@trizano/proto/node/v1/agent";

import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { Segmented, SegmentedItem } from "~/components/ui/segmented";
import { Spinner } from "~/components/ui/spinner";
import { useCommand } from "~/lib/keybindings";
import { cn } from "~/lib/utils";
import { usePaneFocused } from "~/state/split";
import { tr } from "~/lib/i18n";

const levelIcons: Record<ModeLevel, LucideIcon> = {
  [ModeLevel.UNSPECIFIED]: ShieldIcon,
  [ModeLevel.READ_ONLY]: LockIcon,
  [ModeLevel.ASK]: HandIcon,
  [ModeLevel.ACCEPT_EDITS]: PenLineIcon,
  [ModeLevel.AUTO]: ShieldCheckIcon,
  [ModeLevel.FULL_ACCESS]: ShieldOffIcon,
};

function levelColor(level: ModeLevel): string {
  if (level === ModeLevel.ASK) return "text-warning-foreground";
  if (level === ModeLevel.FULL_ACCESS) return "text-destructive-foreground";
  return "text-foreground/80";
}

/** The permission mode: a chip naming it, opening the modes as icons from most careful to least. */
export function ModeMenu({
  agent,
  value,
  onChange,
  busy,
  paneId,
}: {
  agent: Agent;
  value: string;
  onChange: (mode: string) => void;
  busy?: boolean;
  /** Of a split, the focused pane's menu opens on the shortcut. */
  paneId?: string;
}) {
  const [open, setOpen] = useState(false);
  const [preview, setPreview] = useState<string>();
  const currentRef = useRef<HTMLButtonElement>(null);
  // Through the shortcut table: it leaves terminals and IME composition alone, and one menu answers it.
  useCommand("composer.mode", () => setOpen((o) => !o), usePaneFocused(paneId) && agent.modes.length > 0);

  if (agent.modes.length === 0) return null;
  const modes = agent.modes.toSorted((a, b) => a.level - b.level);
  const current = modes.find((m) => m.id === value) ?? modes[0]!;
  const shown = modes.find((m) => m.id === preview) ?? current;
  const Icon = levelIcons[current.level];

  return (
    <Popover open={open} onOpenChange={setOpen}>
      {/* A narrow composer footer keeps the mode's icon only, named by the tooltip. */}
      <Hint label={tr("Permissions: {0}", current.title)}>
        <PopoverTrigger
          render={<Button variant="ghost" size="chip" className={cn("min-w-0", levelColor(current.level))} />}
          aria-label={tr("Permissions: {0}", current.title)}
        >
          <Icon className="size-4" />
          <span className="truncate @max-[32rem]/composer-footer:hidden">{current.title}</span>
          {busy && <Spinner className="size-3" />}
        </PopoverTrigger>
      </Hint>
      {/* Opens on the current mode, so focusing it describes the mode in use. */}
      <PopoverPopup side="top" align="start" sideOffset={8} initialFocus={currentRef} className="w-72 rounded-menu shadow-panel">
        <div className="flex flex-col gap-2">
          <p className="font-medium text-muted-foreground text-xs">{tr("Permissions")}</p>
          <Segmented
            aria-label={tr("Permissions")}
            value={current.id}
            onValueChange={(id) => {
              onChange(id);
              setOpen(false);
            }}
            className="w-full"
          >
            {modes.map((m) => {
              const ModeIcon = levelIcons[m.level];
              return (
                <SegmentedItem
                  key={m.id}
                  ref={m === current ? currentRef : undefined}
                  value={m.id}
                  aria-label={m.title}
                  className="flex-1"
                  onPointerEnter={() => setPreview(m.id)}
                  onPointerLeave={() => setPreview(undefined)}
                  onFocus={() => setPreview(m.id)}
                  onBlur={() => setPreview(undefined)}
                >
                  <ModeIcon />
                </SegmentedItem>
              );
            })}
          </Segmented>
          <div className="grid gap-0.5" aria-hidden>
            <span className={cn("text-sm", shown === current ? "text-foreground" : "text-muted-foreground")}>{shown.title}</span>
            {/* Two lines kept free so previewing another mode does not move the menu. */}
            <span className="line-clamp-2 min-h-8 text-muted-foreground text-xs leading-4">{shown.description}</span>
          </div>
        </div>
      </PopoverPopup>
    </Popover>
  );
}
