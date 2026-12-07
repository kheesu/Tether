// What the IDE window's agent panel offers (docs/ide.md §16.3): the
// workspace's conversations for its title menu, and whom "新对话" starts with.

import type { Agent } from "@tether/proto/node/v1/agent";
import type { Session } from "@tether/proto/node/v1/session";

import { listed, sortSessions } from "~/components/sidebar/model";
import { isDiscussionSession } from "~/lib/discussion";
import { resolvePrefs, type NewSessionPrefs } from "~/lib/prefs";

/** The workspace's listed sessions, most recently active first; delegated children and discussion members stay out. */
export function workspaceSessions(sessions: Session[], workspace: string): Session[] {
  return sortSessions(
    sessions.filter((s) => listed(s) && s.workspace === workspace && !s.parent),
    "activity",
  );
}

/**
 * What a new conversation starts with: the agent, model and options of the
 * latest of sessions (sorted as workspaceSessions sorts them) that is no
 * discussion, as far as the agents still offer them; with none, the node's
 * new-session choices.
 */
export function newChatChoice(sessions: Session[], prefs: NewSessionPrefs | undefined, agents: Agent[]): NewSessionPrefs | undefined {
  const last = sessions.find((s) => !isDiscussionSession(s));
  return resolvePrefs(last ? { agent: last.agent, model: last.model, mode: last.mode, plan: last.plan, options: last.options } : prefs, agents);
}
