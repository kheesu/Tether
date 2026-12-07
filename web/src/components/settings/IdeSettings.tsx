import { useMatches, useNavigate, useParams } from "@tanstack/react-router";
import { ArrowUpRightIcon } from "lucide-react";

import { projectsByRecency } from "~/components/ide/ProjectPicker";
import { ideLink } from "~/components/ide/route";
import { Button } from "~/components/ui/button";
import { IDE_SETTINGS_URI } from "~/lib/ideSettings";
import { panes, wsKey } from "~/state/panes";
import { useAppStore } from "~/state/store";
import { toast } from "~/state/toast";

import { SettingSegmented, SettingSelect, SettingSwitch } from "./controls";
import { useCloseSettings } from "./navigation";
import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function IdeSettings() {
  const openSettingsJson = useOpenSettingsJson();

  return (
    <>
      <SettingsSection
        title={tr("Workbench layout")}
        action={
          <Button variant="outline" size="xs" onClick={openSettingsJson}>{tr("Open settings.json")}<ArrowUpRightIcon className="size-3.5" />
          </Button>
        }
      >
        <SettingsRow
          id="ide-activity-bar-location"
          title={tr("Activity bar position")}
          description={tr("Where the icons for Explorer, Search, Source control and other views go.")}
          setting="ideActivityBarLocation"
          control={
            <SettingSelect
              setting="ideActivityBarLocation"
              options={[
                { value: "top", label: tr("Top, horizontal") },
                { value: "default", label: tr("Left, vertical") },
                { value: "hidden", label: tr("Hidden") },
              ]}
            />
          }
        />
        <SettingsRow
          id="ide-side-bar-location"
          title={tr("Primary sidebar position")}
          description={tr("Left/right arrangement of the primary sidebar and the agent chat.")}
          setting="ideSideBarLocation"
          control={
            <SettingSegmented
              setting="ideSideBarLocation"
              options={[
                { value: "left", label: tr("Left side") },
                { value: "right", label: tr("Right side") },
              ]}
            />
          }
        />
        <SettingsRow
          id="ide-status-bar-visible"
          title={tr("Show status bar")}
          description={tr("Show machine status, branch and editor info at the bottom of the IDE window.")}
          setting="ideStatusBarVisible"
          control={<SettingSwitch setting="ideStatusBarVisible" aria-label={tr("Show status bar")} />}
        />
        <SettingsRow
          id="ide-menu-bar-visibility"
          title={tr("Menu bar display")}
          description={tr("How the File, Edit, View and other menus show in the top bar.")}
          setting="ideMenuBarVisibility"
          control={
            <SettingSelect
              setting="ideMenuBarVisibility"
              options={[
                { value: "classic", label: tr("Classic") },
                { value: "compact", label: tr("Compact") },
                { value: "hidden", label: tr("Hidden") },
              ]}
            />
          }
        />
        <SettingsRow
          id="ide-aux-default-visible"
          title={tr("Show chat by default")}
          description={tr("Open the agent chat when the IDE window opens.")}
          setting="ideAuxDefaultVisible"
          control={<SettingSwitch setting="ideAuxDefaultVisible" aria-label={tr("Show chat by default")} />}
        />
        <SettingsRow
          id="ide-panel-default-visible"
          title={tr("Show terminal panel by default")}
          description={tr("Open the bottom terminal panel when the IDE window opens.")}
          setting="idePanelDefaultVisible"
          control={<SettingSwitch setting="idePanelDefaultVisible" aria-label={tr("Show terminal panel by default")} />}
        />
      </SettingsSection>
      <SettingsSection title={tr("Built-in editor")}>
        <SettingsRow
          id="editor-tab-size"
          title={tr("Tab size")}
          description={tr("Spaces per tab stop. Files that already have indentation keep their own; this applies only when it can't be detected.")}
          setting="editorTabSize"
          control={
            <SettingSelect
              setting="editorTabSize"
              options={([2, 4, 8] as const).map((n) => ({ value: n, label: tr("{0} spaces", n) }))}
            />
          }
        />
        <SettingsRow
          id="editor-insert-spaces"
          title={tr("Indent using spaces")}
          description={tr("Tab inserts spaces; turn off to insert tabs. Also applies only when the file's indentation can't be detected.")}
          setting="editorInsertSpaces"
          control={<SettingSwitch setting="editorInsertSpaces" aria-label={tr("Indent using spaces")} />}
        />
        <SettingsRow
          id="editor-minimap"
          title={tr("Minimap")}
          description={tr("Show a code overview on the right of the editor.")}
          setting="editorMinimap"
          control={<SettingSwitch setting="editorMinimap" aria-label={tr("Minimap")} />}
        />
        <SettingsRow
          id="editor-sticky-scroll"
          title={tr("Sticky scroll")}
          description={tr("Pin the current scope's headings at the top while scrolling.")}
          setting="editorStickyScroll"
          control={<SettingSwitch setting="editorStickyScroll" aria-label={tr("Sticky scroll")} />}
        />
      </SettingsSection>
    </>
  );
}

function useOpenSettingsJson() {
  const navigate = useNavigate();
  const params = useParams({ strict: false });
  const inIde = useMatches({ select: (ms) => ms.some((m) => m.routeId.startsWith("/ide")) });
  const close = useCloseSettings();

  return () => {
    const state = useAppStore.getState();
    const nodeId = params.node;
    if (inIde && nodeId && params.workspace) {
      const workspaceName = `workspaces/${params.workspace}`;
      panes.showFile(wsKey(nodeId, workspaceName), IDE_SETTINGS_URI);
      close();
      return;
    }
    if (nodeId && params.session) {
      const sessionName = `sessions/${params.session}`;
      const session = state.nodes[nodeId]?.sessions[sessionName];
      if (session) {
        panes.showFile(wsKey(nodeId, session.workspace), IDE_SETTINGS_URI);
        void navigate(ideLink(nodeId, session.workspace, sessionName));
        return;
      }
    }
    const recent = projectsByRecency(state.nodes, state.nodeOrder)[0];
    if (recent) {
      panes.showFile(wsKey(recent.nodeId, recent.workspace.name), IDE_SETTINGS_URI);
      void navigate(ideLink(recent.nodeId, recent.workspace.name));
      return;
    }
    toast(tr("Open a project first"), tr("Add at least one workspace to edit settings.json in the IDE."));
  };
}
