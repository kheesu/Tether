import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { BarChart3Icon, CoinsIcon, DownloadIcon, PlusIcon, RefreshCwIcon, SlidersHorizontalIcon, Trash2Icon } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { GetUsageSummaryResponse, ModelPrice, UsageBucket } from "@trizano/proto/hub/v1/usage";

import { AgentIcon } from "~/components/AgentIcon";
import { IdeButton } from "~/components/ide/IdeButton";
import { UsageRateLimitsSection } from "~/components/usage/RateLimits";
import { Button } from "~/components/ui/button";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogPopup, DialogTitle } from "~/components/ui/dialog";
import { SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { Spinner } from "~/components/ui/spinner";
import { useSidebarSwipe } from "~/hooks/useSwipeDrawers";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { cn } from "~/lib/utils";
import { hub } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt, toast } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

type RangeKey = "24h" | "7d" | "30d" | "all";

const RANGES: { key: RangeKey; label: string; ms?: number }[] = [
  { key: "24h", label: tr("24-hour"), ms: 24 * 3600_000 },
  { key: "7d", label: tr("7 days"), ms: 7 * 24 * 3600_000 },
  { key: "30d", label: tr("30 days"), ms: 30 * 24 * 3600_000 },
  { key: "all", label: tr("All") },
];

function formatTokens(n: bigint | number): string {
  const v = Number(n);
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(2)}M`;
  if (v >= 1_000) return `${(v / 1_000).toFixed(1)}k`;
  return String(v);
}

function formatUsd(v: number): string {
  if (v === 0) return "$0.00";
  if (v < 0.01) return `$${v.toFixed(4)}`;
  return `$${v.toFixed(2)}`;
}

/**
 * One RFC-4180 field. Text a spreadsheet would run as a formula (a leading
 * = + - @, tab or CR that is not a plain number) is prefixed with an
 * apostrophe so it opens as text.
 */
export function csvCell(v: string | number | bigint): string {
  let s = String(v);
  if (/^[=+\-@\t\r]/.test(s) && !Number.isFinite(Number(s))) s = `'${s}`;
  return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

/** The export's file name, dated in the local time zone the hub buckets days by. */
export function usageCsvName(range: RangeKey, now: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `trizano-usage-${range}-${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}.csv`;
}

/** A bar's length in percent of max: nothing for no activity, otherwise at least floor so it stays visible. */
export function barPercent(value: number, max: number, floor: number): number {
  return value > 0 ? Math.max(floor, Math.round((value / max) * 100)) : 0;
}

/** Exports aggregated usage buckets and daily trend rows to RFC-4180 CSV. */
export function usageToCsv(summary: GetUsageSummaryResponse): string {
  const lines: string[] = [
    [tr("Group by"), tr("ID"), tr("Name"), tr("Turns"), tr("Input tokens"), tr("Output tokens"), tr("Cache read tokens"), tr("Cache write tokens"), tr("Avg speed (tok/s)"), tr("Cost (USD)")].join(","),
  ];
  const pushBuckets = (dim: string, buckets: UsageBucket[]) => {
    for (const b of buckets) {
      lines.push(
        [
          dim,
          b.key,
          b.label,
          b.turns,
          b.inputTokens,
          b.outputTokens,
          b.cacheReadTokens,
          b.cacheWriteTokens,
          b.avgTokensPerSec.toFixed(1),
          b.costUsd.toFixed(6),
        ]
          .map(csvCell)
          .join(","),
      );
    }
  };
  pushBuckets("agent", summary.byAgent);
  pushBuckets("model", summary.byModel);
  pushBuckets("node", summary.byNode);
  for (const d of summary.byDay) {
    lines.push(
      ["day", d.date, d.date, d.turns, d.inputTokens, d.outputTokens, d.cacheReadTokens, 0, "", d.costUsd.toFixed(6)]
        .map(csvCell)
        .join(","),
    );
  }
  return lines.join("\n");
}

