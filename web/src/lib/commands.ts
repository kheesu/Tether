// Unified IDE command registry shared by the top MenuBar and CommandPalette
// (docs/ide.md §17.3). Only real, working commands are included.

import { useMemo } from "react";
import { create } from "zustand";

import type { ProjectScript, Workspace } from "@trizano/proto/node/v1/workspace";

import { activeEditor, editorModels, useEditorStatus } from "~/components/editor";
import { useNavHistory } from "~/components/ide/history";
import { ideLayout, useIdeLayout, type IdeView } from "~/components/ide/layout";
import { closeFileTab, saveFile } from "~/components/panes/files/FileEditor";
import { confirm } from "~/components/ui/confirm";
import { IDE_SETTINGS_URI } from "~/lib/ideSettings";
import { keysOf, run as runCommand } from "~/lib/keybindings";
import { isExternalPath } from "~/lib/paths";
import { isMac } from "~/lib/platform";
import { runScript, SCRIPT_SOURCE_LABELS, scriptsForFile, useScripts, workspaceScripts as filterWorkspaceScripts } from "~/lib/scripts";
import { setSetting, useSetting } from "~/lib/settings";
import { DEFAULT_FILES, panes, useFiles, usePanes, wsKey } from "~/state/panes";
import { tr } from "~/lib/i18n";

export type IdeMenuId = "file" | "edit" | "selection" | "view" | "go" | "run" | "terminal" | "help";

export const IDE_MENUS: readonly { id: IdeMenuId; label: string }[] = [
  { id: "file", label: tr("Files") },
  { id: "edit", label: tr("Edit") },
  { id: "selection", label: tr("Selection") },
  { id: "view", label: tr("View") },
  { id: "go", label: tr("Go") },
  { id: "run", label: tr("Run") },
  { id: "terminal", label: tr("Terminal") },
  { id: "help", label: tr("Help") },
];

export interface IdeCommand {
  id: string;
  menu: IdeMenuId;
  /** Visual group inside the menu; a separator renders whenever group changes. */
  group: number;
  title: string;
  hint?: string;
  badge?: string;
  keywords?: string[];
  keys?: string;
  checked?: boolean;
  disabled?: boolean;
  /** Omitted from the command palette when false. */
  palette?: boolean;
  run(): void;
}

export interface IdeCommandContext {
  hasWorkspace: boolean;
  hasActiveTab: boolean;
  hasEditor: boolean;
  tabCount: number;
  canBack: boolean;
  canForward: boolean;
  sidebar: boolean;
  panel: boolean;
  aux: boolean;
  codeWrap: boolean;
  minimap: boolean;
  fileScripts: readonly ProjectScript[];
  workspaceScripts: readonly ProjectScript[];
  actions: {
    newFile(): void;
    openProject(): void;
    openFolder(): void;
    saveFile(): void;
    closeTab(): void;
    closeAllTabs(): void;
    editorAction(id: string): void;
    openPalette(): void;
    showView(view: IdeView): void;
    toggleSidebar(): void;
    togglePanel(): void;
    toggleAux(): void;
    toggleCodeWrap(): void;
    toggleMinimap(): void;
    navBack(): void;
    navForward(): void;
    openFilePicker(): void;
    runFileScript(script: ProjectScript): void;
    runWorkspaceScript(script: ProjectScript): void;
    newTerminal(): void;
    openShortcuts(): void;
    openSettings(): void;
    openSettingsJson(): void;
  };
}

