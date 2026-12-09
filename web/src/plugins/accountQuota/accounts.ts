import { create } from "@bufbuild/protobuf";
import { timestampMs } from "@bufbuild/protobuf/wkt";

import { SessionState, type Session } from "@tether/proto/node/v1/session";
import {
  AgentRateLimitsSchema,
  RateLimitStatus,
  type AgentRateLimits,
  type RateLimitWindow,
} from "@tether/proto/node/v1/usage";

import { agentLabel, tightestWindow } from "~/lib/rateLimits";
import { sessionIdOf, type NodeData } from "~/state/store";

import {
  DEFAULT_ACCOUNT_QUOTA_CONFIG,
  machineOverrideKey,
  type AccountQuotaPluginConfig,
} from "./config";

const STALE_AFTER_MS = 72 * 3600_000;
/** Tolerance when comparing rolling window reset timestamps across machines. */
const RESET_TOLERANCE_MS = 90_000;

const AGENT_ORDER: Record<string, number> = { claude: 0, codex: 1, antigravity: 2 };

export type AccountMatchBasis = "manual" | "account-key" | "reset-window" | "agent-group" | "single";

export interface AccountSource {
  nodeId: string;
  nodeTitle: string;
  updatedAtMs: number;
  status: RateLimitStatus;
}

export interface AccountSession {
  id: string;
  name: string;
  title: string;
  nodeId: string;
  nodeTitle: string;
  workspaceTitle: string;
  agent: string;
  model: string;
  state: SessionState;
  attention: boolean;
  updatedAtMs: number;
}

export interface UnifiedAccount {
  /** Stable key independent of any single machine when deduplicated. */
  identityKey: string;
  agent: string;
  /** Human display title (custom alias, manual group, email, plan, or agent). */
  label: string;
  /** Underlying auto-detected label before any custom alias override. */
  defaultLabel: string;
  plan: string;
  limits: AgentRateLimits;
  updatedAtMs: number;
  matchBasis: AccountMatchBasis;
  sources: AccountSource[];
  sessions: AccountSession[];
  runningCount: number;
  attentionCount: number;
}

export type UnifiedNodeSlice = Pick<NodeData, "node" | "rateLimits" | "sessions" | "workspaces">;

interface Observation {
  nodeId: string;
  nodeTitle: string;
  agent: string;
  limits: AgentRateLimits;
  updatedAtMs: number;
  manualGroup: string;
  reportedKey: string;
  resets: Map<string, number>;
}

interface Cluster {
  agent: string;
  manualGroup: string;
  reportedKey: string;
  resets: Map<string, number>;
  observations: Observation[];
  matchedByReset: boolean;
  matchedByAgentGroup: boolean;
}

function agentRank(agent: string): number {
  return AGENT_ORDER[agent] ?? 99;
}

function windowResetKey(w: RateLimitWindow): string {
  return w.id || `${w.name}\0${w.windowMinutes}`;
}

function extractResets(windows: readonly RateLimitWindow[]): Map<string, number> {
  const resets = new Map<string, number>();
  for (const w of windows) {
    if (!w.resetTime) continue;
    const ms = timestampMs(w.resetTime);
    if (ms > 0) resets.set(windowResetKey(w), ms);
  }
  return resets;
}

function compareResets(a: Map<string, number>, b: Map<string, number>): { matches: number; conflicts: number } {
  let matches = 0;
  let conflicts = 0;
  for (const [k, tA] of a) {
    const tB = b.get(k);
    if (tB === undefined) continue;
    if (Math.abs(tA - tB) <= RESET_TOLERANCE_MS) matches++;
    else conflicts++;
  }
  return { matches, conflicts };
}

function mergeResetsInto(dst: Map<string, number>, src: Map<string, number>) {
  for (const [k, v] of src) {
    if (!dst.has(k)) dst.set(k, v);
  }
}

