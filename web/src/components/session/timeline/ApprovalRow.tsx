import type { Item, Prompt } from "@trizano/proto/node/v1/item";

import { showPendingPrompt } from "~/components/session/composer/PendingPromptPanel";

import { WorkLine } from "./WorkLog";
import { tr, trx } from "~/lib/i18n";

/**
 * A tool approval the agent waits on. It is answered in one place only, the
 * card over the composer; here it marks where it came up, and leads there.
 */
export function ApprovalRow({ item, prompt }: { item: Item; prompt: Prompt }) {
  return (
    <button
      type="button"
      onClick={() => showPendingPrompt(item.id)}
      className="w-full cursor-pointer rounded-md py-0.5 text-left outline-none transition-colors hover:bg-foreground/[0.03] focus-visible:ring-2 focus-visible:ring-ring/70 focus-visible:ring-inset"
    >
      <WorkLine
        wrap
        label={<span className="text-foreground">{trx("Needs approval: {0}", prompt.title)}</span>}
        trailing={<span className="shrink-0 text-warning-foreground text-xs">{tr("Waiting for approval · confirm below")}</span>}
      />
    </button>
  );
}
