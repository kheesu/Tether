import { NodeKind } from "@trizano/proto/hub/v1/node";

import { keysLabel } from "~/lib/keybindings";
import { defaultEditorHost, EDITORS } from "~/lib/openIn";
import { setSetting, useSetting } from "~/lib/settings";
import { useAppStore } from "~/state/store";

import { SettingSelect, TextField } from "./controls";
import { useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function EditorSettings() {
  const online = useOnlineNodes();
  return (
    <>
      <SettingsSection title={tr("External editor")}>
        <SettingsRow
          id="editor"
          title={tr("Preferred editor")}
          description={tr("Used by default for \"Open in …\" in the title bar, {0} and menus everywhere.", keysLabel("mod+o"))}
          setting="editor"
          control={
            <SettingSelect
              setting="editor"
              options={EDITORS.map((e) => ({
                value: e.id,
                label: (
                  <span className="flex items-center gap-2">
                    <e.icon className="size-4" />
                    {e.title}
                  </span>
                ),
              }))}
            />
          }
        />
      </SettingsSection>
      <SettingsSection id="editor-hosts" title={tr("SSH host")}>
        {online.length === 0 ? <SettingsEmpty>{tr("No machines online")}</SettingsEmpty> : online.map((id) => <HostRow key={id} nodeId={id} />)}
      </SettingsSection>
    </>
  );
}

function HostRow({ nodeId }: { nodeId: string }) {
  const node = useAppStore((s) => s.nodes[nodeId]!.node);
  const hosts = useSetting("editorHosts");
  const save = (host: string) => {
    const { [nodeId]: _, ...rest } = hosts;
    setSetting("editorHosts", host ? { ...rest, [nodeId]: host } : rest);
  };
  return (
    <SettingsRow
      id={`editor-host-${nodeId}`}
      title={node.title}
      description={
        node.kind === NodeKind.REVERSE
          ? tr("{0} connects to the hub on its own and has no default SSH address. If this device can SSH to it over the LAN or Tailscale, enter its SSH host name or user@host here.", node.title)
          : node.wslDistro
            ? tr("{0} is in the WSL distribution {1}: on its Windows machine, open it with VS Code's WSL extension; on other devices, enter a host name or user@host from this device's SSH config that reaches the distribution directly.", node.title, node.wslDistro)
            : tr("The host name or user@host in this device's SSH config that reaches {0}. VS Code needs the Remote-SSH extension.", node.title)
      }
      control={
        <TextField
          value={hosts[nodeId] ?? ""}
          onCommit={save}
          placeholder={
            node.kind === NodeKind.REVERSE
              ? tr("Not set (node connects in)")
              : node.wslDistro && !node.sshHost
                ? tr("Local WSL {0}", node.wslDistro)
                : (defaultEditorHost(node) ?? tr("This machine"))
          }
          aria-label={tr("SSH host for {0}", node.title)}
        />
      }
    />
  );
}
