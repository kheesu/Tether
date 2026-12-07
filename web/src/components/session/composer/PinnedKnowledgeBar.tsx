// Pinned workspace notes and plans attached to the current session, shown as
// removable capsules directly above the composer. Entries deleted from the
// workspace are hidden here even if still listed in Session.knowledgePins.

import { PinIcon, XIcon } from "lucide-react";

import type { Session } from "@trizano/proto/node/v1/session";

import { resolveVisiblePins } from "~/components/panes/knowledge/logic";
import { toggleSessionPin, useKnowledge } from "~/state/knowledge";
import { tr } from "~/lib/i18n";

export function PinnedKnowledgeBar({
  nodeId,
  session,
  onOpen,
}: {
  nodeId: string;
  session: Session;
  onOpen?: (kind: "note" | "plan", name: string) => void;
}) {
  const hasPins = session.knowledgePins.length > 0;
  const entry = useKnowledge(nodeId, session.workspace, hasPins);
  if (!hasPins) return null;

  const pins = resolveVisiblePins(session.knowledgePins, entry.notes, entry.plans);
  if (pins.length === 0) return null;

  return (
    <div className="mb-1.5 flex flex-wrap items-center gap-1.5" aria-label={tr("Project knowledge attached to this session")}>
      {pins.map((pin) => {
        const progress = pin.progress ? ` (${pin.progress.done}/${pin.progress.total})` : "";
        return (
          <span
            key={pin.name}
            className="inline-flex h-6 max-w-full items-center gap-1 rounded-full border border-border bg-card ps-2 pe-1 text-[11px] text-foreground/85"
          >
            <button
              type="button"
              onClick={() => onOpen?.(pin.kind, pin.name)}
              className="inline-flex min-w-0 cursor-pointer items-center gap-1 truncate outline-none hover:text-foreground focus-visible:underline"
              title={tr("{0}: {1}{2}", pin.kind === "note" ? tr("Notes") : tr("Plan"), pin.title, progress)}
            >
              <PinIcon className="size-3 shrink-0 text-muted-foreground" />
              <span className="shrink-0 text-muted-foreground">{pin.kind === "note" ? tr("Notes") : tr("Plan")}</span>
              <span className="truncate">{pin.title}</span>
              {progress && <span className="shrink-0 font-mono text-[10px] text-muted-foreground tabular-nums">{progress}</span>}
            </button>
            <button
              type="button"
              aria-label={tr("Remove {0} from this session", pin.title)}
              title={tr("Remove from this session")}
              onClick={() => void toggleSessionPin(nodeId, session, pin.name, false)}
              className="flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <XIcon className="size-3" />
            </button>
          </span>
        );
      })}
    </div>
  );
}
