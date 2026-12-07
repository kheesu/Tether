import { create } from "@bufbuild/protobuf";
import { describe, expect, it, vi } from "vitest";

vi.mock("~/rpc/client", () => ({ nodeApi: () => ({}) }));

import { ProjectScriptSchema, ScriptIcon, ScriptSource } from "@tether/proto/node/v1/workspace";

import { buildIdeCommands, IDE_MENUS, type IdeCommandContext } from "./commands";

function makeCtx(overrides: Partial<IdeCommandContext> = {}): IdeCommandContext {
  return {
    hasWorkspace: true,
    hasActiveTab: true,
    hasEditor: true,
    tabCount: 2,
    canBack: true,
    canForward: false,
    sidebar: true,
    panel: false,
    aux: true,
    codeWrap: false,
    minimap: false,
    fileScripts: [],
    workspaceScripts: [],
    actions: {
      newFile: vi.fn(),
      openProject: vi.fn(),
      openFolder: vi.fn(),
      saveFile: vi.fn(),
      closeTab: vi.fn(),
      closeAllTabs: vi.fn(),
      editorAction: vi.fn(),
      openPalette: vi.fn(),
      showView: vi.fn(),
      toggleSidebar: vi.fn(),
      togglePanel: vi.fn(),
      toggleAux: vi.fn(),
      toggleCodeWrap: vi.fn(),
      toggleMinimap: vi.fn(),
      navBack: vi.fn(),
      navForward: vi.fn(),
      openFilePicker: vi.fn(),
      runFileScript: vi.fn(),
      runWorkspaceScript: vi.fn(),
      newTerminal: vi.fn(),
      openShortcuts: vi.fn(),
      openSettings: vi.fn(),
      openSettingsJson: vi.fn(),
    },
    ...overrides,
  };
}

describe("IDE command table", () => {
  it("builds real commands across every menu and omits unimplemented items like auto-save", () => {
    const pyScript = create(ProjectScriptSchema, {
      id: "repo:run-py",
      name: "运行 Python",
      command: "python3 ${file}",
      extensions: [".py"],
      icon: ScriptIcon.UNSPECIFIED,
      source: ScriptSource.REPOSITORY,
    });
    const testScript = create(ProjectScriptSchema, {
      id: "repo:test",
      name: "跑测试",
      command: "go test ./...",
      extensions: [],
      icon: ScriptIcon.TEST,
      source: ScriptSource.REPOSITORY,
    });
    const ctx = makeCtx({ fileScripts: [pyScript], workspaceScripts: [testScript] });
    const cmds = buildIdeCommands(ctx);

    const menus = new Set(cmds.map((c) => c.menu));
    for (const m of IDE_MENUS) expect(menus.has(m.id)).toBe(true);
    expect(cmds.some((c) => c.title.includes("自动保存"))).toBe(false);

    const runFile = cmds.find((c) => c.id === "run.file")!;
    expect(runFile.disabled).toBe(false);
    runFile.run();
    expect(ctx.actions.runFileScript).toHaveBeenCalledWith(pyScript);

    const runWs = cmds.find((c) => c.id === "run.script:repo:test")!;
    expect(runWs.badge).toBe("仓库");
    runWs.run();
    expect(ctx.actions.runWorkspaceScript).toHaveBeenCalledWith(testScript);

    const find = cmds.find((c) => c.id === "edit.find")!;
    find.run();
    expect(ctx.actions.editorAction).toHaveBeenCalledWith("actions.find");
  });

  it("disables workspace and editor commands on the welcome route while keeping global commands active", () => {
    const cmds = buildIdeCommands(makeCtx({ hasWorkspace: false, hasActiveTab: false, hasEditor: false, tabCount: 0, canBack: false }));
    const byId = new Map(cmds.map((c) => [c.id, c]));

    expect(byId.get("file.openProject")!.disabled).toBeFalsy();
    expect(byId.get("help.settings")!.disabled).toBeFalsy();
    expect(byId.get("view.wordWrap")!.disabled).toBeFalsy();
    expect(byId.get("file.new")!.disabled).toBe(true);
    expect(byId.get("file.save")!.disabled).toBe(true);
    expect(byId.get("edit.undo")!.disabled).toBe(true);
    expect(byId.get("go.file")!.disabled).toBe(true);
    expect(byId.get("terminal.new")!.disabled).toBe(true);
  });
});
