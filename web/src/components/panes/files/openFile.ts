// Opening a path an agent mentioned: a workspace file in the files pane's
// tree, any other file the node lets this device read as a read-only tab,
// and one it cannot read with a way out: copy the path or open it in the
// editor.

import { ConnectError } from "@connectrpc/connect";

import type { Node } from "@trizano/proto/hub/v1/node";
import type { Session } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { fileTarget, holdExternal } from "~/components/panes/files/files";
import { copyText } from "~/components/session/SessionActions";
import { editorOf, openIn } from "~/lib/openIn";
import { getSetting } from "~/lib/settings";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey } from "~/state/panes";
import { toast, type ToastAction } from "~/state/toast";
import { tr } from "~/lib/i18n";

export interface FileOpener {
  nodeId: string;
  node: Node;
  session: Session;
  workspace: Workspace;
  /** The panes the file opens in. */
  scope: string;
  /** Whether this device has an editor to hand the file to. */
  canOpenIn: boolean;
}

/** The path with "~" as the node user's home directory, as editors want it. */
function absolute(node: Node, path: string): string {
  const home = node.info?.homeDir;
  return path.startsWith("~/") && home ? `${home}${path.slice(1)}` : path;
}

export async function openSessionFile(at: FileOpener, path: string, line?: number) {
  const key = wsKey(at.nodeId, at.session.workspace);
  const target = fileTarget(at.workspace, at.session.worktreePath, path);
  if (target.kind === "workspace") {
    // The workspace itself is no file: it opens as the tree, without a tab.
    if (target.path === "") panes.open(at.scope, "files");
    else panes.openFile(at.scope, key, target.path, line);
    return;
  }
  try {
    holdExternal(at.nodeId, target.path, await nodeApi(at.nodeId).files.readExternalFile({ path: target.path }));
    panes.openFile(at.scope, key, target.path, line);
  } catch (err) {
    const full = absolute(at.node, target.path);
    const editor = editorOf(getSetting("editor"));
    const actions: ToastAction[] = [{ label: tr("Copy path"), run: () => void copyText(full, tr("Path copied")) }];
    if (at.canOpenIn) actions.push({ label: tr("Open in {0}", editor.title), run: () => openIn(editor.id, at.node, full, { line }) });
    toast(tr("Can't preview this file"), `${full}\n${ConnectError.from(err).rawMessage}`, { tone: "warning", actions, duration: 10_000 });
  }
}