function observationScore(obs: Observation): number {
  // Prefer healthy OK/USAGE_BILLED over ERROR, and populated windows over empty.
  const healthy = obs.limits.status !== RateLimitStatus.ERROR ? 2 : 0;
  const hasWindows = obs.limits.windows.length > 0 ? 1 : 0;
  return healthy + hasWindows;
}

function mergeClusterWindows(observations: readonly Observation[], best: Observation): RateLimitWindow[] {
  if (best.limits.status === RateLimitStatus.USAGE_BILLED) return [];
  // Apply healthy observations from oldest to newest so fresher partial updates
  // (e.g. a passive five_hour event) update matching windows without dropping
  // other windows (e.g. seven_day) learned from another machine's full read.
  const ordered = [...observations]
    .filter((o) => o.limits.status === best.limits.status)
    .sort((a, b) => a.updatedAtMs - b.updatedAtMs);

  const merged: RateLimitWindow[] = [];
  const indexById = new Map<string, number>();
  for (const obs of ordered) {
    for (const w of obs.limits.windows) {
      const idx = indexById.get(w.id);
      if (idx === undefined) {
        indexById.set(w.id, merged.length);
        merged.push(w);
      } else {
        const prev = merged[idx]!;
        merged[idx] = {
          ...w,
          name: w.name || prev.name,
          windowMinutes: w.windowMinutes || prev.windowMinutes,
        };
      }
    }
  }
  return merged;
}

function pickBestLimits(observations: readonly Observation[]): { limits: AgentRateLimits; updatedAtMs: number } {
  let best = observations[0]!;
  for (let i = 1; i < observations.length; i++) {
    const cur = observations[i]!;
    const bestScore = observationScore(best);
    const curScore = observationScore(cur);
    if (curScore > bestScore || (curScore === bestScore && cur.updatedAtMs > best.updatedAtMs)) {
      best = cur;
    }
  }

  // Enrich missing metadata from any other observation in the same account cluster.
  let accountKey = best.limits.accountKey;
  let accountLabel = best.limits.accountLabel;
  let plan = best.limits.plan;
  let credits = best.limits.credits;
  for (const obs of observations) {
    if (!accountKey && obs.limits.accountKey) accountKey = obs.limits.accountKey;
    if (!accountLabel && obs.limits.accountLabel) accountLabel = obs.limits.accountLabel;
    if (!plan && obs.limits.plan) plan = obs.limits.plan;
    if (!credits && obs.limits.credits) credits = obs.limits.credits;
  }

  const limits = create(AgentRateLimitsSchema, {
    agent: best.limits.agent,
    accountKey,
    accountLabel,
    plan,
    status: best.limits.status,
    error: best.limits.error,
    windows: mergeClusterWindows(observations, best),
    ...(credits ? { credits } : {}),
    ...(best.limits.updateTime ? { updateTime: best.limits.updateTime } : {}),
  });
  return { limits, updatedAtMs: best.updatedAtMs };
}

function sortUnifiedAccounts(accounts: readonly UnifiedAccount[]): UnifiedAccount[] {
  return [...accounts].sort((a, b) => {
    const rank = agentRank(a.agent) - agentRank(b.agent);
    if (rank !== 0) return rank;
    const agent = a.agent.localeCompare(b.agent);
    if (agent !== 0) return agent;
    const label = a.label.localeCompare(b.label);
    if (label !== 0) return label;
    return a.identityKey.localeCompare(b.identityKey);
  });
}

function sessionTimestampMs(s: Session): number {
  if (s.updateTime) return timestampMs(s.updateTime);
  if (s.createTime) return timestampMs(s.createTime);
  return 0;
}

function sortSessions(sessions: readonly AccountSession[]): AccountSession[] {
  return [...sessions].sort((a, b) => {
    if (a.attention !== b.attention) return a.attention ? -1 : 1;
    const aRun = a.state === SessionState.RUNNING;
    const bRun = b.state === SessionState.RUNNING;
    if (aRun !== bRun) return aRun ? -1 : 1;
    if (a.updatedAtMs !== b.updatedAtMs) return b.updatedAtMs - a.updatedAtMs;
    return a.title.localeCompare(b.title);
  });
}

