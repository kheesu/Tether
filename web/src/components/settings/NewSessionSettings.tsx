import { ModelPicker } from "~/components/session/composer/ModelPicker";
import { ModeMenu } from "~/components/session/composer/ModeMenu";
import { PlanToggle } from "~/components/session/composer/PlanToggle";
import { resolvePrefs, usePrefs, writePrefs, type NewSessionPrefs } from "~/lib/prefs";
import { useAppStore } from "~/state/store";

import { useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

/** Whom a new session on each machine starts with; the new-session page keeps it too. */
export function NewSessionSettings() {
  const online = useOnlineNodes();
  return (
    <SettingsSection id="new-session" title={tr("Default agent and model")}>
      {online.length === 0 ? <SettingsEmpty>{tr("No machines online")}</SettingsEmpty> : online.map((id) => <NodeDefaults key={id} nodeId={id} />)}
    </SettingsSection>
  );
}

function NodeDefaults({ nodeId }: { nodeId: string }) {
  const data = useAppStore((s) => s.nodes[nodeId]!);
  const choice = resolvePrefs(usePrefs(nodeId), data.agents);
  const agent = data.agents.find((a) => a.id === choice?.agent);
  const choose = (next: Partial<NewSessionPrefs>) => writePrefs(nodeId, { ...choice!, ...next });
  return (
    <SettingsRow
      id={`new-session-${nodeId}`}
      title={data.node.title}
      description={agent ? tr("Preselected when creating sessions on this machine. Changing them on the new-session page changes them here too.") : tr("No agents available on this machine.")}
      control={
        choice &&
        agent && (
          <div className="flex flex-wrap items-center gap-1">
            <ModelPicker
              nodeId={nodeId}
              agents={data.agents}
              value={choice}
              onChange={(next) => {
                const switched = data.agents.find((a) => a.id === next.agent)!;
                choose(next.agent === choice.agent ? next : { ...next, mode: switched.defaultMode, plan: false });
              }}
            />
            <ModeMenu agent={agent} value={choice.mode} onChange={(mode) => choose({ mode })} />
            <PlanToggle agent={agent} value={choice.plan} onChange={(plan) => choose({ plan })} />
          </div>
        )
      }
    />
  );
}
