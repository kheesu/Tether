// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerModelEffort.tsx (ComposerPickerFooter).

import { TriangleAlertIcon, WorkflowIcon, ZapIcon } from "lucide-react";
import type { ReactNode } from "react";

import type { AgentOption } from "@trizano/proto/node/v1/agent";

import { Segmented, SegmentedItem } from "~/components/ui/segmented";
import { Switch } from "~/components/ui/switch";
import { isBoolean, isFast, valueOf, type OptionLayout, type OptionValues } from "~/lib/agentOptions";

import { Hint } from "~/components/ui/hint";
import { tr } from "~/lib/i18n";

/** The picker's footer: speed, other switches, thinking and the agent's warning, each one click away. */
export function PickerFooter({
  layout,
  values,
  warning,
  action,
  onChange,
}: {
  layout: OptionLayout;
  values: OptionValues;
  warning: string;
  action?: ReactNode;
  onChange: (id: string, value: string) => void;
}) {
  const { speed, toggles, switches } = layout;
  if (!speed && toggles.length === 0 && switches.length === 0 && !warning && !action) return null;
  return (
    <div className="flex flex-wrap items-center gap-2 border-border border-t bg-foreground/[0.03] px-3 py-2">
      {speed && <Speed option={speed} value={valueOf(speed, values)} onPick={(v) => onChange(speed.id, v)} />}
      {toggles.map((o) => (
        <div key={o.id} className="inline-flex rounded-lg bg-foreground/[0.06] p-0.5">
          <Hint label={o.description}>
            <SegmentedItem pressed={valueOf(o, values) === "true"} onPressedChange={(on) => onChange(o.id, String(on))}>
              <WorkflowIcon className="size-3" />
              {o.title}
            </SegmentedItem>
          </Hint>
        </div>
      ))}
      {switches.map((o) => (
        <Hint key={o.id} label={o.restarts ? tr("After switching, the agent restarts on the next send") : o.description}>
          <label className="flex h-7 cursor-pointer items-center gap-2 px-1 text-muted-foreground text-xs">
            {o.title}
            <Switch checked={valueOf(o, values) === "true"} onCheckedChange={(on) => onChange(o.id, String(on))} />
          </label>
        </Hint>
      ))}
      {warning && (
        <span className="ms-auto flex min-w-0 items-start gap-1 text-warning-foreground text-xs">
          <TriangleAlertIcon className="mt-px size-3.5 shrink-0" />
          <span className="line-clamp-3 select-text break-words" title={warning}>
            {warning}
          </span>
        </span>
      )}
      {action && <div className={warning ? "shrink-0" : "ms-auto shrink-0"}>{action}</div>}
    </div>
  );
}

function Speed({ option, value, onPick }: { option: AgentOption; value: string; onPick: (v: string) => void }) {
  const choices = isBoolean(option)
    ? [
        { id: "false", title: "Standard", description: "" },
        { id: "true", title: "Fast", description: option.description },
      ]
    : option.choices;
  return (
    <Segmented aria-label={option.title} value={value} onValueChange={onPick}>
      {choices.map((c) => (
        <Hint key={c.id} label={c.description}>
          <SegmentedItem value={c.id}>
            {isFast(option, c.id) && <ZapIcon className="size-3 fill-current" />}
            {c.title}
          </SegmentedItem>
        </Hint>
      ))}
    </Segmented>
  );
}
