import type { ContextUsage } from "@trizano/proto/node/v1/session";
import { tr } from "~/lib/i18n";

export interface TelemetryParts {
  contextPct?: string;
  cacheHitPct?: string;
  tps?: string;
  cost?: string;
}

export function cacheHitPercent(ctx: ContextUsage): number | undefined {
  if (ctx.totalInputTokens <= 0n || ctx.cacheReadTokens <= 0n) return undefined;
  const cached = ctx.cacheReadTokens + ctx.cacheWriteTokens;
  const totalInput = cached > ctx.totalInputTokens ? ctx.totalInputTokens + cached : ctx.totalInputTokens;
  return Math.min(100, Math.round((Number(ctx.cacheReadTokens) / Number(totalInput)) * 100));
}

export function formatTps(tps: number): string {
  return `${tps >= 100 ? Math.round(tps) : tps.toFixed(1)} tok/s`;
}

export function formatUsd(usd: number): string {
  return usd < 0.01 ? `$${usd.toFixed(4)}` : `$${usd.toFixed(2)}`;
}

/** Derives concise telemetry parts from a session's ContextUsage. */
export function formatTelemetry(ctx: ContextUsage | undefined): TelemetryParts {
  if (!ctx) return {};
  const parts: TelemetryParts = {};
  if (ctx.windowTokens > 0n && ctx.usedTokens > 0n) {
    const pct = Math.min(100, Math.round((Number(ctx.usedTokens) / Number(ctx.windowTokens)) * 100));
    parts.contextPct = tr("Context {0}%", pct);
  }
  const hit = cacheHitPercent(ctx);
  if (hit !== undefined) parts.cacheHitPct = `CH ${hit}%`;
  if (ctx.lastTokensPerSec > 0) parts.tps = formatTps(ctx.lastTokensPerSec);
  if (ctx.costUsd > 0) parts.cost = formatUsd(ctx.costUsd);
  return parts;
}

/** Quiet single-line telemetry bar shown under the composer. */
export function TelemetryBar({ context }: { context: ContextUsage | undefined }) {
  const parts = formatTelemetry(context);
  const entries = [parts.contextPct, parts.cacheHitPct, parts.tps, parts.cost].filter(Boolean) as string[];
  if (entries.length === 0) return null;

  return (
    <div
      aria-label={tr("Session telemetry")}
      className="mt-1.5 flex flex-wrap items-center justify-center gap-x-2 gap-y-0.5 px-2 text-[11px] text-muted-foreground/80 tabular-nums"
    >
      {entries.map((entry, idx) => (
        <span key={entry} className="inline-flex items-center gap-2">
          {idx > 0 && <span aria-hidden className="text-muted-foreground/40">·</span>}
          <span>{entry}</span>
        </span>
      ))}
    </div>
  );
}
