import { useEffect, useMemo, useState } from "react";

import { AgentIcon } from "~/components/AgentIcon";
import { Button } from "~/components/ui/button";
import { Input } from "~/components/ui/input";
import { Switch } from "~/components/ui/switch";
import { tr } from "~/lib/i18n";
import { agentLabel } from "~/lib/rateLimits";
import { useAppStore } from "~/state/store";
import { toast } from "~/state/toast";

import { resolveUnifiedAccounts } from "./accounts";
import {
  machineOverrideKey,
  updateAccountQuotaConfig,
  useAccountQuotaConfig,
} from "./config";

function cleanMap(map: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(map)) {
    const trimmed = v.trim();
    if (trimmed) out[k] = trimmed;
  }
  return out;
}

function mapsEqual(a: Record<string, string>, b: Record<string, string>): boolean {
  const ca = cleanMap(a);
  const cb = cleanMap(b);
  const ka = Object.keys(ca);
  const kb = Object.keys(cb);
  if (ka.length !== kb.length) return false;
  return ka.every((k) => ca[k] === cb[k]);
}

/** Configuration panel for the machine-independent Account Quota plugin in Settings → Plugins. */
export function AccountQuotaSettingsPanel() {
  const config = useAccountQuotaConfig();
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);

  const accounts = useMemo(
    () => resolveUnifiedAccounts(nodes, nodeOrder, config),
    [nodes, nodeOrder, config],
  );

  // Every (machine, agent) currently reporting rate limits across connected nodes.
  const machineAgents = useMemo(() => {
    const rows: { key: string; nodeId: string; nodeTitle: string; agent: string; reportedLabel: string }[] = [];
    for (const nodeId of nodeOrder) {
      const data = nodes[nodeId];
      if (!data) continue;
      for (const limits of Object.values(data.rateLimits)) {
        rows.push({
          key: machineOverrideKey(nodeId, limits.agent),
          nodeId,
          nodeTitle: data.node.title || nodeId,
          agent: limits.agent,
          reportedLabel: limits.accountLabel || limits.accountKey || "",
        });
      }
    }
    return rows;
  }, [nodes, nodeOrder]);

  const [aliasesDraft, setAliasesDraft] = useState<Record<string, string>>(() => ({ ...config.aliases }));
  const [overridesDraft, setOverridesDraft] = useState<Record<string, string>>(() => ({ ...config.machineOverrides }));

  useEffect(() => {
    setAliasesDraft({ ...config.aliases });
    setOverridesDraft({ ...config.machineOverrides });
  }, [config.aliases, config.machineOverrides]);

  const dirty =
    !mapsEqual(aliasesDraft, config.aliases) || !mapsEqual(overridesDraft, config.machineOverrides);

  const saveMappings = () => {
    updateAccountQuotaConfig({
      aliases: cleanMap(aliasesDraft),
      machineOverrides: cleanMap(overridesDraft),
    });
    toast(tr("Account quota settings saved"), undefined, { tone: "success", duration: 2000 });
  };

  return (
    <div className="flex max-w-2xl flex-col gap-4 pt-3">
      <div className="flex items-center justify-between gap-4">
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-xs">{tr("Show sessions in account panels")}</span>
          <span className="text-muted-foreground text-xs">
            {tr("List non-archived sessions belonging to each account inside its quota panel.")}
          </span>
        </div>
        <Switch
          checked={config.showSessions}
          onCheckedChange={(on) => updateAccountQuotaConfig({ showSessions: on })}
          aria-label={tr("Show sessions in account panels")}
        />
      </div>

      <div className="flex items-center justify-between gap-4">
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-xs">{tr("Group unmatched machines by agent")}</span>
          <span className="text-muted-foreground text-xs">
            {tr("When a CLI does not report an email (such as Antigravity) and reset windows do not conflict, treat machines of the same agent as one account unless overridden below.")}
          </span>
        </div>
        <Switch
          checked={config.mergeUnidentifiedByAgent}
          onCheckedChange={(on) => updateAccountQuotaConfig({ mergeUnidentifiedByAgent: on })}
          aria-label={tr("Group unmatched machines by agent")}
        />
      </div>

      {accounts.length > 0 && (
        <div className="flex flex-col gap-2 border-divider border-t pt-3">
          <div className="flex flex-col gap-0.5">
            <span className="font-medium text-xs">{tr("Account labels")}</span>
            <span className="text-muted-foreground text-xs">
              {tr("Optional friendly names shown on each account panel.")}
            </span>
          </div>
          <div className="flex flex-col gap-2">
            {accounts.map((acc) => (
              <label key={acc.identityKey} className="grid grid-cols-1 items-center gap-1.5 sm:grid-cols-[1fr_14rem]">
                <span className="flex min-w-0 items-center gap-1.5 text-xs">
                  <AgentIcon agent={acc.agent} className="size-3.5 shrink-0" />
                  <span className="truncate font-medium text-foreground">{acc.defaultLabel}</span>
                  <span className="shrink-0 text-muted-foreground">({agentLabel(acc.agent)})</span>
                </span>
                <Input
                  value={aliasesDraft[acc.identityKey] ?? ""}
                  onChange={(e) =>
                    setAliasesDraft((prev) => ({ ...prev, [acc.identityKey]: e.target.value }))
                  }
                  placeholder={acc.defaultLabel}
                  className="h-8 text-xs"
                />
              </label>
            ))}
          </div>
        </div>
      )}

      {machineAgents.length > 0 && (
        <div className="flex flex-col gap-2 border-divider border-t pt-3">
          <div className="flex flex-col gap-0.5">
            <span className="font-medium text-xs">{tr("Machine account overrides")}</span>
            <span className="text-muted-foreground text-xs">
              {tr("Optionally assign a machine's agent to a named account group (e.g. Personal or Work) to force grouping or separation across machines.")}
            </span>
          </div>
          <div className="flex flex-col gap-2">
            {machineAgents.map((row) => (
              <label key={row.key} className="grid grid-cols-1 items-center gap-1.5 sm:grid-cols-[1fr_14rem]">
                <span className="flex min-w-0 items-center gap-1.5 text-xs">
                  <AgentIcon agent={row.agent} className="size-3.5 shrink-0" />
                  <span className="truncate font-medium text-foreground">{row.nodeTitle}</span>
                  <span className="truncate text-muted-foreground">
                    · {agentLabel(row.agent)}
                    {row.reportedLabel ? ` (${row.reportedLabel})` : ""}
                  </span>
                </span>
                <Input
                  value={overridesDraft[row.key] ?? ""}
                  onChange={(e) =>
                    setOverridesDraft((prev) => ({ ...prev, [row.key]: e.target.value }))
                  }
                  placeholder={tr("Auto-detect")}
                  className="h-8 text-xs"
                />
              </label>
            ))}
          </div>
        </div>
      )}

      {(accounts.length > 0 || machineAgents.length > 0) && (
        <div className="flex items-center gap-2 pt-1">
          <Button size="sm" variant="outline" disabled={!dirty} onClick={saveMappings}>
            {tr("Save")}
          </Button>
          <span className="text-muted-foreground text-xs">
            {tr("Changes apply immediately across the sidebar, status bar, and usage page.")}
          </span>
        </div>
      )}
    </div>
  );
}
