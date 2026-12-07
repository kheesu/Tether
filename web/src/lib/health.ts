import { ConnectError } from "@connectrpc/connect";
import { useEffect } from "react";
import { create } from "zustand";

import type { Node } from "@trizano/proto/hub/v1/node";
import type { NodeHealth, NodeHealthDetail } from "@trizano/proto/node/v1/system";

import { nodeApi } from "~/rpc/client";
import { tr } from "~/lib/i18n";

const POLL_MS = 30_000;
const MAX_HISTORY = 150;

interface HealthEntry {
  health?: NodeHealth;
  detail?: NodeHealthDetail;
  history: NodeHealth[];
  error?: string;
  streaming: boolean;
  updatedAt?: number;
}

const EMPTY_ENTRY: HealthEntry = { history: [], streaming: false };

const useHealthStore = create<Record<string, HealthEntry>>(() => ({}));

// --- 30s unary polling (used only by always-mounted sidebar NodeFolder) ---

const pollers = new Map<string, { count: number; timer?: ReturnType<typeof setInterval>; loading: boolean }>();

async function pollNode(nodeId: string) {
  const entry = pollers.get(nodeId);
  if (!entry || entry.loading) return;
  // Skip unary poll while a live WatchHealth stream is already feeding this node.
  if (streams.has(nodeId)) return;
  const rpc = nodeApi(nodeId).system?.getHealth;
  if (!rpc) return;
  entry.loading = true;
  try {
    const res = await rpc({});
    if (res.health) {
      useHealthStore.setState((s) => ({
        [nodeId]: {
          ...(s[nodeId] ?? EMPTY_ENTRY),
          health: res.health,
          updatedAt: Date.now(),
        },
      }));
    }
  } catch {
    // Sidebar tooltip omits telemetry if GetHealth is unavailable.
  } finally {
    entry.loading = false;
  }
}

/** Lightweight 30s health polling for the sidebar; reuses active stream data when present. */
export function useNodeHealth(nodeId: string, online: boolean, fallback?: NodeHealth): NodeHealth | undefined {
  const health = useHealthStore((s) => s[nodeId]?.health);

  useEffect(() => {
    if (!online) return;
    let w = pollers.get(nodeId);
    if (!w) {
      w = { count: 0, loading: false };
      pollers.set(nodeId, w);
    }
    w.count++;
    if (w.count === 1) {
      void pollNode(nodeId);
      w.timer = setInterval(() => void pollNode(nodeId), POLL_MS);
    }
    return () => {
      const cur = pollers.get(nodeId);
      if (!cur) return;
      cur.count--;
      if (cur.count <= 0) {
        if (cur.timer) clearInterval(cur.timer);
        pollers.delete(nodeId);
      }
    };
  }, [nodeId, online]);

  return health ?? fallback;
}

// --- Reference-counted WatchHealth stream (used by /machines overview & detail) ---

interface StreamWatcher {
  light: number;
  detail: number;
  runningDetail: boolean | null;
  abort?: AbortController;
  gen: number;
}

const streams = new Map<string, StreamWatcher>();

function syncStream(nodeId: string) {
  const w = streams.get(nodeId);
  if (!w) return;
  const total = w.light + w.detail;
  if (total <= 0) {
    w.abort?.abort();
    streams.delete(nodeId);
    useHealthStore.setState((s) => {
      const cur = s[nodeId];
      if (!cur) return s;
      return { [nodeId]: { ...cur, streaming: false } };
    });
    return;
  }
  const wantDetail = w.detail > 0;
  if (w.runningDetail === wantDetail && w.abort && !w.abort.signal.aborted) return;

  w.abort?.abort();
  const ac = new AbortController();
  w.abort = ac;
  w.runningDetail = wantDetail;
  const gen = ++w.gen;

  useHealthStore.setState((s) => ({
    [nodeId]: {
      ...(s[nodeId] ?? EMPTY_ENTRY),
      error: undefined,
      streaming: true,
    },
  }));

  void (async () => {
    try {
      const iter = nodeApi(nodeId).system.watchHealth({ detail: wantDetail }, { signal: ac.signal });
      for await (const msg of iter) {
        if (ac.signal.aborted) break;
        useHealthStore.setState((s) => {
          const prev = s[nodeId] ?? EMPTY_ENTRY;
          const nextHistory =
            msg.history.length > 0
              ? msg.history.slice(-MAX_HISTORY)
              : msg.health
                ? [...prev.history, msg.health].slice(-MAX_HISTORY)
                : prev.history;
          return {
            [nodeId]: {
              health: msg.health ?? prev.health,
              detail: wantDetail ? (msg.detail ?? prev.detail) : prev.detail,
              history: nextHistory,
              error: undefined,
              streaming: true,
              updatedAt: Date.now(),
            },
          };
        });
      }
    } catch (err) {
      if (ac.signal.aborted) return;
      const cur = streams.get(nodeId);
      if (!cur || cur.gen !== gen) return;
      const cErr = ConnectError.from(err);
      useHealthStore.setState((s) => ({
        [nodeId]: {
          ...(s[nodeId] ?? EMPTY_ENTRY),
          error: cErr.rawMessage || cErr.message,
          streaming: false,
        },
      }));
    }
  })();
}

