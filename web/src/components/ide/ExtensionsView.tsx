// The IDE window's "扩展" sidebar view (docs/ide.md §17.3 S1-B): lists
// workspace (.trizano/scripts.json) and node (scripts.json) scripts with
// one-click execution and config editing, using collapsible sections structured
// for upcoming language server (S2-B) and agent capability (S4-B) groups.

import { Code, ConnectError } from "@connectrpc/connect";
import { ChevronDownIcon, ChevronRightIcon, FileCode2Icon, FilePlusIcon, PlayIcon, RefreshCwIcon } from "lucide-react";
import { useState, type ReactNode } from "react";

import { ScriptSource, type ProjectScript, type Workspace } from "@trizano/proto/node/v1/workspace";

import { editorModels } from "~/components/editor";
import { ViewButton, ViewHeader } from "~/components/ide/views";
import { filesView } from "~/components/panes/files/files";
import { isExternalPath } from "~/lib/paths";
import { runScript, SCRIPT_ICONS, scriptsForFile, useScripts } from "~/lib/scripts";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey } from "~/state/panes";
import { loadWorkspaceScripts, reloadWorkspaceScripts } from "~/state/scripts";
import { toast } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

const REPO_SCRIPTS_PATH = ".trizano/scripts.json";
const REPO_SCRIPTS_TEMPLATE = `${JSON.stringify(
  {
    scripts: [
      { id: "run-python", name: tr("Run Python"), command: "python3 ${file}", extensions: [".py"], icon: "play" },
      { id: "go-test", name: tr("Test current package"), command: "cd ${fileDirname} && go test ./...", extensions: [".go"], icon: "test" },
    ],
  },
  null,
  2,
)}\n`;

/** Collapsible group in the Extensions view, reused across scripts, LSP, and agent capabilities. */
export function ExtensionSection({
  title,
  count,
  defaultOpen = true,
  actions,
  children,
}: {
  title: string;
  count?: number;
  defaultOpen?: boolean;
  actions?: ReactNode;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section className="border-divider border-t first:border-t-0">
      <div className="flex h-7 items-center gap-0.5 pe-2 select-none">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 ps-2 font-semibold text-[11px] text-muted-foreground tracking-wide outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          {open ? <ChevronDownIcon className="size-3.5 shrink-0" /> : <ChevronRightIcon className="size-3.5 shrink-0" />}
          <span className="truncate">{title}</span>
          {count !== undefined && count > 0 && (
            <span className="shrink-0 rounded-full bg-muted px-1.5 font-normal text-[10px] text-muted-foreground tabular-nums">{count}</span>
          )}
        </button>
        {actions}
      </div>
      {open && <div className="px-2 pt-0.5 pb-2">{children}</div>}
    </section>
  );
}