export function UsageView() {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const { open: sidebarOpen, isMobile } = useSidebar();
  const [page, setPage] = useState<HTMLDivElement | null>(null);
  useSidebarSwipe(page);
  const [range, setRange] = useState<RangeKey>("7d");
  const [nodeFilter, setNodeFilter] = useState("");
  const [agentFilter, setAgentFilter] = useState("");
  const [summary, setSummary] = useState<GetUsageSummaryResponse>();
  const [loading, setLoading] = useState(true);
  const [pricingOpen, setPricingOpen] = useState(false);
  const reqSeqRef = useRef(0);

  const knownAgents = useMemo(() => {
    const map = new Map<string, string>();
    for (const id of nodeOrder) {
      for (const a of nodes[id]?.agents ?? []) {
        if (!map.has(a.id)) map.set(a.id, a.title);
      }
    }
    return [...map.entries()];
  }, [nodes, nodeOrder]);

  const load = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    const chosen = RANGES.find((r) => r.key === range);
    const since = chosen?.ms ? timestampFromMs(Date.now() - chosen.ms) : undefined;
    const res = await attempt(tr("Couldn't load usage"), () =>
      hub.usage.getUsageSummary({
        ...(since ? { since } : {}),
        nodeId: nodeFilter,
        agent: agentFilter,
      }),
    );
    if (seq !== reqSeqRef.current) return;
    if (res) setSummary(res);
    setLoading(false);
  }, [range, nodeFilter, agentFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  const exportCsv = () => {
    if (!summary) return;
    const blob = new Blob([`\uFEFF${usageToCsv(summary)}`], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = usageCsvName(range, new Date());
    a.click();
    URL.revokeObjectURL(url);
    toast(tr("CSV exported"), a.download, { tone: "success", duration: 2500 });
  };

  const totalTokens = (summary?.totalInputTokens ?? 0n) + (summary?.totalOutputTokens ?? 0n);
  const maxDayCost = Math.max(...(summary?.byDay.map((d) => d.costUsd) ?? [0]), 0.0001);
  const maxDayTokens = Math.max(...(summary?.byDay.map((d) => Number(d.inputTokens + d.outputTokens)) ?? [0]), 1);
  const maxAgentShare = Math.max(
    ...(summary?.byAgent.map((b) => (summary.totalCostUsd > 0 ? b.costUsd : Number(b.inputTokens + b.outputTokens))) ?? [0]),
    0.0001,
  );

  const sidebarAway = isMobile || !sidebarOpen;
  const titleBar = hasCustomTitleBar();
  return (
    <div ref={setPage} className="flex min-h-0 flex-1 flex-col bg-background">
      <header
        data-drag-region={titleBar ? "" : undefined}
        onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
        className={cn(
          "glass-header hairline-b flex h-(--workspace-topbar-height) shrink-0 items-center gap-2 border-divider border-b px-3 sm:px-4",
          titleBar && sidebarAway && "titlebar-inset-start",
          titleBar && "titlebar-inset-end",
        )}
      >
        {sidebarAway && <SidebarTrigger className="size-7 text-muted-foreground hover:text-foreground" />}
        <BarChart3Icon className="size-4 shrink-0 text-clay" />
        <h1 className="font-medium text-sm">{tr("Multi-agent usage")}</h1>
        <div className="ms-auto flex items-center gap-1.5">
          <Button variant="outline" size="xs" onClick={() => setPricingOpen(true)}>
            <CoinsIcon className="size-3.5" />
            <span className="hidden sm:inline">{tr("Custom prices")}</span>
          </Button>
          <Button variant="outline" size="xs" disabled={!summary || summary.totalTurns === 0n} onClick={exportCsv}>
            <DownloadIcon className="size-3.5" />
            <span className="hidden sm:inline">{tr("Export CSV")}</span>
          </Button>
          <Button variant="ghost" size="icon-xs" aria-label={tr("Refresh")} onClick={() => void load()}>
            <RefreshCwIcon className={cn("size-3.5", loading && "animate-spin")} />
          </Button>
          {!isMobile && <IdeButton />}
        </div>
      </header>

      <div className="pane-scroll min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-8">
        <div className="mx-auto flex w-full max-w-5xl flex-col gap-5">
          <UsageRateLimitsSection />
          {/* Filters */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex rounded-lg border border-border bg-card p-0.5">
              {RANGES.map((r) => (
                <button
                  key={r.key}
                  type="button"
                  onClick={() => setRange(r.key)}
                  className={cn(
                    "cursor-pointer rounded-md px-2.5 py-1 text-xs transition-colors",
                    range === r.key ? "bg-accent-selected font-medium text-foreground" : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {r.label}
                </button>
              ))}
            </div>
            <div className="ms-auto flex flex-wrap items-center gap-2">
              <label className="inline-flex items-center gap-1.5 text-xs">
                <SlidersHorizontalIcon className="size-3.5 text-muted-foreground" />
                <select
                  aria-label={tr("Filter by node")}
                  value={nodeFilter}
                  onChange={(e) => setNodeFilter(e.target.value)}
                  className="h-8 rounded-lg border border-border bg-card px-2.5 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <option value="">{tr("All nodes")}</option>
                  {nodeOrder.map((id) => (
                    <option key={id} value={id}>
                      {nodes[id]?.node.title ?? id}
                    </option>
                  ))}
                </select>
              </label>
              <select
                aria-label={tr("Filter by agent")}
                value={agentFilter}
                onChange={(e) => setAgentFilter(e.target.value)}
                className="h-8 rounded-lg border border-border bg-card px-2.5 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <option value="">{tr("All agents")}</option>
                {knownAgents.map(([id, title]) => (
                  <option key={id} value={id}>
                    {title}
                  </option>
                ))}
              </select>
            </div>
          </div>

          {summary && summary.unavailableNodes.length > 0 && (
            <div className="rounded-xl border border-warning/40 bg-warning-surface px-3.5 py-2 text-warning-foreground text-xs">{trx("Offline nodes not counted in this summary: {0}", summary.unavailableNodes.join(tr(",")))}</div>
          )}

          {loading && !summary ? (
            <div className="flex h-56 items-center justify-center">
              <Spinner />
            </div>
          ) : (
            <>
              {/* KPI cards */}
              <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <KpiCard
                  label={tr("Total cost")}
                  value={formatUsd(summary?.totalCostUsd ?? 0)}
                  sub={tr("{0} turns in total", Number(summary?.totalTurns ?? 0n))}
                />
                <KpiCard
                  label={tr("Total tokens")}
                  value={formatTokens(totalTokens)}
                  sub={tr("In {0} · out {1}", formatTokens(summary?.totalInputTokens ?? 0n), formatTokens(summary?.totalOutputTokens ?? 0n))}
                />
                <KpiCard
                  label={tr("Average cache hit rate")}
                  value={`${Math.round((summary?.cacheHitRate ?? 0) * 100)}%`}
                  sub={tr("Hits {0}", formatTokens(summary?.totalCacheReadTokens ?? 0n))}
                />
                <KpiCard
                  label={tr("Average generation speed")}
                  value={summary && summary.avgTokensPerSec > 0 ? `${summary.avgTokensPerSec.toFixed(1)} tok/s` : "—"}
                  sub={tr("Output-only throughput")}
                />
              </div>

              {/* Daily trend */}
              {summary && summary.byDay.length > 0 && (
                <section className="rounded-card border border-border bg-card p-4">
                  <div className="mb-3 flex items-center justify-between">
                    <h2 className="font-medium text-sm">{tr("Daily trend")}</h2>
                    <span className="text-muted-foreground text-xs">{tr("Hover for details")}</span>
                  </div>
                  <div className="flex h-36 items-end gap-1.5 overflow-x-auto pt-4 pb-1">
                    {summary.byDay.map((d) => {
                      const heightPct =
                        summary.totalCostUsd > 0
                          ? barPercent(d.costUsd, maxDayCost, 8)
                          : barPercent(Number(d.inputTokens + d.outputTokens), maxDayTokens, 8);
                      return (
                        <div
                          key={d.date}
                          title={tr("{0}\n{1} turns · {2} tokens · {3}", d.date, d.turns, formatTokens(d.inputTokens + d.outputTokens), formatUsd(d.costUsd))}
                          className="group flex min-w-8 flex-1 flex-col items-center gap-1.5"
                        >
                          <div className="flex h-24 w-full items-end justify-center">
                            <div
                              style={{ height: `${heightPct}%` }}
                              className="w-full max-w-8 rounded-t-md bg-clay/75 transition-colors group-hover:bg-clay"
                            />
                          </div>
                          <span className="text-[10px] text-muted-foreground tabular-nums">{d.date.slice(5)}</span>
                        </div>
                      );
                    })}
                  </div>
                </section>
              )}

              {/* Agent share */}
              <section className="rounded-card border border-border bg-card p-4">
                <h2 className="mb-3 font-medium text-sm">{tr("Share by agent")}</h2>
                {!summary || summary.byAgent.length === 0 ? (
                  <p className="py-6 text-center text-muted-foreground text-xs">{tr("No usage in the selected time range")}</p>
                ) : (
                  <div className="flex flex-col gap-3">
                    {summary.byAgent.map((b) => {
                      const basis = summary.totalCostUsd > 0 ? b.costUsd : Number(b.inputTokens + b.outputTokens);
                      const pct = barPercent(basis, maxAgentShare, 4);
                      const cachePct = b.inputTokens > 0n ? Math.min(100, Math.round((Number(b.cacheReadTokens) / Number(b.inputTokens)) * 100)) : 0;
                      return (
                        <div key={b.key} className="flex flex-col gap-1.5">
                          <div className="flex flex-wrap items-center gap-2 text-xs">
                            <AgentIcon agent={b.key} className="size-4" />
                            <span className="font-medium text-foreground">{b.label}</span>
                            <span className="text-muted-foreground tabular-nums">{trx("{0} turns", Number(b.turns))}</span>
                            <span className="text-muted-foreground tabular-nums">
                              {formatTokens(b.inputTokens + b.outputTokens)} tok
                            </span>
                            {cachePct > 0 && <span className="text-muted-foreground tabular-nums">{trx("Cache {0}%", cachePct)}</span>}
                            {b.avgTokensPerSec > 0 && (
                              <span className="text-muted-foreground tabular-nums">{b.avgTokensPerSec.toFixed(1)} tok/s</span>
                            )}
                            <span className="ms-auto font-medium text-foreground tabular-nums">{formatUsd(b.costUsd)}</span>
                          </div>
                          <div className="h-2 overflow-hidden rounded-full bg-accent">
                            <div style={{ width: `${pct}%` }} className="h-full rounded-full bg-clay/80 transition-all" />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>

              {/* Model and Node tables */}
              <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                <BucketTable title={tr("By model")} buckets={summary?.byModel ?? []} />
                <BucketTable title={tr("By machine")} buckets={summary?.byNode ?? []} />
              </div>
            </>
          )}
        </div>
      </div>

      <PricingDialog
        open={pricingOpen}
        onOpenChange={setPricingOpen}
        onSaved={() => void load()}
      />
    </div>
  );
}

function KpiCard({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="surface-card rounded-card px-4 py-3.5">
      <div className="text-muted-foreground text-xs">{label}</div>
      <div className="mt-1 font-semibold text-foreground text-xl tabular-nums">{value}</div>
      <div className="mt-1 truncate text-[11px] text-muted-foreground tabular-nums">{sub}</div>
    </div>
  );
}

function BucketTable({ title, buckets }: { title: string; buckets: UsageBucket[] }) {
  return (
    <section className="surface-card rounded-card p-4">
      <h2 className="mb-3 font-medium text-sm">{title}</h2>
      {buckets.length === 0 ? (
        <p className="py-4 text-center text-muted-foreground text-xs">{tr("No data")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs tabular-nums">
            <thead className="border-divider border-b text-muted-foreground">
              <tr>
                <th className="py-1.5 pe-2 font-medium">{tr("Name")}</th>
                <th className="px-2 py-1.5 text-right font-medium">{tr("Turns")}</th>
                <th className="px-2 py-1.5 text-right font-medium">Token</th>
                <th className="py-1.5 ps-2 text-right font-medium">{tr("Cost")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {buckets.map((b) => (
                <tr key={b.key}>
                  <td className="max-w-44 truncate py-2 pe-2 font-medium text-foreground" title={b.label}>
                    {b.label}
                  </td>
                  <td className="px-2 py-2 text-right text-muted-foreground">{Number(b.turns)}</td>
                  <td className="px-2 py-2 text-right text-muted-foreground">{formatTokens(b.inputTokens + b.outputTokens)}</td>
                  <td className="py-2 ps-2 text-right font-medium text-foreground">{formatUsd(b.costUsd)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export interface EditablePrice {
  modelPattern: string;
  inputPerMillion: string;
  outputPerMillion: string;
  cacheReadPerMillion: string;
  cacheWritePerMillion: string;
}

type CustomPrice = Omit<ModelPrice, "$typeName" | "$unknown">;

/** A price field as entered: blank is free, anything else must be a non-negative number. */
function priceOf(raw: string): number | undefined {
  if (raw.trim() === "") return 0;
  const n = Number(raw);
  return Number.isFinite(n) && n >= 0 ? n : undefined;
}

/**
 * The custom prices the rows describe, one per pattern (case-insensitive,
 * the last row wins), or the first pattern with a negative or malformed price.
 */
export function customPricesOf(rows: EditablePrice[]): { prices: CustomPrice[] } | { invalid: string } {
  const dedup = new Map<string, CustomPrice>();
  for (const r of rows) {
    const modelPattern = r.modelPattern.trim();
    if (!modelPattern) continue;
    const inputPerMillion = priceOf(r.inputPerMillion);
    const outputPerMillion = priceOf(r.outputPerMillion);
    const cacheReadPerMillion = priceOf(r.cacheReadPerMillion);
    const cacheWritePerMillion = priceOf(r.cacheWritePerMillion);
    if (
      inputPerMillion === undefined ||
      outputPerMillion === undefined ||
      cacheReadPerMillion === undefined ||
      cacheWritePerMillion === undefined
    ) {
      return { invalid: modelPattern };
    }
    dedup.set(modelPattern.toLowerCase(), {
      modelPattern,
      inputPerMillion,
      outputPerMillion,
      cacheReadPerMillion,
      cacheWritePerMillion,
      custom: true,
    });
  }
  return { prices: [...dedup.values()] };
}

function PricingDialog({
  open,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [all, setAll] = useState<ModelPrice[]>([]);
  const [rows, setRows] = useState<EditablePrice[]>([]);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    void attempt(tr("Couldn't load the price table"), () => hub.usage.getPricing({})).then((res) => {
      if (!res) return;
      setAll(res.prices);
      setRows(
        res.prices
          .filter((p) => p.custom)
          .map((p) => ({
            modelPattern: p.modelPattern,
            inputPerMillion: String(p.inputPerMillion),
            outputPerMillion: String(p.outputPerMillion),
            cacheReadPerMillion: String(p.cacheReadPerMillion),
            cacheWritePerMillion: String(p.cacheWritePerMillion),
          })),
      );
    });
  }, [open]);

  const addRow = () =>
    setRows((prev) => [
      ...prev,
      { modelPattern: "", inputPerMillion: "3", outputPerMillion: "15", cacheReadPerMillion: "0.3", cacheWritePerMillion: "3.75" },
    ]);

  const updateRow = (idx: number, field: keyof EditablePrice, value: string) =>
    setRows((prev) => prev.map((r, i) => (i === idx ? { ...r, [field]: value } : r)));

  const save = async () => {
    const parsed = customPricesOf(rows);
    if ("invalid" in parsed) {
      toast(tr("Couldn't save custom prices"), tr("The price for \"{0}\" must be a number of at least 0", parsed.invalid), { tone: "error" });
      return;
    }
    setSaving(true);
    const res = await attempt(tr("Couldn't save custom prices"), () => hub.usage.setPricing({ customPrices: parsed.prices }));
    setSaving(false);
    if (!res) return;
    toast(tr("Model price overrides updated"), undefined, { tone: "success", duration: 2500 });
    onOpenChange(false);
    onSaved();
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tr("Model prices (USD / 1M tokens)")}</DialogTitle>
          <DialogDescription>{tr("A built-in offline snapshot of prices for common models; custom rules override a model's cost, longest substring match first.")}</DialogDescription>
        </DialogHeader>
        <DialogPanel className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="font-medium text-xs">{tr("Custom override rules")}</span>
              <Button variant="outline" size="xs" onClick={addRow}>
                <PlusIcon className="size-3.5" />{tr("Add rule")}</Button>
            </div>
            {rows.length === 0 ? (
              <p className="rounded-lg border border-border bg-muted/40 px-3 py-2.5 text-muted-foreground text-xs">{tr("Using the built-in price snapshot. Click \"Add rule\" to override any model's prices (e.g. a reseller's discounted price or a self-hosted price).")}</p>
            ) : (
              <div className="flex flex-col gap-2">
                <div className="hidden grid-cols-[1.6fr_1fr_1fr_1fr_1fr_auto] items-center gap-1.5 px-0.5 text-[11px] text-muted-foreground sm:grid">
                  <span>{tr("Model prefix")}</span>
                  <span>{tr("Input ($/1M)")}</span>
                  <span>{tr("Output ($/1M)")}</span>
                  <span>{tr("Cache read")}</span>
                  <span>{tr("Cache write")}</span>
                  <span className="w-7" />
                </div>
                {rows.map((r, i) => (
                  <div
                    key={i}
                    className="grid grid-cols-2 items-center gap-1.5 rounded-lg border border-border/70 bg-muted/20 p-2 sm:grid-cols-[1.6fr_1fr_1fr_1fr_1fr_auto] sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0"
                  >
                    <label className="col-span-2 flex flex-col gap-0.5 sm:col-span-1">
                      <span className="text-[10px] text-muted-foreground sm:hidden">{tr("Model prefix")}</span>
                      <input
                        value={r.modelPattern}
                        onChange={(e) => updateRow(i, "modelPattern", e.target.value)}
                        placeholder={tr("Model prefix, e.g. gpt-5")}
                        className="h-8 rounded-md border border-input bg-background px-2 font-mono text-xs outline-none focus:border-ring"
                      />
                    </label>
                    <label className="flex flex-col gap-0.5">
                      <span className="text-[10px] text-muted-foreground sm:hidden">{tr("Input ($/1M)")}</span>
                      <input
                        type="number"
                        min={0}
                        step="0.01"
                        value={r.inputPerMillion}
                        onChange={(e) => updateRow(i, "inputPerMillion", e.target.value)}
                        placeholder={tr("Input")}
                        title={tr("Input price ($/1M)")}
                        className="h-8 rounded-md border border-input bg-background px-2 text-xs tabular-nums outline-none focus:border-ring"
                      />
                    </label>
                    <label className="flex flex-col gap-0.5">
                      <span className="text-[10px] text-muted-foreground sm:hidden">{tr("Output ($/1M)")}</span>
                      <input
                        type="number"
                        min={0}
                        step="0.01"
                        value={r.outputPerMillion}
                        onChange={(e) => updateRow(i, "outputPerMillion", e.target.value)}
                        placeholder={tr("Output")}
                        title={tr("Output price ($/1M)")}
                        className="h-8 rounded-md border border-input bg-background px-2 text-xs tabular-nums outline-none focus:border-ring"
                      />
                    </label>
                    <label className="flex flex-col gap-0.5">
                      <span className="text-[10px] text-muted-foreground sm:hidden">{tr("Cache read ($/1M)")}</span>
                      <input
                        type="number"
                        min={0}
                        step="0.01"
                        value={r.cacheReadPerMillion}
                        onChange={(e) => updateRow(i, "cacheReadPerMillion", e.target.value)}
                        placeholder={tr("Cache read")}
                        title={tr("Cache read price ($/1M)")}
                        className="h-8 rounded-md border border-input bg-background px-2 text-xs tabular-nums outline-none focus:border-ring"
                      />
                    </label>
                    <label className="flex flex-col gap-0.5">
                      <span className="text-[10px] text-muted-foreground sm:hidden">{tr("Cache write ($/1M)")}</span>
                      <input
                        type="number"
                        min={0}
                        step="0.01"
                        value={r.cacheWritePerMillion}
                        onChange={(e) => updateRow(i, "cacheWritePerMillion", e.target.value)}
                        placeholder={tr("Cache write")}
                        title={tr("Cache write price ($/1M)")}
                        className="h-8 rounded-md border border-input bg-background px-2 text-xs tabular-nums outline-none focus:border-ring"
                      />
                    </label>
                    <div className="col-span-2 flex justify-end sm:col-span-1">
                      <Button variant="ghost" size="icon-xs" aria-label={tr("Delete rule")} onClick={() => setRows((p) => p.filter((_, idx) => idx !== i))}>
                        <Trash2Icon className="size-3.5 text-muted-foreground" />
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="font-medium text-muted-foreground text-xs">{tr("Built-in price snapshot")}</span>
            <div className="pane-scroll max-h-48 overflow-y-auto rounded-lg border border-border bg-card">
              <table className="w-full text-left text-[11px] tabular-nums">
                <thead className="sticky top-0 border-divider border-b bg-card text-muted-foreground">
                  <tr>
                    <th className="px-2.5 py-1.5 font-medium">{tr("Model")}</th>
                    <th className="px-2 py-1.5 text-right font-medium">{tr("Input")}</th>
                    <th className="px-2 py-1.5 text-right font-medium">{tr("Output")}</th>
                    <th className="px-2 py-1.5 text-right font-medium">{tr("Cache read")}</th>
                    <th className="px-2.5 py-1.5 text-right font-medium">{tr("Cache write")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-divider">
                  {all
                    .filter((p) => !p.custom)
                    .map((p) => (
                      <tr key={p.modelPattern}>
                        <td className="px-2.5 py-1 font-mono text-foreground">{p.modelPattern}</td>
                        <td className="px-2 py-1 text-right text-muted-foreground">${p.inputPerMillion}</td>
                        <td className="px-2 py-1 text-right text-muted-foreground">${p.outputPerMillion}</td>
                        <td className="px-2 py-1 text-right text-muted-foreground">${p.cacheReadPerMillion}</td>
                        <td className="px-2.5 py-1 text-right text-muted-foreground">${p.cacheWritePerMillion}</td>
                      </tr>
                    ))}
                </tbody>
              </table>
            </div>
          </div>
        </DialogPanel>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{tr("Cancel")}</Button>
          <Button disabled={saving} onClick={() => void save()}>
            {saving ? tr("Saving…") : tr("Save overrides")}
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
