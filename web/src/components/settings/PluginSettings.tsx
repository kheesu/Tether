import { create } from "@bufbuild/protobuf";
import { ChevronRightIcon, EyeIcon, EyeOffIcon, PlugIcon } from "lucide-react";
import { useCallback, useEffect, useState } from "react";

import {
  PluginSettingsSchema,
  type NodeSettings,
  type Plugin,
  type PluginSettingField,
  type PluginSettings,
} from "@tether/proto/node/v1/system";

import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "~/components/ui/collapsible";
import { Input } from "~/components/ui/input";
import { Switch } from "~/components/ui/switch";
import { tr } from "~/lib/i18n";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt, toast } from "~/state/toast";

import { useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";

/** Modular plugins installed on each online machine; settings are stored per node. */
export function PluginSettingsPage() {
  const online = useOnlineNodes();
  return (
    <div id="plugins" className="flex scroll-my-6 flex-col gap-8">
      {online.length === 0 ? <SettingsEmpty>{tr("No machines online")}</SettingsEmpty> : online.map((id) => <NodePlugins key={id} nodeId={id} />)}
    </div>
  );
}

function NodePlugins({ nodeId }: { nodeId: string }) {
  const data = useAppStore((s) => s.nodes[nodeId]!);
  const [plugins, setPlugins] = useState<Plugin[]>([]);
  const [pluginsDir, setPluginsDir] = useState("");
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    setLoading(true);
    const res = await attempt(tr("Couldn't list plugins"), () => nodeApi(nodeId).system.listPlugins({}));
    if (res) {
      setPlugins(res.plugins);
      setPluginsDir(res.pluginsDir);
    }
    setLoading(false);
  }, [nodeId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (!data.settings) return null;

  return (
    <SettingsSection
      title={data.node.title}
      description={pluginsDir ? tr("Plugins directory: {0}", pluginsDir) : undefined}
      action={
        <Button size="xs" variant="outline" disabled={loading} onClick={() => void load()}>
          {loading ? tr("Refreshing…") : tr("Refresh")}
        </Button>
      }
    >
      {!loading && plugins.length === 0 ? (
        <SettingsEmpty>
          {tr("No plugins installed on this machine. Place plugin folders containing plugin.json in {0}.", pluginsDir || "~/.tether/node/plugins")}
        </SettingsEmpty>
      ) : (
        plugins.map((plugin) => (
          <PluginRow key={plugin.id} nodeId={nodeId} nodeTitle={data.node.title} plugin={plugin} settings={data.settings!} />
        ))
      )}
    </SettingsSection>
  );
}

function updatePlugin(
  nodeId: string,
  settings: NodeSettings,
  id: string,
  patch: Partial<Pick<PluginSettings, "enabled" | "values">>,
) {
  const cur = settings.plugins[id];
  const next = create(PluginSettingsSchema, {
    enabled: patch.enabled ?? cur?.enabled ?? false,
    values: patch.values ?? cur?.values ?? {},
  });
  return attempt(tr("Couldn't save plugin settings"), () =>
    nodeApi(nodeId).system.updateSettings({
      settings: {
        agents: settings.agents,
        disableAutoTitle: settings.disableAutoTitle,
        titleInstructions: settings.titleInstructions,
        plugins: {
          ...settings.plugins,
          [id]: next,
        },
      },
    }),
  );
}

function initialDraft(plugin: Plugin, saved: Record<string, string> | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const field of plugin.settings) {
    out[field.key] = saved?.[field.key] ?? field.defaultValue ?? "";
  }
  return out;
}

function missingRequiredFields(plugin: Plugin, values: Record<string, string> | undefined): boolean {
  return plugin.settings.some((f) => f.required && !(values?.[f.key]?.trim() || f.defaultValue.trim()));
}

function sameValues(plugin: Plugin, a: Record<string, string>, b: Record<string, string> | undefined): boolean {
  return plugin.settings.every((f) => (a[f.key] ?? "").trim() === (b?.[f.key] ?? f.defaultValue ?? "").trim());
}

