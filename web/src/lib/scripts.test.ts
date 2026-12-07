import { create } from "@bufbuild/protobuf";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { NodeSchema } from "@tether/proto/hub/v1/node";
import { TerminalSchema, TerminalState } from "@tether/proto/node/v1/terminal";
import { ProjectScriptSchema, WorkspaceSchema } from "@tether/proto/node/v1/workspace";

import { usePanes } from "~/state/panes";
import { useAppStore } from "~/state/store";

import { runScript, scriptsForFile } from "./scripts";

const createTerminal = vi.hoisted(() => vi.fn());
const dirtyPaths = vi.hoisted(() => vi.fn<() => string[]>(() => []));
const saveModel = vi.hoisted(() => vi.fn<() => Promise<void>>());

vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ terminals: { createTerminal } }) }));
vi.mock("~/components/editor", () => ({
  editorModels: {
    dirtyPaths,
    save: saveModel,
  },
}));

const workspace = create(WorkspaceSchema, { name: "workspaces/w" });
const script = create(ProjectScriptSchema, { id: "dev", name: "开发" });
const pyScript = create(ProjectScriptSchema, { id: "repo:py", name: "运行 Python", extensions: [".py"] });
const terminal = (name: string, state: TerminalState, script = "dev") =>
  create(TerminalSchema, { name, workspace: "workspaces/w", script, state, docked: true });

function withTerminals(...terminals: ReturnType<typeof terminal>[]) {
  useAppStore.setState({
    nodes: {
      n1: {
        node: create(NodeSchema, { name: "nodes/n1" }),
        agents: [],
        workspaces: {},
        sessions: {},
        terminals: Object.fromEntries(terminals.map((t) => [t.name, t])),
        browserTabs: {},
        tasks: {},
        settings: undefined,
        rateLimits: {},
      },
    },
  });
}

describe("scriptsForFile", () => {
  const all = [
    create(ProjectScriptSchema, { id: "dev", name: "开发" }),
    create(ProjectScriptSchema, { id: "repo:py", name: "运行 Python", extensions: [".py"] }),
    create(ProjectScriptSchema, { id: "repo:go", name: "测试 Go", extensions: [".go"] }),
    create(ProjectScriptSchema, { id: "repo:ts", name: "运行 TS", extensions: [".ts"] }),
    create(ProjectScriptSchema, { id: "repo:test-ts", name: "运行单测", extensions: [".test.ts"] }),
  ];

  it("picks scripts whose extensions match the file path", () => {
    expect(scriptsForFile(all, "src/main.py").map((s) => s.id)).toEqual(["repo:py"]);
    expect(scriptsForFile(all, "SRC/MAIN.PY").map((s) => s.id)).toEqual(["repo:py"]);
    expect(scriptsForFile(all, "web/src/app.test.ts").map((s) => s.id)).toEqual(["repo:ts", "repo:test-ts"]);
    expect(scriptsForFile(all, "web/src/app.tsx")).toEqual([]);
    expect(scriptsForFile(all, ".py")).toEqual([]);
    expect(scriptsForFile(all, "Makefile")).toEqual([]);
  });
});

describe("runScript", () => {
  // The panes are saved on a timer, to a localStorage these tests do without.
  beforeEach(() => {
    vi.useFakeTimers();
    createTerminal.mockReset();
    dirtyPaths.mockReset().mockReturnValue([]);
    saveModel.mockReset().mockResolvedValue(undefined);
    usePanes.setState({ layouts: {}, terminals: {} });
  });

  it("shows the script's running terminal", async () => {
    withTerminals(
      terminal("terminals/a", TerminalState.EXITED),
      terminal("terminals/b", TerminalState.RUNNING),
      terminal("terminals/c", TerminalState.RUNNING, "test"),
    );
    await runScript("n1", "n1/sessions/s", workspace, script);
    expect(createTerminal).not.toHaveBeenCalled();
    expect(usePanes.getState().terminals["n1/workspaces/w"]).toBe("terminals/b");
    expect(usePanes.getState().layouts["n1/sessions/s"]!.columns[0]!.panes).toEqual(["terminal"]);
  });

  it("starts the script in a new terminal when none runs it", async () => {
    withTerminals(terminal("terminals/a", TerminalState.EXITED));
    createTerminal.mockResolvedValue({ terminal: terminal("terminals/d", TerminalState.RUNNING) });
    await runScript("n1", "n1/sessions/s", workspace, script);
    expect(createTerminal).toHaveBeenCalledWith({ workspace: "workspaces/w", script: "dev", docked: true });
    expect(usePanes.getState().terminals["n1/workspaces/w"]).toBe("terminals/d");
  });

  it("saves unsaved file edits before starting a file script", async () => {
    withTerminals(terminal("terminals/old", TerminalState.RUNNING, "repo:py"));
    const events: string[] = [];
    let dirty = true;
    dirtyPaths.mockImplementation(() => (dirty ? ["src/main.py"] : []));
    saveModel.mockImplementation(async () => {
      events.push("save:start");
      await Promise.resolve();
      dirty = false;
      events.push("save:done");
    });
    createTerminal.mockImplementation(async () => {
      events.push("createTerminal");
      return { terminal: terminal("terminals/run", TerminalState.RUNNING, "repo:py") };
    });

    await runScript("n1", "n1/sessions/s", workspace, pyScript, { file: "src/main.py", line: 12 });

    expect(events).toEqual(["save:start", "save:done", "createTerminal"]);
    expect(saveModel).toHaveBeenCalledWith("n1/workspaces/w", "src/main.py");
    expect(createTerminal).toHaveBeenCalledWith({
      workspace: "workspaces/w",
      script: "repo:py",
      file: "src/main.py",
      line: 12,
      docked: true,
    });
    expect(usePanes.getState().terminals["n1/workspaces/w"]).toBe("terminals/run");
  });

  it("does not run the file script when saving leaves a conflict", async () => {
    withTerminals();
    dirtyPaths.mockReturnValue(["src/main.py"]);
    saveModel.mockResolvedValue(undefined);

    await runScript("n1", "n1/sessions/s", workspace, pyScript, { file: "src/main.py", line: 3 });

    expect(saveModel).toHaveBeenCalledWith("n1/workspaces/w", "src/main.py");
    expect(createTerminal).not.toHaveBeenCalled();
  });
});
