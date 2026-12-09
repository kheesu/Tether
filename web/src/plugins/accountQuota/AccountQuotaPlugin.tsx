import { useNavigate } from "@tanstack/react-router";
import { AlertTriangleIcon, ChevronDownIcon, ChevronRightIcon, RefreshCwIcon, SlidersHorizontalIcon } from "lucide-react";
import { useEffect, useMemo, useState, type ReactElement } from "react";

import { SessionState } from "@tether/proto/node/v1/session";
import { RateLimitStatus } from "@tether/proto/node/v1/usage";

import { AgentIcon } from "~/components/AgentIcon";
import { useOpenSettings } from "~/components/settings/navigation";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { PaceBar } from "~/components/usage/RateLimits";
import { formatRelativeTime } from "~/lib/format";
import { tr, trx } from "~/lib/i18n";
import { agentLabel, formatResetsIn, formatWindowLabel, tightestWindow } from "~/lib/rateLimits";
import { cn } from "~/lib/utils";
import { useAppStore } from "~/state/store";
import { refreshRateLimits } from "~/state/sync";

import {
  resolveUnifiedAccounts,
  selectUnifiedBarAccounts,
  type AccountSession,
  type UnifiedAccount,
} from "./accounts";
import { useAccountQuotaConfig } from "./config";

function useUnifiedAccountsState() {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const config = useAccountQuotaConfig();
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    const id = setInterval(() => setNowMs(Date.now()), 60_000);
    return () => clearInterval(id);
  }, []);

  const accounts = useMemo(
    () => resolveUnifiedAccounts(nodes, nodeOrder, config, nowMs),
    [nodes, nodeOrder, config, nowMs],
  );
  const barAccounts = useMemo(() => selectUnifiedBarAccounts(accounts), [accounts]);

  const refresh = async () => {
    setRefreshing(true);
    try {
      await refreshRateLimits();
    } finally {
      setNowMs(Date.now());
      setRefreshing(false);
    }
  };

  return { accounts, barAccounts, config, nowMs, tickNow: () => setNowMs(Date.now()), refreshing, refresh };
}

function sessionDotClass(s: AccountSession): string {
  if (s.attention) return "bg-warning";
  if (s.state === SessionState.RUNNING) return "bg-clay status-pulse";
  if (s.state === SessionState.FAILED) return "bg-destructive";
  return "bg-muted-foreground/45";
}

function AccountSessionsList({
  sessions,
  variant,
  onSelect,
}: {
  sessions: readonly AccountSession[];
  variant: "compact" | "panel";
  onSelect?: () => void;
}) {
  const navigate = useNavigate();
  const previewLimit = variant === "compact" ? 3 : 5;
  const [expanded, setExpanded] = useState(false);

  if (sessions.length === 0) {
    if (variant === "compact") return null;
    return (
      <div className="border-divider border-t pt-2 text-[11px] text-muted-foreground">
        {tr("No active sessions")}
      </div>
    );
  }

  const visible = expanded ? sessions : sessions.slice(0, previewLimit);
  const hiddenCount = sessions.length - visible.length;

  const openSession = (s: AccountSession) => {
    onSelect?.();
    void navigate({ to: "/s/$node/$session", params: { node: s.nodeId, session: s.id } });
  };

  return (
    <div className="flex flex-col gap-1 border-divider border-t pt-2">
      <div className="flex items-center justify-between text-[11px] text-muted-foreground">
        <span>{trx("Sessions ({0})", sessions.length)}</span>
        {sessions.length > previewLimit && (
          <button
            type="button"
            onClick={() => setExpanded((e) => !e)}
            className="inline-flex cursor-pointer items-center gap-0.5 text-[11px] text-muted-foreground hover:text-foreground"
          >
            {expanded ? (
              <>
                <ChevronDownIcon className="size-3" />
                {tr("Show less")}
              </>
            ) : (
              <>
                <ChevronRightIcon className="size-3" />
                {trx("+{0} more", hiddenCount)}
              </>
            )}
          </button>
        )}
      </div>
      <div className="flex flex-col gap-0.5">
        {visible.map((s) => (
          <button
            key={`${s.nodeId}:${s.id}`}
            type="button"
            onClick={() => openSession(s)}
            title={[s.title, s.workspaceTitle, s.model].filter(Boolean).join(" · ")}
            className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-xs transition-colors hover:bg-accent"
          >
            <span className={cn("size-1.5 shrink-0 rounded-full", sessionDotClass(s))} />
            <span className="min-w-0 flex-1 truncate text-foreground">{s.title}</span>
            {s.workspaceTitle && (
              <span className="max-w-24 shrink-0 truncate text-[10px] text-muted-foreground">
                {s.workspaceTitle}
              </span>
            )}
          </button>
        ))}
      </div>
    </div>
  );
}

