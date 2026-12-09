import { useEffect, useState } from "react";

import type { NodeSettings } from "@tether/proto/node/v1/system";

import { Button } from "~/components/ui/button";
import { Switch } from "~/components/ui/switch";
import { Textarea } from "~/components/ui/textarea";
import { isMac } from "~/lib/platform";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt, toast } from "~/state/toast";

import { SettingSelect, SettingSwitch } from "./controls";
import { useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function ChatSettings() {
  const online = useOnlineNodes();
  return (
    <>
      <SettingsSection title={tr("Chat")}>
        <SettingsRow
          id="send-shortcut"
          title={tr("Send with")}
          description={tr("Applies to every input. Choose the second if you use Enter for new lines (phones, IME input).")}
          setting="sendShortcut"
          control={
            <SettingSelect
              setting="sendShortcut"
              options={[
                { value: "enter", label: tr("Enter to send (Shift+Enter for a new line)") },
                { value: "mod-enter", label: tr("{0} to send (Enter for a new line)", isMac ? "⌘Enter" : "Ctrl+Enter") },
              ]}
            />
          }
        />
        <SettingsRow
          id="show-reasoning"
          title={tr("Show thinking")}
          description={tr("When off, the timeline hides the agent's thinking entries.")}
          setting="showReasoning"
          control={<SettingSwitch setting="showReasoning" aria-label={tr("Show thinking")} />}
        />
        <SettingsRow
          id="expand-work-groups"
          title={tr("Expand work steps by default")}
          description={tr("Finished work steps in the timeline (tool calls, thinking) start expanded.")}
          setting="expandWorkGroups"
          control={<SettingSwitch setting="expandWorkGroups" aria-label={tr("Expand work steps by default")} />}
        />
      </SettingsSection>

      {/* Auto-title naming & custom instructions modeled on t3code ThreadTitleInstructionsSettings */}
      <SettingsSection id="auto-title" title={tr("Automatic session titles")}>
        {online.length === 0 ? (
          <SettingsEmpty>{tr("No machines online")}</SettingsEmpty>
        ) : (
          online.map((nodeId, idx) => <NodeAutoTitleSettings key={nodeId} nodeId={nodeId} primary={idx === 0} />)
        )}
      </SettingsSection>
    </>
  );
}

function saveTitleSettings(nodeId: string, settings: NodeSettings, patch: Partial<Pick<NodeSettings, "disableAutoTitle" | "titleInstructions">>) {
  return attempt(tr("Couldn't save the title settings"), () =>
    nodeApi(nodeId).system.updateSettings({
      settings: {
        agents: settings.agents,
        plugins: settings.plugins,
        disableAutoTitle: patch.disableAutoTitle ?? settings.disableAutoTitle,
        titleInstructions: patch.titleInstructions ?? settings.titleInstructions,
      },
    }),
  );
}

function NodeAutoTitleSettings({ nodeId, primary }: { nodeId: string; primary: boolean }) {
  const data = useAppStore((s) => s.nodes[nodeId]!);
  const settings = data.settings;
  const [draft, setDraft] = useState(settings?.titleInstructions ?? "");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setDraft(settings?.titleInstructions ?? "");
  }, [settings?.titleInstructions]);

  if (!settings) return null;
  const dirty = draft.trim() !== (settings.titleInstructions ?? "").trim();

  const saveInstructions = async (next: string) => {
    setSaving(true);
    const res = await saveTitleSettings(nodeId, settings, { titleInstructions: next.trim() });
    setSaving(false);
    if (res) {
      toast(tr("Title instructions saved"), data.node.title, { tone: "success", duration: 2000 });
    }
  };

  return (
    <SettingsRow
      id={primary ? "auto-title-instructions" : `auto-title-${nodeId}`}
      title={tr("{0} · auto-rename new sessions", data.node.title)}
      description={tr("Like T3code: after a new session's first message, a concise title is generated in the background; if the first message is vague, it's refined again after the first turn. Manual renames are never overwritten.")}
      control={
        <Switch
          checked={!settings.disableAutoTitle}
          onCheckedChange={(enabled) => void saveTitleSettings(nodeId, settings, { disableAutoTitle: !enabled })}
          aria-label={tr("Enable automatic titles for new {0} sessions", data.node.title)}
        />
      }
    >
      <div className="mt-2.5 flex flex-col gap-2">
        <label className="flex flex-col gap-1.5">
          <span className="text-muted-foreground text-xs">{tr("Extra title instructions (optional)")}</span>
          <Textarea
            rows={2}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            placeholder={tr("e.g. Prefer short English (under 8 words) starting with a verb, like \"Fix expired login session\"")}
            className="min-h-16 text-xs"
          />
        </label>
        <div className="flex items-center justify-end gap-2">
          {settings.titleInstructions !== "" && (
            <Button
              size="xs"
              variant="ghost"
              disabled={saving}
              onClick={() => {
                setDraft("");
                void saveInstructions("");
              }}
            >{tr("Clear")}</Button>
          )}
          <Button size="xs" variant="outline" disabled={!dirty || saving} onClick={() => void saveInstructions(draft)}>
            {saving ? tr("Saving…") : tr("Save instructions")}
          </Button>
        </div>
      </div>
    </SettingsRow>
  );
}