export function ExtensionsView({
  scope,
  nodeId,
  workspace,
  active,
}: {
  scope: string;
  nodeId: string;
  workspace: Workspace;
  active: string | null;
}) {
  const key = wsKey(nodeId, workspace.name);
  const { scripts, error } = useScripts(nodeId, workspace.name);
  const repoScripts = scripts.filter((s) => s.source === ScriptSource.REPOSITORY);
  const nodeScripts = scripts.filter((s) => s.source === ScriptSource.NODE);

  const openRepoScripts = async () => {
    try {
      await nodeApi(nodeId).files.writeFile({
        workspace: workspace.name,
        path: REPO_SCRIPTS_PATH,
        text: REPO_SCRIPTS_TEMPLATE,
        expectedSha256: "",
      });
      filesView.refresh(key);
      reloadWorkspaceScripts(nodeId, workspace.name);
    } catch (err) {
      const e = ConnectError.from(err);
      if (e.code !== Code.FailedPrecondition) {
        toast(tr("Couldn't open the script config"), e.rawMessage, { tone: "error" });
        return;
      }
    }
    panes.showFile(key, REPO_SCRIPTS_PATH);
  };

  const run = (script: ProjectScript) => {
    const fileOpts =
      script.extensions.length > 0 && active && !isExternalPath(active) && scriptsForFile([script], active).length > 0
        ? { file: active, line: editorModels.cursorLine(key, active) }
        : undefined;
    void runScript(nodeId, scope, workspace, script, fileOpts);
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <ViewHeader title={tr("Extensions")}>
        <ViewButton label={tr("Refresh")} onClick={() => void loadWorkspaceScripts(nodeId, workspace.name)}>
          <RefreshCwIcon />
        </ViewButton>
      </ViewHeader>
      <div className="pane-scroll min-h-0 flex-1 overflow-y-auto">
        {error && (
          <div className="mx-3 mb-2 rounded-md border border-destructive/30 bg-destructive/8 px-2.5 py-2 text-destructive text-xs">
            <p className="break-all">{trx("Couldn't read the script list: {0}", error)}</p>
            <button
              type="button"
              onClick={() => void openRepoScripts()}
              className="mt-1.5 cursor-pointer font-medium underline underline-offset-2 hover:opacity-80"
            >{trx("Open {0}", REPO_SCRIPTS_PATH)}</button>
          </div>
        )}
        <ExtensionSection
          title={tr("Workspace scripts")}
          count={repoScripts.length}
          actions={
            <ViewButton
              label={repoScripts.length > 0 ? tr("Open {0}", REPO_SCRIPTS_PATH) : tr("Create {0}", REPO_SCRIPTS_PATH)}
              onClick={() => void openRepoScripts()}
            >
              {repoScripts.length > 0 ? <FileCode2Icon /> : <FilePlusIcon />}
            </ViewButton>
          }
        >
          {repoScripts.length > 0 ? (
            <ScriptList scripts={repoScripts} onRun={run} />
          ) : (
            <div className="flex flex-col items-start gap-2 px-2 py-1.5 text-muted-foreground text-xs">
              <p>{tr("No workspace scripts are defined in")}{" "}<code className="font-mono text-[11px]">{REPO_SCRIPTS_PATH}</code>{" "}{tr(" yet.")}</p>
              <button
                type="button"
                onClick={() => void openRepoScripts()}
                className="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-md border border-border bg-background px-2 text-foreground text-xs transition-colors hover:bg-accent"
              >
                <FilePlusIcon className="size-3.5" />{trx("Create {0}", REPO_SCRIPTS_PATH)}</button>
            </div>
          )}
        </ExtensionSection>
        <ExtensionSection title={tr("Machine scripts")} count={nodeScripts.length}>
          {nodeScripts.length > 0 ? (
            <ScriptList scripts={nodeScripts} onRun={run} />
          ) : (
            <p className="px-2 py-1.5 text-muted-foreground text-xs">{tr("Defined in the node root's")}{" "}<code className="font-mono text-[11px]">scripts.json</code>{" "}{tr(", and apply to every workspace on this node.")}</p>
          )}
        </ExtensionSection>
      </div>
    </div>
  );
}

function ScriptList({ scripts, onRun }: { scripts: ProjectScript[]; onRun: (script: ProjectScript) => void }) {
  return (
    <ul className="flex flex-col gap-0.5">
      {scripts.map((s) => {
        const Icon = SCRIPT_ICONS[s.icon];
        return (
          <li key={s.id}>
            <button
              type="button"
              title={s.command}
              onClick={() => onRun(s)}
              className="group flex w-full cursor-pointer items-start gap-2 rounded px-2 py-1.5 text-left outline-none hover:bg-accent focus-visible:bg-accent"
            >
              <Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground group-hover:text-foreground" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <span className="truncate text-[13px] text-foreground">{s.name}</span>
                  {s.extensions.length > 0 && (
                    <span className="shrink-0 rounded bg-muted px-1 font-mono text-[10px] text-muted-foreground">
                      {s.extensions.join(" ")}
                    </span>
                  )}
                </div>
                <p className="truncate font-mono text-[11px] text-muted-foreground">{s.command}</p>
              </div>
              <PlayIcon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100" />
            </button>
          </li>
        );
      })}
    </ul>
  );
}
