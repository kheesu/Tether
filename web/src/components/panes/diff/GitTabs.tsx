// The views of the Git pane, in the row under its column header.

import { panes, type GitTab } from "~/state/panes";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

const TABS: { tab: GitTab; label: string }[] = [
  { tab: "changes", label: tr("Modifications") },
  { tab: "worktrees", label: "Worktrees" },
  { tab: "graph", label: tr("Commit graph") },
];

export function GitTabs({ scope, tab }: { scope: string; tab: GitTab }) {
  return (
    <div role="tablist" aria-label={tr("Git view")} className="flex items-center gap-0.5">
      {TABS.map((t) => (
        <button
          key={t.tab}
          type="button"
          role="tab"
          aria-selected={t.tab === tab}
          onClick={() => panes.showGit(scope, t.tab)}
          className={cn(
            "h-7 cursor-pointer rounded-md px-2.5 text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring",
            t.tab === tab ? "bg-accent font-medium text-foreground" : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
          )}
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}
