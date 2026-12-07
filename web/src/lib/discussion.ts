import type { Agent } from "@trizano/proto/node/v1/agent";
import { DiscussionEntryKind, DiscussionVoteStatus, type DiscussionEntry } from "@trizano/proto/node/v1/item";
import type { DiscussionMode, DiscussionRole, Session } from "@trizano/proto/node/v1/session";
import { tr } from "~/lib/i18n";

export const DISCUSSION_AGENT_ID = "discussion";

export const WORKSPACE_MANIFEST_PATH = ".trizano/discussion-modes.json";

export function buildAuthorModePrompt(description: string): string {
  return tr("First run `\"$TRIZANO_CLI\" discuss modes --guide` to learn the format, then add a discussion mode under `.trizano/`: {0}. When done, run `\"$TRIZANO_CLI\" discuss modes --check` and `\"$TRIZANO_CLI\" discuss modes --dry-run <id>` until both pass.", description);
}

/** Resolves a workspace mode's manifest-relative script path to a workspace-relative path. */
export function workspaceModeScriptPath(script: string): string {
  const parts = [".trizano"];
  for (const seg of script.replaceAll("\\", "/").split("/")) {
    if (seg === "..") parts.pop();
    else if (seg !== "." && seg !== "") parts.push(seg);
  }
  return parts.join("/");
}

