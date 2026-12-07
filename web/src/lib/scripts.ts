// Project scripts: commands kept with a workspace or in scripts.json manifests
// and run in a terminal of their own, after t3code's ProjectScriptsControl
// (MIT License, see web/LICENSE-t3code).

import { ConnectError } from "@connectrpc/connect";
import { BugIcon, FlaskConicalIcon, HammerIcon, ListChecksIcon, PlayIcon, Settings2Icon, type LucideIcon } from "lucide-react";

import { TerminalState } from "@trizano/proto/node/v1/terminal";
import { ScriptIcon, ScriptSource, type ProjectScript, type Workspace } from "@trizano/proto/node/v1/workspace";

import { editorModels } from "~/components/editor";
import { ideLayout } from "~/components/ide/layout";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey } from "~/state/panes";
import { useAppStore } from "~/state/store";
import { attempt, toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

export { useScripts } from "~/state/scripts";

export const SCRIPT_ICONS: Record<ScriptIcon, LucideIcon> = {
  [ScriptIcon.UNSPECIFIED]: PlayIcon,
  [ScriptIcon.TEST]: FlaskConicalIcon,
  [ScriptIcon.LINT]: ListChecksIcon,
  [ScriptIcon.BUILD]: HammerIcon,
  [ScriptIcon.DEBUG]: BugIcon,
  [ScriptIcon.CONFIGURE]: Settings2Icon,
};

export const SCRIPT_ICON_TITLES: Record<ScriptIcon, string> = {
  [ScriptIcon.UNSPECIFIED]: tr("Play"),
  [ScriptIcon.TEST]: tr("Test"),
  [ScriptIcon.LINT]: tr("Check"),
  [ScriptIcon.BUILD]: tr("build"),
  [ScriptIcon.DEBUG]: tr("Debug"),
  [ScriptIcon.CONFIGURE]: tr("Configure"),
};

export const SCRIPT_SOURCE_LABELS: Partial<Record<ScriptSource, string>> = {
  [ScriptSource.REPOSITORY]: tr("Repo"),
  [ScriptSource.NODE]: tr("This machine"),
};

/** Scripts that apply to the whole workspace (no file extensions). */
export function workspaceScripts(scripts: readonly ProjectScript[]): ProjectScript[] {
  return scripts.filter((s) => s.extensions.length === 0);
}

/** Scripts whose extensions match path (case-insensitive, supports compound extensions like .test.ts). */
export function scriptsForFile(scripts: readonly ProjectScript[], path: string): ProjectScript[] {
  const name = path.slice(path.lastIndexOf("/") + 1).toLowerCase();
  return scripts.filter((s) =>
    s.extensions.some((ext) => {
      const e = ext.toLowerCase();
      return e.startsWith(".") && name.length > e.length && name.endsWith(e);
    }),
  );
}

export interface RunScriptOptions {
  file?: string;
  line?: number;
}

function showTerminal(scope: string, key: string, name: string) {
  if (panes.isIde(key)) {
    panes.setTerminal(key, name);
    ideLayout.set({ panel: true });
    return;
  }
  panes.openTerminal(scope, key, name);
}

/**
 * Runs script in a terminal pane, or the IDE window's bottom terminal panel.
 * For workspace commands, focuses an already running terminal of that script;
 * for file-bound runs, saves unsaved editor edits first and starts a fresh
 * terminal with file and line.
 */
export async function runScript(
  nodeId: string,
  scope: string,
  workspace: Workspace,
  script: ProjectScript,
  opts?: RunScriptOptions,
): Promise<void> {
  const key = wsKey(nodeId, workspace.name);
  if (opts?.file) {
    if (editorModels.dirtyPaths(key).includes(opts.file)) {
      try {
        await editorModels.save(key, opts.file);
      } catch (err) {
        toast(tr("Save failed"), ConnectError.from(err).rawMessage, { tone: "error" });
        return;
      }
      if (editorModels.dirtyPaths(key).includes(opts.file)) return;
    }
    const res = await attempt(tr("Couldn't run \"{0}\"", script.name), () =>
      nodeApi(nodeId).terminals.createTerminal({
        workspace: workspace.name,
        script: script.id,
        file: opts.file,
        line: opts.line ?? 0,
        docked: true,
      }),
    );
    if (res) showTerminal(scope, key, res.terminal!.name);
    return;
  }
  const running = Object.values(useAppStore.getState().nodes[nodeId]!.terminals).find(
    (t) => t.docked && t.workspace === workspace.name && t.script === script.id && t.state === TerminalState.RUNNING,
  );
  if (running) return showTerminal(scope, key, running.name);
  const res = await attempt(tr("Couldn't run \"{0}\"", script.name), () =>
    nodeApi(nodeId).terminals.createTerminal({ workspace: workspace.name, script: script.id, docked: true }),
  );
  if (res) showTerminal(scope, key, res.terminal!.name);
}