/** Machine-independent panel for one deduplicated account and its sessions. */
export function UnifiedAccountCard({
  account,
  nowMs,
  showSessions,
  variant = "panel",
  onSelectSession,
  className,
}: {
  account: UnifiedAccount;
  nowMs: number;
  showSessions: boolean;
  variant?: "compact" | "panel";
  onSelectSession?: () => void;
  className?: string;
}) {
  const { limits } = account;
  const credits = limits.credits;
  const showCredits = Boolean(credits && (credits.hasCredits || credits.unlimited));
  const subtitleParts = [agentLabel(account.agent)];
  if (account.plan && account.plan.toLowerCase() !== account.label.toLowerCase()) {
    subtitleParts.push(account.plan);
  }
  const sourcesHint =
    account.sources.length > 1
      ? tr("Synced across {0} machines: {1}", account.sources.length, account.sources.map((s) => s.nodeTitle).join(", "))
      : undefined;

  return (
    <div className={cn("flex flex-col gap-2.5 rounded-lg border border-border bg-card p-3", className)}>
      <div className="flex items-start gap-2">
        <AgentIcon agent={account.agent} className="mt-0.5 size-4 shrink-0" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="truncate font-medium text-foreground text-xs" title={account.label}>
              {account.label}
            </span>
            {account.attentionCount > 0 && (
              <Badge variant="warning" className="h-4 px-1 text-[10px]">
                {account.attentionCount}
              </Badge>
            )}
            {account.runningCount > 0 && (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-clay/12 px-1.5 py-0.5 text-[10px] font-medium text-clay tabular-nums">
                <span className="size-1.5 rounded-full bg-clay status-pulse" />
                {account.runningCount}
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5 truncate text-[11px] text-muted-foreground" title={sourcesHint}>
            <span className="truncate">{subtitleParts.join(" · ")}</span>
          </div>
        </div>
        {account.updatedAtMs > 0 && (
          <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
            {formatRelativeTime(new Date(account.updatedAtMs), new Date(nowMs))}
          </span>
        )}
      </div>

      {limits.status === RateLimitStatus.ERROR && (
        <div className="flex items-start gap-1.5 rounded-md bg-warning-surface px-2 py-1 text-[11px] text-warning-foreground">
          <AlertTriangleIcon className="mt-0.5 size-3 shrink-0" />
          <span className="min-w-0 break-words">{limits.error}</span>
        </div>
      )}

      {limits.status === RateLimitStatus.USAGE_BILLED && (
        <div className="text-[11px] text-muted-foreground">{tr("Pay as you go")}</div>
      )}

      {limits.windows.length > 0 && (
        <div className="flex flex-col gap-2">
          {limits.windows.map((win) => {
            const label = formatWindowLabel(win);
            const reset = formatResetsIn(win.resetTime, nowMs);
            return (
              <div key={win.id} className="flex flex-col gap-1">
                <div className="flex items-center gap-2 text-xs">
                  <span className="min-w-0 flex-1 truncate text-muted-foreground" title={label}>
                    {label}
                  </span>
                  <span
                    className={cn(
                      "shrink-0 font-medium tabular-nums",
                      win.usedPercent >= 80 ? "text-warning-foreground" : "text-foreground",
                    )}
                  >
                    {Math.round(win.usedPercent)}%
                  </span>
                  {reset && <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">{reset}</span>}
                </div>
                <PaceBar window={win} nowMs={nowMs} height={5} />
              </div>
            );
          })}
        </div>
      )}

      {showCredits && (
        <div className="flex items-center justify-between border-divider border-t pt-1.5 text-[11px]">
          <span className="text-muted-foreground">{tr("Extra usage")}</span>
          <span className="font-medium text-foreground tabular-nums">
            {credits!.unlimited ? tr("Unlimited") : credits!.balance || tr("Available")}
          </span>
        </div>
      )}

      {showSessions && (
        <AccountSessionsList sessions={account.sessions} variant={variant} onSelect={onSelectSession} />
      )}
    </div>
  );
}

function UnifiedAccountsPopover({
  align,
  accounts,
  showSessions,
  nowMs,
  onOpen,
  refreshing,
  onRefresh,
  trigger,
}: {
  align: "start" | "end";
  accounts: readonly UnifiedAccount[];
  showSessions: boolean;
  nowMs: number;
  onOpen: () => void;
  refreshing: boolean;
  onRefresh: () => void;
  trigger: ReactElement;
}) {
  const [open, setOpen] = useState(false);
  const openSettings = useOpenSettings();

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) onOpen();
      }}
    >
      {trigger}
      <PopoverPopup side="top" align={align} className="w-80 [&_[data-slot=popover-viewport]]:p-0">
        <div className="flex flex-col">
          <div className="flex items-center justify-between border-divider border-b px-3 py-2">
            <span className="font-medium text-foreground text-xs">{tr("Accounts")}</span>
            <div className="flex items-center gap-0.5">
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Configure account quota plugin")}
                onClick={() => {
                  setOpen(false);
                  openSettings("plugins");
                }}
              >
                <SlidersHorizontalIcon className="size-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Refresh quota")}
                disabled={refreshing}
                onClick={onRefresh}
              >
                <RefreshCwIcon className={cn("size-3.5", refreshing && "animate-spin")} />
              </Button>
            </div>
          </div>
          <div className="pane-scroll flex max-h-[28rem] flex-col gap-2 overflow-y-auto p-2.5">
            {accounts.map((acc) => (
              <UnifiedAccountCard
                key={acc.identityKey}
                account={acc}
                nowMs={nowMs}
                showSessions={showSessions}
                variant="compact"
                onSelectSession={() => setOpen(false)}
              />
            ))}
          </div>
        </div>
      </PopoverPopup>
    </Popover>
  );
}

