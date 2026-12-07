// What a view of a session does with what its messages offer: answering the
// agent's prompts, opening the files it names, showing its images and running
// its commands, in the panes of paneScope. The session view uses its own
// panes; a side chat shows another session in the main one's panes.

import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback } from "react";

import { mediaUrl, relativeTo, resolveNodeMediaUrl } from "~/components/panes/files/files";
import { openSessionFile } from "~/components/panes/files/openFile";
import type { AnswerFn } from "~/components/session/composer/PendingPromptPanel";
import { useCanOpenIn } from "~/lib/openIn";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey, type TerminalCommandMode } from "~/state/panes";
import { useNode, useSession } from "~/state/store";
import { loadTimeline } from "~/state/sync";
import { toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

export function useSessionHandlers(nodeId: string, sessionName: string, paneScope: string) {
  const node = useNode(nodeId);
  const session = useSession(nodeId, sessionName);
  const workspace = session && node?.workspaces[session.workspace];
  const canOpenIn = useCanOpenIn();
  const worktree = session?.worktreePath ?? "";

  const onAnswer: AnswerFn = useCallback(
    async (item, option, answers, text) => {
      try {
        await nodeApi(nodeId).sessions.answerPrompt({
          session: sessionName,
          item: item.id,
          option,
          answers: answers?.map((answer) => ({ answer })),
          text,
        });
        return true;
      } catch (err) {
        const ce = ConnectError.from(err);
        if (ce.code === Code.FailedPrecondition || ce.code === Code.NotFound) {
          void loadTimeline(nodeId, sessionName);
          toast(tr("This request was already handled"), ce.rawMessage, { tone: "info", duration: 2500 });
          return true;
        }
        toast(tr("Couldn't respond"), ce.rawMessage, { tone: "error" });
        return false;
      }
    },
    [nodeId, sessionName],
  );

  // The views render before the session is known; nothing they show offers a file until it is.
  // A link to no path (as in "[x]()") opens nothing, rather than a tab without a name.
  const onOpenFile = useCallback(
    (path: string, line?: number) => {
      const trimmed = path.trim();
      if (!node || !session || !workspace || trimmed === "") return;
      void openSessionFile({ nodeId, node: node.node, session, workspace, scope: paneScope, canOpenIn }, trimmed, line);
    },
    [nodeId, node, session, workspace, paneScope, canOpenIn],
  );

  /** Images a session in a worktree names relative to it are the worktree's. */
  const resolveMediaUrl = useCallback(
    (path: string, opts?: { download?: boolean }) => {
      const trimmed = path.trim();
      if (worktree && !/^[a-z][a-z0-9+.-]*:/i.test(trimmed) && !trimmed.startsWith("/nodes/")) {
        const rel = relativeTo(worktree, trimmed);
        if (rel) return mediaUrl(nodeId, `${worktree}/${rel}`, opts);
      }
      return resolveNodeMediaUrl(nodeId, workspace, trimmed, opts);
    },
    [nodeId, workspace, worktree],
  );

  const onRunCommand = useCallback(
    (command: string, mode: TerminalCommandMode = "run") => {
      if (session) panes.runTerminalCommand(paneScope, wsKey(nodeId, session.workspace), command, mode);
    },
    [nodeId, paneScope, session],
  );

  return { onAnswer, onOpenFile, resolveMediaUrl, onRunCommand };
}
