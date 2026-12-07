import { BotIcon, PencilRulerIcon } from "lucide-react";

import type { Agent } from "@trizano/proto/node/v1/agent";

import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { cn } from "~/lib/utils";

import { Hint } from "~/components/ui/hint";
import { tr } from "~/lib/i18n";

/** Plan first or act: a second axis beside the permission mode, for agents that plan. */
export function PlanToggle({
  agent,
  value,
  onChange,
  busy,
}: {
  agent: Agent;
  value: boolean;
  onChange: (plan: boolean) => void;
  busy?: boolean;
}) {
  if (!agent.supportsPlan) return null;
  const Icon = value ? PencilRulerIcon : BotIcon;
  return (
    <Hint label={value ? tr("Plan mode: plan first, change only after confirmation") : tr("Act mode: makes changes directly; click for plan mode")}>
      <Button
        variant="ghost"
        size="chip"
        aria-label={tr("Plan mode")}
        aria-pressed={value}
        onClick={() => onChange(!value)}
        className={cn(value ? "bg-accent-selected text-foreground hover:bg-accent-selected" : "text-muted-foreground")}
      >
        <Icon className="size-4" />
        {/* The first label a narrow composer footer gives up; the tooltip still says which. */}
        <span className="@max-[36rem]/composer-footer:hidden">{value ? tr("Plan") : tr("Run it")}</span>
        {busy && <Spinner className="size-3" />}
      </Button>
    </Hint>
  );
}