/** Pure command table builder for both MenuBar and IDE CommandPalette. */
export function buildIdeCommands(ctx: IdeCommandContext): IdeCommand[] {
  const { actions: a } = ctx;
  const replaceKeys = isMac ? "mod+alt+f" : "mod+h";
  const cursorBelowKeys = isMac ? "mod+alt+arrowdown" : "ctrl+alt+arrowdown";
  const commands: IdeCommand[] = [
    // File
    { id: "file.new", menu: "file", group: 1, title: tr("New file"), keywords: ["new", tr("Create")], disabled: !ctx.hasWorkspace, run: a.newFile },
    { id: "file.openProject", menu: "file", group: 1, title: tr("Open project…"), keywords: [tr("Switch project"), tr("Workspaces"), "open"], run: a.openProject },
    { id: "file.openFolder", menu: "file", group: 1, title: tr("Open folder…"), keywords: [tr("Add workspace"), tr("New workspace"), "folder", "workspace"], run: a.openFolder },
    { id: "file.save", menu: "file", group: 2, title: tr("Save"), keys: keysOf("file.save"), keywords: ["save"], disabled: !ctx.hasEditor, run: a.saveFile },
    { id: "file.closeTab", menu: "file", group: 3, title: tr("Close current tab"), keywords: ["close", "tab"], disabled: !ctx.hasActiveTab, run: a.closeTab },
    { id: "file.closeAllTabs", menu: "file", group: 3, title: tr("Close all tabs"), keywords: ["close all"], disabled: ctx.tabCount === 0, run: a.closeAllTabs },

    // Edit
    { id: "edit.undo", menu: "edit", group: 1, title: tr("Undo"), keys: "mod+z", disabled: !ctx.hasEditor, run: () => a.editorAction("undo") },
    { id: "edit.redo", menu: "edit", group: 1, title: tr("Redo"), keys: "mod+shift+z", disabled: !ctx.hasEditor, run: () => a.editorAction("redo") },
    { id: "edit.find", menu: "edit", group: 2, title: tr("Find"), keys: "mod+f", keywords: ["find", tr("Search")], disabled: !ctx.hasEditor, run: () => a.editorAction("actions.find") },
    {
      id: "edit.replace",
      menu: "edit",
      group: 2,
      title: tr("Replace"),
      keys: replaceKeys,
      keywords: ["replace"],
      disabled: !ctx.hasEditor,
      run: () => a.editorAction("editor.action.startFindReplaceAction"),
    },

    // Selection
    { id: "selection.selectAll", menu: "selection", group: 1, title: tr("Select all"), keys: "mod+a", disabled: !ctx.hasEditor, run: () => a.editorAction("editor.action.selectAll") },
    {
      id: "selection.nextMatch",
      menu: "selection",
      group: 2,
      title: tr("Select next occurrence"),
      keys: "mod+d",
      disabled: !ctx.hasEditor,
      run: () => a.editorAction("editor.action.addSelectionToNextFindMatch"),
    },
    {
      id: "selection.cursorBelow",
      menu: "selection",
      group: 2,
      title: tr("Add cursor below"),
      keys: cursorBelowKeys,
      disabled: !ctx.hasEditor,
      run: () => a.editorAction("editor.action.insertCursorBelow"),
    },

    // View
    { id: "view.palette", menu: "view", group: 1, title: tr("Command palette"), keys: keysOf("palette.toggle"), palette: false, run: a.openPalette },
    { id: "view.files", menu: "view", group: 2, title: tr("Explorer"), keys: keysOf("pane.files"), keywords: [tr("File tree"), "explorer"], disabled: !ctx.hasWorkspace, run: () => a.showView("files") },
    { id: "view.search", menu: "view", group: 2, title: tr("Search"), keywords: ["search"], disabled: !ctx.hasWorkspace, run: () => a.showView("search") },
    { id: "view.review", menu: "view", group: 2, title: tr("To review"), keywords: ["review", tr("Edits")], disabled: !ctx.hasWorkspace, run: () => a.showView("review") },
    { id: "view.git", menu: "view", group: 2, title: tr("Source control"), keys: keysOf("pane.diff"), keywords: ["git", "scm", tr("Changes")], disabled: !ctx.hasWorkspace, run: () => a.showView("git") },
    { id: "view.extensions", menu: "view", group: 2, title: tr("Extensions"), keywords: ["extensions", tr("Plugins"), tr("Scripts")], disabled: !ctx.hasWorkspace, run: () => a.showView("extensions") },
    { id: "view.sidebar", menu: "view", group: 3, title: tr("Primary sidebar"), keys: keysOf("sidebar.toggle"), checked: ctx.sidebar, disabled: !ctx.hasWorkspace, run: a.toggleSidebar },
    { id: "view.panel", menu: "view", group: 3, title: tr("bottom panel"), keys: keysOf("pane.terminal"), checked: ctx.panel, disabled: !ctx.hasWorkspace, run: a.togglePanel },
    { id: "view.aux", menu: "view", group: 3, title: tr("Chat panel"), keys: keysOf("pane.toggleArea"), checked: ctx.aux, disabled: !ctx.hasWorkspace, run: a.toggleAux },
    { id: "view.wordWrap", menu: "view", group: 4, title: tr("Word wrap"), keywords: ["wrap"], checked: ctx.codeWrap, run: a.toggleCodeWrap },
    { id: "view.minimap", menu: "view", group: 4, title: tr("Minimap"), keywords: ["minimap"], checked: ctx.minimap, run: a.toggleMinimap },

    // Go
    { id: "go.back", menu: "go", group: 1, title: tr("Back"), keys: keysOf("nav.back"), keywords: [tr("Go back"), "back"], disabled: !ctx.hasWorkspace || !ctx.canBack, run: a.navBack },
    { id: "go.forward", menu: "go", group: 1, title: tr("Forward"), keys: keysOf("nav.forward"), keywords: ["forward"], disabled: !ctx.hasWorkspace || !ctx.canForward, run: a.navForward },
    { id: "go.file", menu: "go", group: 2, title: tr("Go to File"), keys: keysOf("file.picker"), keywords: [tr("jump"), tr("Files")], disabled: !ctx.hasWorkspace, run: a.openFilePicker },
    {
      id: "go.line",
      menu: "go",
      group: 2,
      title: tr("Go to line"),
      keys: "ctrl+g",
      keywords: [tr("jump to line"), "goto line"],
      disabled: !ctx.hasEditor,
      run: () => a.editorAction("editor.action.gotoLine"),
    },

    // Run
    {
      id: "run.file",
      menu: "run",
      group: 1,
      title: ctx.fileScripts.length === 1 ? tr("Run current file ({0})", ctx.fileScripts[0]!.name) : tr("Run current file"),
      keys: keysOf("file.run"),
      keywords: [tr("Scripts"), "run"],
      disabled: !ctx.hasWorkspace || ctx.fileScripts.length === 0,
      run: () => {
        if (ctx.fileScripts.length > 0) a.runFileScript(ctx.fileScripts[0]!);
      },
    },
    ...(ctx.workspaceScripts.length > 0
      ? ctx.workspaceScripts.map((script) => ({
          id: `run.script:${script.id}`,
          menu: "run" as const,
          group: 2,
          title: tr("Run {0}", script.name),
          hint: script.command,
          badge: SCRIPT_SOURCE_LABELS[script.source],
          keywords: [tr("Tasks"), tr("Scripts"), ...(SCRIPT_SOURCE_LABELS[script.source] ? [SCRIPT_SOURCE_LABELS[script.source]!] : [])],
          run: () => a.runWorkspaceScript(script),
        }))
      : [
          {
            id: "run.task",
            menu: "run" as const,
            group: 2,
            title: tr("Run task"),
            disabled: true,
            palette: false,
            run: () => {},
          },
        ]),

    // Terminal
    { id: "terminal.new", menu: "terminal", group: 1, title: tr("New terminal"), keys: keysOf("terminal.new"), disabled: !ctx.hasWorkspace, run: a.newTerminal },
    { id: "terminal.toggle", menu: "terminal", group: 1, title: tr("Toggle terminal panel"), keys: keysOf("pane.terminal"), disabled: !ctx.hasWorkspace, run: a.togglePanel },

    // Help
    { id: "help.shortcuts", menu: "help", group: 1, title: tr("Keyboard shortcuts"), keys: keysOf("shortcuts.show"), run: a.openShortcuts },
    { id: "help.settings", menu: "help", group: 1, title: tr("Settings"), keys: keysOf("settings.open"), keywords: [tr("Preferences"), tr("Options")], run: a.openSettings },
    {
      id: "help.settingsJson",
      menu: "help",
      group: 1,
      title: tr("Open settings.json"),
      keywords: ["settings.json", "json", tr("Preferences"), tr("Configure")],
      disabled: !ctx.hasWorkspace,
      run: a.openSettingsJson,
    },
  ];
  return commands;
}