/** Sidebar footer slot for the machine-independent Account Quota plugin. */
export function UnifiedSidebarRateLimits() {
  const { accounts, barAccounts, config, nowMs, tickNow, refreshing, refresh } = useUnifiedAccountsState();
  if (barAccounts.length === 0) return null;

  return (
    <UnifiedAccountsPopover
      align="start"
      accounts={accounts}
      showSessions={config.showSessions}
      nowMs={nowMs}
      onOpen={tickNow}
      refreshing={refreshing}
      onRefresh={() => void refresh()}
      trigger={
        <PopoverTrigger
          aria-label={tr("View account quota")}
          className="flex h-7 w-full cursor-pointer items-center gap-3 rounded-lg px-(--sidebar-row-content-inset) outline-none transition-colors hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-sidebar-accent"
        >
          {barAccounts.map((acc) => {
            const win = tightestWindow(acc.limits.windows)!;
            const pct = Math.round(win.usedPercent);
            return (
              <Hint key={acc.identityKey} label={`${acc.label} ${pct}%`}>
                <span className="flex min-w-0 flex-1 items-center gap-1.5">
                  <AgentIcon agent={acc.agent} className="size-3.5 shrink-0" />
                  <PaceBar window={win} nowMs={nowMs} height={4} className="flex-1" />
                </span>
              </Hint>
            );
          })}
        </PopoverTrigger>
      }
    />
  );
}

/** IDE status bar slot for the machine-independent Account Quota plugin. */
export function UnifiedStatusBarRateLimits() {
  const { accounts, barAccounts, config, nowMs, tickNow, refreshing, refresh } = useUnifiedAccountsState();
  if (barAccounts.length === 0) return null;

  return (
    <UnifiedAccountsPopover
      align="end"
      accounts={accounts}
      showSessions={config.showSessions}
      nowMs={nowMs}
      onOpen={tickNow}
      refreshing={refreshing}
      onRefresh={() => void refresh()}
      trigger={
        <PopoverTrigger
          aria-label={tr("View account quota")}
          className="flex h-full cursor-pointer items-center gap-2.5 px-1.5 outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent data-popup-open:text-foreground"
        >
          {barAccounts.map((acc) => {
            const win = tightestWindow(acc.limits.windows)!;
            const pct = Math.round(win.usedPercent);
            return (
              <span key={acc.identityKey} className="flex items-center gap-1.5" title={`${acc.label} ${pct}%`}>
                <AgentIcon agent={acc.agent} className="size-3 shrink-0" />
                <PaceBar window={win} nowMs={nowMs} height={4} className="w-10" />
                <span className={cn("tabular-nums", win.usedPercent >= 80 && "text-warning-foreground")}>{pct}%</span>
              </span>
            );
          })}
        </PopoverTrigger>
      }
    />
  );
}

/** Usage page section showing one panel per unique account across all machines. */
export function UnifiedUsageAccountsSection() {
  const { accounts, config, nowMs, refreshing, refresh } = useUnifiedAccountsState();
  const openSettings = useOpenSettings();
  if (accounts.length === 0) return null;

  return (
    <section className="flex flex-col gap-2.5">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="font-medium text-sm">{tr("Accounts")}</h2>
          <Badge variant="secondary" className="font-normal text-muted-foreground tabular-nums">
            {accounts.length}
          </Badge>
        </div>
        <div className="flex items-center gap-1">
          <Button variant="ghost" size="icon-xs" aria-label={tr("Configure account quota plugin")} onClick={() => openSettings("plugins")}>
            <SlidersHorizontalIcon className="size-3.5" />
          </Button>
          <Button variant="ghost" size="icon-xs" aria-label={tr("Refresh quota")} disabled={refreshing} onClick={() => void refresh()}>
            <RefreshCwIcon className={cn("size-3.5", refreshing && "animate-spin")} />
          </Button>
        </div>
      </div>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {accounts.map((acc) => (
          <UnifiedAccountCard
            key={acc.identityKey}
            account={acc}
            nowMs={nowMs}
            showSessions={config.showSessions}
            variant="panel"
            className="surface-card rounded-card p-3.5"
          />
        ))}
      </div>
    </section>
  );
}