/**
 * Resolves machine-independent accounts across all nodes and attaches every
 * active (non-archived) session to the account it belongs to.
 */
export function resolveUnifiedAccounts(
  nodes: Record<string, UnifiedNodeSlice>,
  nodeOrder: readonly string[],
  config: AccountQuotaPluginConfig = DEFAULT_ACCOUNT_QUOTA_CONFIG,
  nowMs = Date.now(),
): UnifiedAccount[] {
  // 1. Collect non-stale observations grouped by agent.
  const byAgent = new Map<string, Observation[]>();
  for (const nodeId of nodeOrder) {
    const data = nodes[nodeId];
    if (!data) continue;
    const nodeTitle = data.node.title || nodeId;
    for (const limits of Object.values(data.rateLimits)) {
      const updatedAtMs = limits.updateTime ? timestampMs(limits.updateTime) : 0;
      if (updatedAtMs > 0 && nowMs - updatedAtMs > STALE_AFTER_MS) continue;
      const manualGroup = (config.machineOverrides[machineOverrideKey(nodeId, limits.agent)] ?? "").trim();
      const reportedKey = limits.accountKey.trim().toLowerCase();
      const obs: Observation = {
        nodeId,
        nodeTitle,
        agent: limits.agent,
        limits,
        updatedAtMs,
        manualGroup,
        reportedKey,
        resets: extractResets(limits.windows),
      };
      const list = byAgent.get(limits.agent);
      if (list) list.push(obs);
      else byAgent.set(limits.agent, [obs]);
    }
  }

  // 2. Cluster observations per agent in four deterministic priority passes:
  //    (1) manual overrides -> (2) reported accountKey -> (3) unidentified with active resets -> (4) unidentified without resets.
  const allClusters: Cluster[] = [];
  const nodeAgentToCluster = new Map<string, Cluster>();
  const manualClustersByKey = new Map<string, Cluster>();
  const clustersByAgent = new Map<string, Cluster[]>();

  for (const [agent, obsList] of byAgent) {
    const clusters: Cluster[] = [];
    const manualPass = obsList.filter((o) => o.manualGroup !== "");
    const keyedPass = obsList.filter((o) => o.manualGroup === "" && o.reportedKey !== "");
    const resetPass = obsList.filter((o) => o.manualGroup === "" && o.reportedKey === "" && o.resets.size > 0);
    const barePass = obsList.filter((o) => o.manualGroup === "" && o.reportedKey === "" && o.resets.size === 0);

    const addCluster = (obs: Observation): Cluster => {
      const c: Cluster = {
        agent,
        manualGroup: obs.manualGroup,
        reportedKey: obs.reportedKey,
        resets: new Map(obs.resets),
        observations: [obs],
        matchedByReset: false,
        matchedByAgentGroup: false,
      };
      clusters.push(c);
      allClusters.push(c);
      nodeAgentToCluster.set(`${obs.nodeId}\0${agent}`, c);
      if (obs.manualGroup) {
        manualClustersByKey.set(`${agent}\0${obs.manualGroup.toLowerCase()}`, c);
      }
      return c;
    };

    const joinCluster = (c: Cluster, obs: Observation) => {
      c.observations.push(obs);
      mergeResetsInto(c.resets, obs.resets);
      if (!c.reportedKey && obs.reportedKey) c.reportedKey = obs.reportedKey;
      nodeAgentToCluster.set(`${obs.nodeId}\0${agent}`, c);
    };

    // Pass 1: manual overrides.
    for (const obs of manualPass) {
      const existing = manualClustersByKey.get(`${agent}\0${obs.manualGroup.toLowerCase()}`);
      if (existing) joinCluster(existing, obs);
      else addCluster(obs);
    }

    // Pass 2: explicit reported accountKey (e.g. Claude & Codex email).
    for (const obs of keyedPass) {
      const existing = clusters.find((c) => !c.manualGroup && c.reportedKey === obs.reportedKey);
      if (existing) joinCluster(existing, obs);
      else addCluster(obs);
    }

    // Pass 3: unidentified observations that have active window reset timestamps.
    for (const obs of resetPass) {
      let bestCluster: Cluster | undefined;
      let bestMatches = 0;
      for (const c of clusters) {
        if (c.manualGroup) continue;
        const { matches, conflicts } = compareResets(obs.resets, c.resets);
        if (conflicts === 0 && matches > bestMatches) {
          bestMatches = matches;
          bestCluster = c;
        }
      }
      if (bestCluster) {
        bestCluster.matchedByReset = true;
        joinCluster(bestCluster, obs);
        continue;
      }

      if (config.mergeUnidentifiedByAgent) {
        const candidates = clusters.filter((c) => {
          if (c.manualGroup || c.reportedKey !== "") return false;
          return compareResets(obs.resets, c.resets).conflicts === 0;
        });
        if (candidates.length === 1) {
          candidates[0]!.matchedByAgentGroup = true;
          joinCluster(candidates[0]!, obs);
          continue;
        }
      }
      addCluster(obs);
    }

    // Pass 4: unidentified observations without any active reset timestamps (e.g. 100% unused or ERROR).
    for (const obs of barePass) {
      if (config.mergeUnidentifiedByAgent) {
        const unidentified = clusters.filter((c) => !c.manualGroup && c.reportedKey === "");
        if (unidentified.length === 1) {
          unidentified[0]!.matchedByAgentGroup = true;
          joinCluster(unidentified[0]!, obs);
          continue;
        }
      }
      addCluster(obs);
    }

    clustersByAgent.set(agent, clusters);
  }

  // 3. Build UnifiedAccount objects from clusters.
  const clusterToAccount = new Map<Cluster, UnifiedAccount>();
  const accounts: UnifiedAccount[] = [];

  for (const [agent, clusters] of clustersByAgent) {
    const unidentifiedClusters = clusters.filter((c) => !c.manualGroup && !c.reportedKey);
    let unidentifiedSeq = 0;

    for (const c of clusters) {
      const { limits, updatedAtMs } = pickBestLimits(c.observations);
      let identityKey: string;
      let defaultLabel: string;
      let matchBasis: AccountMatchBasis;

      if (c.manualGroup) {
        identityKey = `${agent}\0manual:${c.manualGroup.toLowerCase()}`;
        defaultLabel = c.manualGroup;
        matchBasis = "manual";
      } else if (c.reportedKey) {
        identityKey = `${agent}\0${c.reportedKey}`;
        defaultLabel = limits.accountLabel || c.reportedKey;
        matchBasis = c.observations.length > 1 ? "account-key" : "single";
      } else if (unidentifiedClusters.length === 1) {
        identityKey = `${agent}\0default`;
        defaultLabel = limits.accountLabel || agentLabel(agent);
        matchBasis = c.matchedByReset ? "reset-window" : c.matchedByAgentGroup ? "agent-group" : "single";
      } else {
        unidentifiedSeq++;
        const firstNode = [...c.observations.map((o) => o.nodeId)].sort()[0]!;
        identityKey = `${agent}\0cluster:${firstNode}`;
        const base = limits.accountLabel || agentLabel(agent);
        defaultLabel = `${base} #${unidentifiedSeq}`;
        matchBasis = c.matchedByReset ? "reset-window" : c.matchedByAgentGroup ? "agent-group" : "single";
      }

      const alias = (config.aliases[identityKey] ?? "").trim();
      const label = alias || defaultLabel;

      const sources: AccountSource[] = c.observations.map((o) => ({
        nodeId: o.nodeId,
        nodeTitle: o.nodeTitle,
        updatedAtMs: o.updatedAtMs,
        status: o.limits.status,
      }));

      const account: UnifiedAccount = {
        identityKey,
        agent,
        label,
        defaultLabel,
        plan: limits.plan,
        limits,
        updatedAtMs,
        matchBasis,
        sources,
        sessions: [],
        runningCount: 0,
        attentionCount: 0,
      };
      clusterToAccount.set(c, account);
      accounts.push(account);
    }
  }

  // 4. Attribute every active (non-archived) session to its account(s).
  const accountsByAgent = new Map<string, UnifiedAccount[]>();
  for (const acc of accounts) {
    const list = accountsByAgent.get(acc.agent);
    if (list) list.push(acc);
    else accountsByAgent.set(acc.agent, [acc]);
  }

  const resolveAccountFor = (nodeId: string, agent: string): UnifiedAccount | undefined => {
    const direct = nodeAgentToCluster.get(`${nodeId}\0${agent}`);
    if (direct) return clusterToAccount.get(direct);

    const override = (config.machineOverrides[machineOverrideKey(nodeId, agent)] ?? "").trim();
    if (override) {
      const manual = manualClustersByKey.get(`${agent}\0${override.toLowerCase()}`);
      if (manual) return clusterToAccount.get(manual);
    }

    // If a node has no quota snapshot yet for this agent, only attach its
    // sessions when there is unambiguously a single account for that agent.
    if (config.mergeUnidentifiedByAgent) {
      const candidates = accountsByAgent.get(agent);
      if (candidates && candidates.length === 1) return candidates[0];
    }
    return undefined;
  };

  for (const nodeId of nodeOrder) {
    const data = nodes[nodeId];
    if (!data) continue;
    const nodeTitle = data.node.title || nodeId;

    for (const session of Object.values(data.sessions)) {
      if (session.archiveTime) continue;

      const targets = new Set<UnifiedAccount>();
      if (session.agent === "discussion" && session.discussion?.participants.length) {
        for (const p of session.discussion.participants) {
          const acc = resolveAccountFor(p.nodeId || nodeId, p.agent);
          if (acc) targets.add(acc);
        }
      } else {
        const acc = resolveAccountFor(nodeId, session.agent);
        if (acc) targets.add(acc);
      }

      if (targets.size === 0) continue;

      const wsTitle = data.workspaces[session.workspace]?.title || "";
      const entry: AccountSession = {
        id: sessionIdOf(session.name),
        name: session.name,
        title: session.title || sessionIdOf(session.name),
        nodeId,
        nodeTitle,
        workspaceTitle: wsTitle,
        agent: session.agent,
        model: session.resolvedModel || session.model,
        state: session.state,
        attention: session.attention,
        updatedAtMs: sessionTimestampMs(session),
      };

      for (const acc of targets) {
        acc.sessions.push(entry);
        if (entry.state === SessionState.RUNNING) acc.runningCount++;
        if (entry.attention) acc.attentionCount++;
      }
    }
  }

  for (const acc of accounts) {
    acc.sessions = sortSessions(acc.sessions);
  }

  return sortUnifiedAccounts(accounts);
}

/**
 * Picks up to `limit` accounts for compact bars (sidebar footer & IDE status bar):
 * ignores USAGE_BILLED and windowless entries, picks tightest first, then restores
 * fixed display order so slots do not jump around.
 */
export function selectUnifiedBarAccounts(accounts: readonly UnifiedAccount[], limit = 2): UnifiedAccount[] {
  const eligible = accounts.filter(
    (a) => a.limits.status !== RateLimitStatus.USAGE_BILLED && a.limits.windows.length > 0,
  );
  const byTightness = [...eligible].sort((a, b) => {
    const diff = tightestWindow(b.limits.windows)!.usedPercent - tightestWindow(a.limits.windows)!.usedPercent;
    if (diff !== 0) return diff;
    return agentRank(a.agent) - agentRank(b.agent);
  });
  return sortUnifiedAccounts(byTightness.slice(0, limit));
}
