// "IDE ↗", the Agents window's way into the IDE window (docs/ide.md §16.1),
// in the header of every page that belongs to a workspace.

import { Link } from "@tanstack/react-router";
import { ArrowUpRightIcon } from "lucide-react";

import { ideLink } from "~/components/ide/route";
import { Hint } from "~/components/ui/hint";
import { tr } from "~/lib/i18n";

const look =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-0.5 rounded-md px-2 text-muted-foreground text-xs outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring max-md:hidden";

/** The IDE window on the workspace, its agent panel showing session; the IDE window's welcome page without a workspace. */
export function IdeButton({ nodeId, workspace, session }: { nodeId?: string; workspace?: string; session?: string }) {
  const body = (
    <>
      IDE
      <ArrowUpRightIcon className="size-3.5 shrink-0" />
    </>
  );
  return (
    <Hint label={workspace ? tr("Open this workspace in an IDE window") : tr("Open IDE window")} side="bottom">
      {nodeId && workspace ? (
        <Link {...ideLink(nodeId, workspace, session)} className={look}>
          {body}
        </Link>
      ) : (
        <Link to="/ide" className={look}>
          {body}
        </Link>
      )}
    </Hint>
  );
}