// --- Shared lightweight signals between IDE window components and commands ---

let projectPickerOpener: (() => void) | undefined;

export function registerProjectPickerOpener(open: () => void): () => void {
  projectPickerOpener = open;
  return () => {
    if (projectPickerOpener === open) projectPickerOpener = undefined;
  };
}

export function openProjectPicker() {
  projectPickerOpener?.();
}

let addWorkspaceOpener: (() => void) | undefined;

export function registerAddWorkspaceOpener(open: () => void): () => void {
  addWorkspaceOpener = open;
  return () => {
    if (addWorkspaceOpener === open) addWorkspaceOpener = undefined;
  };
}

export function openAddWorkspace() {
  addWorkspaceOpener?.();
}

export const useNewFileSignal = create<{ wsKey: string; nonce: number } | null>(() => null);

export function requestNewFile(key: string) {
  ideLayout.set({ view: "files", sidebar: true });
  useNewFileSignal.setState((s) => ({ wsKey: key, nonce: (s?.nonce ?? 0) + 1 }));
}

export function consumeNewFileSignal() {
  useNewFileSignal.setState(null);
}

async function closeAllFileTabs(key: string) {
  const { tabs } = usePanes.getState().files[key] ?? DEFAULT_FILES;
  if (tabs.length === 0) return;
  const dirty = editorModels.dirtyPaths(key).filter((p) => tabs.includes(p));
  if (dirty.length > 0) {
    const yes = await confirm({
      title: tr("Discard unsaved changes to {0} files and close all tabs?", dirty.length),
      description: tr("Unsaved edits will be lost after closing."),
      action: tr("Discard all and close"),
      destructive: true,
    });
    if (!yes) return;
  }
  for (const path of tabs) {
    if (!isExternalPath(path)) editorModels.close(key, path);
    panes.closeFile(key, path);
  }
}

