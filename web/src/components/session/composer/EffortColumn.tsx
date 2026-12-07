// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerModelEffort.tsx.

import { CheckIcon, ChevronRightIcon } from "lucide-react";
import { useState, type KeyboardEvent } from "react";

import type { AgentModel, AgentOption } from "@trizano/proto/node/v1/agent";

import { Menu, MenuPopup, MenuRadioGroup, MenuRadioItem, MenuTrigger } from "~/components/ui/menu";
import { choiceTitle, isBoolean, shortModelTitle, valueOf, type OptionLayout, type OptionValues } from "~/lib/agentOptions";
import { cn } from "~/lib/utils";

import { Hint } from "~/components/ui/hint";
import { tr } from "~/lib/i18n";

const ROW =
  "flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-sm px-2 text-left text-foreground text-sm outline-none hover:bg-foreground/[0.09] focus-visible:bg-foreground/[0.09]";

/** Up and Down move between the column's rows. */
function moveBetweenRows(e: KeyboardEvent<HTMLElement>) {
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
  const rows = Array.from(e.currentTarget.querySelectorAll<HTMLElement>("[data-effort-row]"));
  const index = rows.findIndex((r) => r === document.activeElement);
  if (index < 0) return;
  const next = rows[Math.min(rows.length - 1, Math.max(0, index + (e.key === "ArrowDown" ? 1 : -1)))]!;
  e.preventDefault();
  e.stopPropagation();
  next.focus();
}

/** Focuses the column's checked level, or its first row. */
export function focusColumn(column: HTMLElement | null) {
  (column?.querySelector<HTMLElement>('[data-effort-row][aria-checked="true"]') ?? column?.querySelector<HTMLElement>("[data-effort-row]"))?.focus();
}

/**
 * The picker's middle column: the model's reasoning levels, then its other
 * select options as one row each that opens the choices beside the column.
 */
export function EffortColumn({
  model,
  layout,
  values,
  onChange,
}: {
  model: AgentModel | undefined;
  layout: OptionLayout;
  values: OptionValues;
  onChange: (id: string, value: string) => void;
}) {
  const { reasoning, menus } = layout;
  return (
    <>
      <div className="shrink-0 px-3">
        <div className="flex h-8.25 items-center gap-2 border-border border-b text-sm">
          <span className="shrink-0 whitespace-nowrap text-muted-foreground">{reasoning?.title ?? (menus.length > 0 ? tr("Options") : tr("Effort"))}</span>
          <span className="ms-auto min-w-0 truncate text-muted-foreground text-xs">{model && shortModelTitle(model)}</span>
        </div>
      </div>
      <div
        className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto overscroll-contain px-2 pt-1 pb-1.5"
        onKeyDownCapture={moveBetweenRows}
      >
        {reasoning ? (
          <Levels option={reasoning} value={valueOf(reasoning, values)} onPick={(v) => onChange(reasoning.id, v)} />
        ) : (
          menus.length === 0 && <p className="flex h-8 items-center px-2 text-muted-foreground text-sm">{tr("This model has no effort levels")}</p>
        )}
        {menus.length > 0 && (
          <div className={cn("flex flex-col gap-0.5", reasoning && "mt-1 border-border border-t pt-1")}>
            {menus.map((o) => (
              <OptionMenuRow key={o.id} option={o} value={valueOf(o, values)} onPick={(v) => onChange(o.id, v)} />
            ))}
          </div>
        )}
      </div>
    </>
  );
}

function Levels({ option, value, onPick }: { option: AgentOption; value: string; onPick: (v: string) => void }) {
  const choices = isBoolean(option)
    ? [
        { id: "true", title: tr("On"), description: "" },
        { id: "false", title: tr("Close"), description: "" },
      ]
    : option.choices;
  return (
    <div role="radiogroup" aria-label={option.title} className="flex flex-col gap-0.5">
      {choices.map((c) => (
        <Hint key={c.id} side="right" label={c.description}>
          <button
            type="button"
            role="radio"
            aria-checked={c.id === value}
            data-effort-row
            tabIndex={c.id === value ? 0 : -1}
            className={ROW}
            onClick={() => onPick(c.id)}
          >
            <span className="min-w-0 flex-1 truncate">{c.title}</span>
            {c.id === option.defaultValue && c.id !== value && <span className="text-muted-foreground/70 text-xs">{tr("Default")}</span>}
            {c.id === value && <CheckIcon className="size-3.5 shrink-0" />}
          </button>
        </Hint>
      ))}
    </div>
  );
}

function OptionMenuRow({ option, value, onPick }: { option: AgentOption; value: string; onPick: (v: string) => void }) {
  const [open, setOpen] = useState(false);
  return (
    // Not modal: a modal menu would cover the picker and eat the next click there.
    <Menu open={open} onOpenChange={setOpen} modal={false}>
      <MenuTrigger
        render={
          <button
            type="button"
            data-effort-row
            tabIndex={-1}
            className={cn(ROW, "h-auto py-1 data-popup-open:bg-foreground/[0.09]")}
            onKeyDown={(e) => {
              if (e.key !== "ArrowRight") return;
              e.preventDefault();
              e.stopPropagation();
              setOpen(true);
            }}
          />
        }
      >
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-muted-foreground text-xs">{option.title}</span>
          <span className="truncate">{choiceTitle(option, value)}</span>
        </span>
        <ChevronRightIcon className="-me-1 size-3.5 shrink-0 text-muted-foreground" />
      </MenuTrigger>
      <MenuPopup side="right" align="start" sideOffset={6} className="max-w-72">
        <MenuRadioGroup value={value} onValueChange={(v: string) => onPick(v)}>
          {option.choices.map((c) => (
            <MenuRadioItem key={c.id} value={c.id} closeOnClick>
              <span className="flex items-center gap-3">
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate">{c.title}</span>
                  {c.description && <span className="line-clamp-2 text-muted-foreground text-xs">{c.description}</span>}
                </span>
                {c.id === option.defaultValue && <span className="text-muted-foreground/70 text-xs">{tr("Default")}</span>}
              </span>
            </MenuRadioItem>
          ))}
        </MenuRadioGroup>
      </MenuPopup>
    </Menu>
  );
}