/**
 * Subscribes to WatchHealth for a node while mounted and online.
 * Surfaces Connect errors (e.g. Unimplemented on older node builds) without silent fallback.
 */
export function useNodeHealthStream(nodeId: string, online: boolean, detail: boolean): HealthEntry {
  const entry = useHealthStore((s) => s[nodeId] ?? EMPTY_ENTRY);

  useEffect(() => {
    if (!online) return;
    let w = streams.get(nodeId);
    if (!w) {
      w = { light: 0, detail: 0, runningDetail: null, gen: 0 };
      streams.set(nodeId, w);
    }
    if (detail) w.detail++;
    else w.light++;
    syncStream(nodeId);

    return () => {
      const cur = streams.get(nodeId);
      if (!cur) return;
      if (detail) cur.detail--;
      else cur.light--;
      syncStream(nodeId);
    };
  }, [nodeId, online, detail]);

  return entry;
}

// --- Formatting helpers ---

export function percentOf(used: bigint, total: bigint): number {
  if (total <= 0n) return 0;
  return Math.min(100, Math.max(0, Math.round((Number(used) / Number(total)) * 100)));
}

export function exactPercentOf(used: bigint, total: bigint): number {
  if (total <= 0n) return 0;
  return Math.min(100, Math.max(0, (Number(used) / Number(total)) * 100));
}

export function formatUptime(seconds: bigint): string {
  const s = Number(seconds);
  if (s <= 0) return "—";
  const days = Math.floor(s / 86400);
  const hours = Math.floor((s % 86400) / 3600);
  const mins = Math.floor((s % 3600) / 60);
  if (days > 0) return tr("{0}d {1}h", days, hours);
  if (hours > 0) return tr("{0}h {1}m", hours, mins);
  return tr("{0} min", Math.max(1, mins));
}

/** Compact Moshi-style uptime: "21d 22h 39m". */
export function formatCompactUptime(seconds: bigint): string {
  const s = Number(seconds);
  if (s <= 0) return "—";
  const days = Math.floor(s / 86400);
  const hours = Math.floor((s % 86400) / 3600);
  const mins = Math.floor((s % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h ${mins}m`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${Math.max(1, mins)}m`;
}

const BIN_UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

/** Telemetry-only IEC binary size formatter: "4.3 GiB", "562 MiB", "226 GiB". */
export function formatBinaryBytes(n: number | bigint): string {
  let v = Number(n);
  if (!Number.isFinite(v) || v <= 0) return "0 B";
  let unit = 0;
  while (v >= 1024 && unit < BIN_UNITS.length - 1) {
    v /= 1024;
    unit++;
  }
  if (unit === 0) return `${Math.round(v)} B`;
  const text = v >= 100 ? Math.round(v).toString() : v >= 10 ? (+v.toFixed(1)).toString() : (+v.toFixed(1)).toString();
  return `${text} ${BIN_UNITS[unit]}`;
}

/** Telemetry-only IEC binary throughput formatter: "88.2 KiB/s", "1.4 MiB/s". */
export function formatBinaryRate(bytesPerSec: number): string {
  if (!Number.isFinite(bytesPerSec) || bytesPerSec <= 0) return "0 B/s";
  return `${formatBinaryBytes(bytesPerSec)}/s`;
}

/** " · 负载 0.42", or nothing for a Windows machine, which keeps no load average. */
export function loadNote(node: Node, health: NodeHealth): string {
  return node.info?.os === "windows" ? "" : tr(" · load {0}", health.load1m.toFixed(2));
}
