import { FolderIcon, GitBranchIcon } from "lucide-react";
import { useMemo } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";

import { Popover, PopoverTrigger } from "~/components/ui/popover";
import { useGitStatus } from "~/lib/git";
import { editorOf, openIn, useCanOpenIn } from "~/lib/openIn";
import { parentDir } from "~/lib/paths";
import { runScript, SCRIPT_ICONS, useScripts, workspaceScripts } from "~/lib/scripts";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { panes } from "~/state/panes";
import { useNode } from "~/state/store";

import { BranchMenu } from "./BranchMenu";
import { ROW, Section, type ContextScope } from "./ContextPopover";
import { tr, trx } from "~/lib/i18n";

/** "/home/me/src" → "~/src" on a node whose home is /home/me; the home is unknown while the node is offline. */
function tildify(path: string, home: string | undefined): string {
  if (!home || !`${path}/`.startsWith(`${home}/`)) return path;
  return `~${path.slice(home.length)}`;
}

/** Node, workspace, git branch with divergence/diff stats, and quick workspace scripts. */
export function EnvironmentSection({ at }: { at: ContextScope }) {
  const node = useNode(at.nodeId)!;
  const workspace = node.workspaces[at.session.workspace]!;
  const editor = editorOf(useSetting("editor"));
  const canOpen = useCanOpenIn();
  const parent = parentDir(workspace.path);
  const online = node.node.state === NodeState.ONLINE;
  const { scripts: allScripts } = useScripts(at.nodeId, workspace.name);
  const scripts = useMemo(() => workspaceScripts(allScripts), [allScripts]);

  return (
    <Section title={tr("Environment")}>
      <button
        type="button"
        title={canOpen ? tr("Open in {0}", editor.title) : undefined}
        disabled={!canOpen}
        className={cn(ROW, "disabled:hover:bg-transparent")}
        onClick={() => {
          openIn(editor.id, node.node, workspace.path, { directory: true });
          at.close();
        }}
      >
        <span className={cn("size-1.5 shrink-0 rounded-full", online ? "bg-success" : "bg-muted-foreground/40")} />
        <span className="truncate text-foreground">{node.node.title}</span>
        <span className="ms-auto truncate text-[11px] text-muted-foreground">{tildify(workspace.path, node.node.info?.homeDir)}</span>
      </button>
      <button
        type="button"
        title={workspace.path}
        className={ROW}
        onClick={() => {
          panes.open(at.scope, "files");
          at.close();
        }}
      >
        <FolderIcon className="size-3.5 shrink-0 text-subtle" />
        <span className="truncate">
          {workspace.title} · {tildify(parent, node.node.info?.homeDir)}
        </span>
      </button>
      <BranchRow at={at} />
      {scripts.length > 0 && (
        <div className="flex flex-wrap gap-1.5 px-2 pt-1.5">
          {scripts.map((script) => {
            const Icon = SCRIPT_ICONS[script.icon];
            return (
              <button
                key={script.id}
                type="button"
                title={script.command}
                onClick={() => {
                  void runScript(at.nodeId, at.scope, workspace, script);
                  at.close();
                }}
                className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md border border-border bg-card px-2 text-foreground/85 text-[11px] transition-colors hover:bg-accent hover:text-foreground"
              >
                <Icon className="size-3 shrink-0 text-subtle" />
                <span>{script.name}</span>
              </button>
            );
          })}
        </div>
      )}
    </Section>
  );
}

function BranchRow({ at }: { at: ContextScope }) {
  const { status } = useGitStatus(at.nodeId, at.session.workspace, at.session.worktreePath);
  if (!status?.repository) return null;
  const hasDivergence = status.ahead > 0 || status.behind > 0;
  const hasChanges = status.files.length > 0;
  const hasLines = status.insertions > 0 || status.deletions > 0;

  return (
    <Popover>
      <PopoverTrigger className={ROW}>
        <GitBranchIcon className="size-3.5 shrink-0 text-subtle" />
        <span className="truncate">{status.branch || tr("Detached at {0}", status.head)}</span>
        <span className="ms-auto flex shrink-0 items-center gap-2 text-[11px] tabular-nums">
          {hasDivergence && (
            <span className="inline-flex items-center gap-1">
              {status.ahead > 0 && <span className="text-info-foreground">↑{status.ahead}</span>}
              {status.behind > 0 && <span className="text-warning-foreground">↓{status.behind}</span>}
            </span>
          )}
          {hasChanges &&
            (hasLines ? (
              <span className="inline-flex items-center gap-1">
                {status.insertions > 0 && <span className="text-diff-addition-foreground">+{status.insertions}</span>}
                {status.deletions > 0 && <span className="text-diff-deletion-foreground">−{status.deletions}</span>}
              </span>
            ) : (
              <span className="text-warning-foreground">{trx("{0} changes", status.files.length)}</span>
            ))}
        </span>
      </PopoverTrigger>
      <BranchMenu at={at} />
    </Popover>
  );
}
