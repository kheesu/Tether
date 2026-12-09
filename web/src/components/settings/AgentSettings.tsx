import { create } from "@bufbuild/protobuf";
import { ChevronRightIcon } from "lucide-react";
import { useState } from "react";

import type { Agent } from "@tether/proto/node/v1/agent";
import { AgentSettingsSchema, type AgentSettings, type NodeSettings } from "@tether/proto/node/v1/system";

import { AgentIcon } from "~/components/AgentIcon";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "~/components/ui/collapsible";
import { Input } from "~/components/ui/input";
import { Switch } from "~/components/ui/switch";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt } from "~/state/toast";

import { useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

/** Which agents each online machine offers, and with which executable; the machines keep these settings. */
export function AgentSettingsPage() {
  const online = useOnlineNodes();
  return (
    <div id="agents" className="flex scroll-my-6 flex-col gap-8">
      {online.length === 0 ? <SettingsEmpty>{tr("No machines online")}</SettingsEmpty> : online.map((id) => <NodeAgents key={id} nodeId={id} />)}
    </div>
  );
}

function NodeAgents({ nodeId }: { nodeId: string }) {
  const data = useAppStore((s) => s.nodes[nodeId]!);
  const [probing, setProbing] = useState(false);
  if (!data.settings) return null;

  const reprobe = async () => {
    setProbing(true);
    await attempt(tr("Couldn't probe again"), () => nodeApi(nodeId).agents.listAgents({ refresh: true }));
    setProbing(false);
  };

  return (
    <SettingsSection
      title={data.node.title}
      action={
        <Button size="xs" variant="outline" disabled={probing} onClick={() => void reprobe()}>
          {probing ? tr("Probing…") : tr("Probe again")}
        </Button>
      }
    >
      {data.agents.map((agent) => (
        <AgentRow key={agent.id} nodeId={nodeId} agent={agent} settings={data.settings!} />
      ))}
    </SettingsSection>
  );
}

/** Replaces the machine's settings with one agent's changed; the machine takes the whole set. */
function updateAgent(
  nodeId: string,
  settings: NodeSettings,
  id: string,
  patch: Partial<Pick<AgentSettings, "disabled" | "command" | "delegationModel" | "delegationMode">>,
) {
  const { disabled, command, delegationModel, delegationMode } = settings.agents[id] ?? create(AgentSettingsSchema);
  return attempt(tr("Couldn't save settings"), () =>
    nodeApi(nodeId).system.updateSettings({
      settings: {
        disableAutoTitle: settings.disableAutoTitle,
        titleInstructions: settings.titleInstructions,
        plugins: settings.plugins,
        agents: {
          ...settings.agents,
          [id]: create(AgentSettingsSchema, { disabled, command, delegationModel, delegationMode, ...patch }),
        },
      },
    }),
  );
}

function AgentRow({ nodeId, agent, settings }: { nodeId: string; agent: Agent; settings: NodeSettings }) {
  const own = settings.agents[agent.id];
  const [command, setCommand] = useState(own?.command ?? "");
  return (
    <SettingsRow
      id={`agent-${nodeId}-${agent.id}`}
      title={
        <>
          <AgentIcon agent={agent.id} />
          {agent.title}
          {agent.version && (
            <Badge variant="secondary" className="font-normal text-muted-foreground">
              {agent.version}
            </Badge>
          )}
          {/* On but not usable: the switch says whether it is wanted, this whether it can run. */}
          {agent.unavailableReason && !own?.disabled && <Badge variant="warning">{tr("Unavailable")}</Badge>}
        </>
      }
      description={
        <span className={!own?.disabled && (agent.unavailableReason || agent.warning) ? "text-warning-foreground" : undefined}>
          {agent.unavailableReason || agent.warning || tr("{0} models · {1}", agent.models.length, agent.path)}
        </span>
      }
      control={
        <Switch
          checked={!own?.disabled}
          onCheckedChange={(on) => void updateAgent(nodeId, settings, agent.id, { disabled: !on })}
          aria-label={tr("Enable {0}", agent.title)}
        />
      }
    >
      <Collapsible>
        <CollapsibleTrigger className="mt-1.5 flex items-center gap-1 text-muted-foreground text-xs hover:text-foreground [&[data-panel-open]>svg]:rotate-90">
          <ChevronRightIcon className="size-3.5 transition-transform" />{tr("Advanced")}</CollapsibleTrigger>
        <CollapsiblePanel>
          <div className="flex flex-col gap-2 pt-3">
            <label className="flex flex-col gap-1.5">
              <span className="text-xs">{tr("Executable")}</span>
              <span className="flex gap-2">
                <Input
                  value={command}
                  onChange={(e) => setCommand(e.target.value)}
                  placeholder={agent.path}
                  className="h-8 font-mono sm:max-w-md"
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={command.trim() === (own?.command ?? "")}
                  onClick={() => void updateAgent(nodeId, settings, agent.id, { command: command.trim() })}
                >{tr("Save")}</Button>
              </span>
            </label>
            <p className="max-w-2xl text-muted-foreground text-xs">{tr("Leave empty to use the command found on PATH. On a Mac, if")}{" "}<code>~/.local/bin/claude</code>{" "}{tr(" is a wrapper script with ")}{" "}<code>--dangerously-skip-permissions</code>{" "}{tr(", the permission mode chosen here stops working; point this at the real executable.")}</p>
            {(agent.models.length > 0 || agent.modes.length > 0) && (
              <div className="mt-2 grid gap-3 border-divider border-t pt-3 sm:grid-cols-2 sm:max-w-lg">
                {agent.models.length > 0 && (
                  <label className="flex flex-col gap-1">
                    <span className="text-xs">{tr("Default model when delegated to")}</span>
                    <select
                      value={own?.delegationModel ?? ""}
                      onChange={(e) => void updateAgent(nodeId, settings, agent.id, { delegationModel: e.target.value })}
                      className="h-8 rounded-md border border-input bg-background px-2 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <option value="">{tr("Agent's default")}</option>
                      {agent.models.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.title || m.id}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
                {agent.modes.length > 0 && (
                  <label className="flex flex-col gap-1">
                    <span className="text-xs">{tr("Default permission mode when delegated to")}</span>
                    <select
                      value={own?.delegationMode ?? ""}
                      onChange={(e) => void updateAgent(nodeId, settings, agent.id, { delegationMode: e.target.value })}
                      className="h-8 rounded-md border border-input bg-background px-2 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <option value="">{tr("Auto-approve by default (auto)")}</option>
                      {agent.modes.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.title || m.id}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </div>
            )}
          </div>
        </CollapsiblePanel>
      </Collapsible>
    </SettingsRow>
  );
}
