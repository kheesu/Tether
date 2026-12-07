// Bottom shimmering status line of a running turn: thinking, planning next moves, or waiting for subagents.

import type { WorkingPhase } from "~/lib/workLog";
import { tr } from "~/lib/i18n";

const LABELS: Record<WorkingPhase, string> = {
  thinking: tr("Thinking"),
  planning: tr("Planning the next step"),
  "waiting-subagent": tr("Waiting for subagents"),
};

export function WorkingRow({ phase }: { phase: WorkingPhase }) {
  return (
    <div role="status" className="py-0.5 text-sm leading-6">
      <span className="shimmer-text">{LABELS[phase]}</span>
    </div>
  );
}