function PluginRow({
  nodeId,
  nodeTitle,
  plugin,
  settings,
}: {
  nodeId: string;
  nodeTitle: string;
  plugin: Plugin;
  settings: NodeSettings;
}) {
  const own = settings.plugins[plugin.id];
  const enabled = own?.enabled ?? false;
  const [draft, setDraft] = useState<Record<string, string>>(() => initialDraft(plugin, own?.values));
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setDraft(initialDraft(plugin, own?.values));
  }, [plugin, own]);

  const missingReq = missingRequiredFields(plugin, own?.values);
  const dirty = !sameValues(plugin, draft, own?.values);

  const saveValues = async () => {
    const cleaned: Record<string, string> = {};
    for (const f of plugin.settings) {
      const v = (draft[f.key] ?? "").trim();
      if (v) cleaned[f.key] = v;
    }
    setSaving(true);
    const res = await updatePlugin(nodeId, settings, plugin.id, { values: cleaned });
    setSaving(false);
    if (res) {
      toast(tr("Plugin settings saved"), `${plugin.title} · ${nodeTitle}`, { tone: "success", duration: 2000 });
    }
  };

  return (
    <SettingsRow
      id={`plugin-${nodeId}-${plugin.id}`}
      title={
        <>
          <PlugIcon className="size-4 shrink-0 text-muted-foreground" />
          {plugin.title}
          {plugin.version && (
            <Badge variant="secondary" className="font-normal text-muted-foreground">
              {plugin.version}
            </Badge>
          )}
          {plugin.hasMcp && <Badge variant="secondary">MCP</Badge>}
          {plugin.hasSkill && <Badge variant="secondary">Skill</Badge>}
          {plugin.error && <Badge variant="warning">{tr("Error")}</Badge>}
          {!plugin.error && enabled && missingReq && <Badge variant="warning">{tr("Needs configuration")}</Badge>}
          {!plugin.error && enabled && !missingReq && <Badge variant="secondary">{tr("Active")}</Badge>}
        </>
      }
      description={
        <span className={plugin.error ? "text-warning-foreground" : undefined}>
          {plugin.error || plugin.description || plugin.dir}
        </span>
      }
      control={
        <Switch
          checked={enabled}
          disabled={Boolean(plugin.error)}
          onCheckedChange={(on) => void updatePlugin(nodeId, settings, plugin.id, { enabled: on })}
          aria-label={tr("Enable {0}", plugin.title)}
        />
      }
    >
      {plugin.settings.length > 0 && (
        <Collapsible defaultOpen={enabled && missingReq}>
          <CollapsibleTrigger className="mt-1.5 flex items-center gap-1 text-muted-foreground text-xs hover:text-foreground [&[data-panel-open]>svg]:rotate-90">
            <ChevronRightIcon className="size-3.5 transition-transform" />
            {tr("Configuration")}
          </CollapsibleTrigger>
          <CollapsiblePanel>
            <div className="flex max-w-2xl flex-col gap-3 pt-3">
              {plugin.settings.map((field) => (
                <PluginFieldInput
                  key={field.key}
                  field={field}
                  value={draft[field.key] ?? ""}
                  onChange={(val) => setDraft((prev) => ({ ...prev, [field.key]: val }))}
                />
              ))}
              <div className="flex items-center gap-2 pt-1">
                <Button size="sm" variant="outline" disabled={!dirty || saving} onClick={() => void saveValues()}>
                  {saving ? tr("Saving…") : tr("Save")}
                </Button>
                <span className="text-muted-foreground text-xs">
                  {tr("Changes apply to new sessions (or after restarting an active agent).")}
                </span>
              </div>
            </div>
          </CollapsiblePanel>
        </Collapsible>
      )}
    </SettingsRow>
  );
}

function PluginFieldInput({
  field,
  value,
  onChange,
}: {
  field: PluginSettingField;
  value: string;
  onChange: (next: string) => void;
}) {
  const [revealed, setRevealed] = useState(false);

  if (field.type === "boolean") {
    const checked = value === "true" || value === "1";
    return (
      <div className="flex items-center justify-between gap-4">
        <div className="flex flex-col gap-0.5">
          <span className="text-xs font-medium">
            {field.label}
            {field.required && <span className="text-destructive"> *</span>}
          </span>
          {field.description && <span className="text-muted-foreground text-xs">{field.description}</span>}
        </div>
        <Switch checked={checked} onCheckedChange={(on) => onChange(on ? "true" : "false")} aria-label={field.label} />
      </div>
    );
  }

  return (
    <label className="flex flex-col gap-1">
      <span className="text-xs font-medium">
        {field.label}
        {field.required && <span className="text-destructive"> *</span>}
      </span>
      {field.type === "select" && field.options.length > 0 ? (
        <select
          value={value || field.defaultValue}
          onChange={(e) => onChange(e.target.value)}
          className="h-8 rounded-md border border-input bg-background px-2 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {field.options.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label || opt.value}
            </option>
          ))}
        </select>
      ) : field.type === "secret" ? (
        <div className="flex gap-1.5">
          <Input
            type={revealed ? "text" : "password"}
            value={value}
            onChange={(e) => onChange(e.target.value)}
            placeholder={field.placeholder}
            autoComplete="off"
            className="h-8 font-mono text-xs"
          />
          <Button
            type="button"
            size="icon-sm"
            variant="outline"
            onClick={() => setRevealed((r) => !r)}
            aria-label={revealed ? tr("Hide secret") : tr("Show secret")}
          >
            {revealed ? <EyeOffIcon className="size-3.5" /> : <EyeIcon className="size-3.5" />}
          </Button>
        </div>
      ) : (
        <Input
          type={field.type === "number" ? "number" : "text"}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder}
          className="h-8 font-mono text-xs"
        />
      )}
      {field.description && <span className="text-muted-foreground text-xs">{field.description}</span>}
    </label>
  );
}