/** Extracts line and column when an error message contains `<file>:<line>[:<col>]` referring to `activePath`. */
export function parseErrorLocation(errorText: string, activePath: string): { line: number; column: number } | null {
  const re = /([^\s:'"()：]+):(\d+)(?::(\d+))?/g;
  for (const m of errorText.matchAll(re)) {
    const ref = m[1]!.replaceAll("\\", "/");
    if (
      ref === activePath ||
      activePath.endsWith(`/${ref}`) ||
      workspaceModeScriptPath(ref) === activePath
    ) {
      return { line: Number(m[2]), column: m[3] ? Number(m[3]) : 1 };
    }
  }
  return null;
}

/** Picks the file (and optional line) to open in the IDE when repairing a broken workspace mode. */
export function brokenModeEditTarget(errorText: string): { file: string; line?: number } {
  const match = errorText.match(/([A-Za-z0-9_./-]+\.star):(\d+)(?::(\d+))?/);
  if (!match) return { file: WORKSPACE_MANIFEST_PATH };
  const ref = match[1]!.replaceAll("\\", "/");
  const file = ref.startsWith(".trizano/") ? ref : workspaceModeScriptPath(ref);
  return { file, line: Number(match[2]) };
}

const BUILTIN_FIELD_KEYS = new Set(["STANCE", "CONFIDENCE", "STATUS"]);

export function isDiscussionSession(session: Session | undefined): boolean {
  return session?.agent === DISCUSSION_AGENT_ID;
}

export function modeSourceLabel(source: string, overridesBuiltin = false): string {
  if (source === "workspace" && overridesBuiltin) return tr("Customized");
  switch (source) {
    case "builtin":
      return tr("Built-in");
    case "user":
      return tr("User");
    case "workspace":
      return tr("Repo");
    default:
      return source;
  }
}

export function modeHasEditableRole(mode: DiscussionMode): boolean {
  return mode.roles.some((r) => r.canEdit);
}

export function roleLabel(mode: DiscussionMode, roleId: string): string {
  const found = mode.roles.find((r) => r.id === roleId);
  return found?.label || roleId;
}

export function entryKindLabel(kind: DiscussionEntryKind): string {
  switch (kind) {
    case DiscussionEntryKind.BLIND:
      return tr("Independent blind answers");
    case DiscussionEntryKind.CROSS_EXAMINE:
      return tr("Cross-examination");
    case DiscussionEntryKind.VOTE:
      return tr("Vote");
    case DiscussionEntryKind.SYNTHESIS:
      return tr("Chair's summary");
    default:
      return tr("Speak");
  }
}

export function entryStageLabel(entry: DiscussionEntry): string {
  return entry.stageName || entryKindLabel(entry.kind);
}

/** Returns parsed output fields other than the three dedicated stance/confidence/status capsules. */
export function extraEntryFields(entry: DiscussionEntry): [string, string][] {
  return Object.entries(entry.fields)
    .filter(([k]) => !BUILTIN_FIELD_KEYS.has(k.toUpperCase()))
    .sort(([a], [b]) => a.localeCompare(b));
}

export function confidenceLabel(c: string): string {
  switch (c.toLowerCase()) {
    case "high":
      return tr("High confidence");
    case "medium":
      return tr("Medium confidence");
    case "low":
      return tr("Low confidence");
    default:
      return "";
  }
}

export function voteStatusLabel(status: DiscussionVoteStatus): string {
  switch (status) {
    case DiscussionVoteStatus.PASS:
      return "PASS";
    case DiscussionVoteStatus.BLOCKED:
      return tr("Blocked");
    default:
      return "";
  }
}

export function participantStateLabel(state: string): string {
  switch (state) {
    case "running":
      return tr("Analyzing");
    case "needs_input":
      return tr("Awaiting approval");
    case "stalled":
      return tr("May be stuck");
    case "done":
      return tr("Done");
    case "failed":
      return tr("Failed");
    case "skipped":
      return tr("Skipped");
    default:
      return state;
  }
}

export interface DraftParticipant {
  id: string;
  name: string;
  agent: string;
  model: string;
  role: string;
}

export interface DraftDiscussion {
  preset: string;
  title: string;
  maxRounds: number;
  chairId: string;
  participants: DraftParticipant[];
}

/** Builds the DiscussionConfig payload shared by CreateSession and PreviewDiscussion. */
export function toDiscussionConfig(draft: DraftDiscussion) {
  return {
    preset: draft.preset,
    maxRounds: draft.maxRounds,
    chairParticipantId: draft.chairId,
    participants: draft.participants.map((p) => ({
      id: p.id,
      name: p.name.trim(),
      agent: p.agent,
      model: p.model,
      role: p.role,
    })),
  };
}

export function minParticipantsForMode(mode: DiscussionMode): number {
  const sum = mode.roles.reduce((acc, r) => acc + r.minCount, 0);
  return Math.max(2, sum);
}

/** Sum of role maxCount limits, or null when any role has unlimited (0) capacity. */
export function maxParticipantsForMode(mode: DiscussionMode): number | null {
  if (mode.roles.some((r) => r.maxCount === 0)) return null;
  return mode.roles.reduce((acc, r) => acc + r.maxCount, 0);
}

/**
 * Picks the next default role in declaration order: fills every role's minCount first,
 * then assigns extras to the first role still under maxCount (0 means unlimited).
 */
export function pickDefaultRole(roles: readonly DiscussionRole[], counts: ReadonlyMap<string, number>): string {
  for (const r of roles) {
    if ((counts.get(r.id) ?? 0) < r.minCount) return r.id;
  }
  for (const r of roles) {
    if (r.maxCount === 0 || (counts.get(r.id) ?? 0) < r.maxCount) return r.id;
  }
  return roles[0]!.id;
}

export function validateDiscussionParticipants(
  mode: DiscussionMode,
  participants: readonly DraftParticipant[],
): string | null {
  if (participants.length < 2) return tr("Set up at least 2 available participants first");
  if (participants.some((p) => p.agent === "")) return tr("Choose an available agent for each participant");
  const counts = new Map<string, number>();
  for (const p of participants) counts.set(p.role, (counts.get(p.role) ?? 0) + 1);
  for (const r of mode.roles) {
    const cnt = counts.get(r.id) ?? 0;
    const label = r.label || r.id;
    if (cnt < r.minCount) return tr("\"{0}\" needs at least {1} participants (currently {2})", label, r.minCount, cnt);
    if (r.maxCount > 0 && cnt > r.maxCount) return tr("\"{0}\" allows at most {1} participants (currently {2})", label, r.maxCount, cnt);
  }
  return null;
}

export function defaultDiscussionForMode(mode: DiscussionMode, agents: readonly Agent[]): DraftDiscussion {
  const enabled = agents.filter((a) => a.unavailableReason === "");
  const minTotal = minParticipantsForMode(mode);
  const maxTotal = maxParticipantsForMode(mode);
  const desired = Math.max(minTotal, Math.min(enabled.length, 3));
  const count = maxTotal === null ? desired : Math.min(maxTotal, desired);

  const roleCounts = new Map<string, number>();
  const roles: string[] = [];
  for (let i = 0; i < count; i++) {
    const role = pickDefaultRole(mode.roles, roleCounts);
    roles.push(role);
    roleCounts.set(role, (roleCounts.get(role) ?? 0) + 1);
  }

  const nameSeen = new Map<string, number>();
  const participants: DraftParticipant[] = roles.map((role, i) => {
    const a = enabled[i % Math.max(enabled.length, 1)];
    const base = a?.title ?? a?.id ?? tr("Participant {0}", i + 1);
    const cnt = (nameSeen.get(base) ?? 0) + 1;
    nameSeen.set(base, cnt);
    return {
      id: `p${i + 1}`,
      name: cnt > 1 ? `${base} #${cnt}` : base,
      agent: a?.id ?? "",
      model: a?.defaultModel ?? "",
      role,
    };
  });

  const chairRoleIds = new Set(mode.roles.filter((r) => r.isChair).map((r) => r.id));
  const chair = participants.find((p) => chairRoleIds.has(p.role)) ?? participants[0];
  return {
    preset: mode.id,
    title: "",
    maxRounds: mode.defaults!.maxRounds,
    chairId: chair?.id ?? "p1",
    participants,
  };
}