export interface IdeTarget {
  nodeId: string;
  workspace: Workspace;
  scope: string;
}

/** React hook returning the unified IDE commands for either the welcome page or an open project. */
export function useIdeCommands(target: IdeTarget | undefined): IdeCommand[] {
  const key = target ? wsKey(target.nodeId, target.workspace.name) : "";
  const layout = useIdeLayout();
  const files = useFiles(key);
  const editorStatus = useEditorStatus();
  const nav = useNavHistory(key);
  const codeWrap = useSetting("codeWrap");
  const minimap = useSetting("editorMinimap");
  const { scripts } = useScripts(target?.nodeId ?? "", target?.workspace.name);

  const active = target ? files.active : null;
  const hasEditor = target !== undefined && editorStatus !== null && editorStatus.wsKey === key && editorStatus.path === active;
  const fileScripts = useMemo(() => (target && active && !isExternalPath(active) ? scriptsForFile(scripts, active) : []), [target, scripts, active]);
  const wsScripts = useMemo(() => (target ? filterWorkspaceScripts(scripts) : []), [target, scripts]);

  return useMemo(
    () =>
      buildIdeCommands({
        hasWorkspace: target !== undefined,
        hasActiveTab: active !== null,
        hasEditor,
        tabCount: target ? files.tabs.length : 0,
        canBack: nav.canBack,
        canForward: nav.canForward,
        sidebar: layout.sidebar,
        panel: layout.panel,
        aux: layout.aux,
        codeWrap,
        minimap,
        fileScripts,
        workspaceScripts: wsScripts,
        actions: {
          newFile: () => target && requestNewFile(key),
          openProject: openProjectPicker,
          openFolder: openAddWorkspace,
          saveFile: () => target && active && saveFile(key, active),
          closeTab: () => target && active && void closeFileTab(key, active),
          closeAllTabs: () => target && void closeAllFileTabs(key),
          editorAction: (id) => activeEditor.trigger(id),
          openPalette: () => runCommand("palette.toggle"),
          showView: (view) => ideLayout.set({ view, sidebar: true }),
          toggleSidebar: () => ideLayout.toggle("sidebar"),
          togglePanel: () => ideLayout.toggle("panel"),
          toggleAux: () => ideLayout.toggle("aux"),
          toggleCodeWrap: () => setSetting("codeWrap", !codeWrap),
          toggleMinimap: () => setSetting("editorMinimap", !minimap),
          navBack: () => runCommand("nav.back"),
          navForward: () => runCommand("nav.forward"),
          openFilePicker: () => runCommand("file.picker"),
          runFileScript: (script) => {
            if (!target || !active) return;
            ideLayout.set({ panel: true });
            void runScript(target.nodeId, target.scope, target.workspace, script, {
              file: active,
              line: editorModels.cursorLine(key, active),
            });
          },
          runWorkspaceScript: (script) => {
            if (!target) return;
            ideLayout.set({ panel: true });
            void runScript(target.nodeId, target.scope, target.workspace, script);
          },
          newTerminal: () => runCommand("terminal.new"),
          openShortcuts: () => runCommand("shortcuts.show"),
          openSettings: () => runCommand("settings.open"),
          openSettingsJson: () => target && panes.showFile(key, IDE_SETTINGS_URI),
        },
      }),
    [target, key, active, hasEditor, files.tabs.length, nav.canBack, nav.canForward, layout.sidebar, layout.panel, layout.aux, codeWrap, minimap, fileScripts, wsScripts],
  );
}
