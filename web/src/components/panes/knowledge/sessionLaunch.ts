// Helpers for sending a project todo or launching a plan implementation into
// the current session, a new session, or a new git worktree session.

import type { Plan } from "@trizano/proto/node/v1/knowledge";
import { SendMode, SessionState, type Session } from "@trizano/proto/node/v1/session";

import { prefsOf, resolvePrefs } from "~/lib/prefs";
import { parseJSON, readText } from "~/lib/safeStorage";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { putSession } from "~/state/sync";
import { attempt, toast } from "~/state/toast";

import { makeWorktreeBranch } from "./logic";
import { tr } from "~/lib/i18n";

function readNodePrefs(nodeId: string) {
  const raw = readText(`trizano:new-session:${nodeId}`);
  return raw === null ? undefined : parseJSON(raw, prefsOf);
}

/** Sends text to an existing session (queued while running, normal while idle). */
export async function sendToCurrentSession(nodeId: string, session: Session, text: string): Promise<boolean> {
  const mode = session.state === SessionState.RUNNING ? SendMode.QUEUE : SendMode.UNSPECIFIED;
  const res = await attempt(tr("Couldn't send"), () =>
    nodeApi(nodeId).sessions.sendMessage({ session: session.name, text, mode }),
  );
  if (!res) return false;
  toast(mode === SendMode.QUEUE ? tr("Queued in the current session") : tr("Sent to the current session"), undefined, { tone: "success", duration: 2200 });
  return true;
}

/** Creates a new session (optionally in a fresh git worktree) using the node's remembered agent prefs. */
export async function createKnowledgeSession(
  nodeId: string,
  workspace: string,
  text: string,
  opts: { worktreePrefix?: "todo" | "plan"; worktreeTitle?: string } = {},
): Promise<Session | undefined> {
  const agents = useAppStore.getState().nodes[nodeId]?.agents ?? [];
  const choice = resolvePrefs(readNodePrefs(nodeId), agents);
  if (!choice) {
    toast(tr("Couldn't create the session"), tr("No agents available on this machine"), { tone: "error" });
    return undefined;
  }
  const worktreeBranch = opts.worktreePrefix
    ? makeWorktreeBranch(opts.worktreePrefix, opts.worktreeTitle ?? text)
    : undefined;
  const res = await attempt(worktreeBranch ? tr("Couldn't create the worktree session") : tr("Couldn't create the session"), () =>
    nodeApi(nodeId).sessions.createSession({
      workspace,
      ...choice,
      text,
      ...(worktreeBranch ? { worktreeBranch } : {}),
    }),
  );
  if (!res?.session) return undefined;
  putSession(nodeId, res.session);
  return res.session;
}

export function implementPlanPrompt(plan: Plan): string {
  return tr("Carry out the plan in `{0}` ({1}). After each step, tick its checkbox in the file's `## Steps` section.", plan.path, plan.title);
}

export function improvePlanPrompt(plan: Plan): string {
  return tr("Review and improve the plan in `{0}` ({1}): add missing steps or edge cases, and update the plan file directly.", plan.path, plan.title);
}
