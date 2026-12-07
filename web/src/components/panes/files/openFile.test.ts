import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { NodeSchema } from "@tether/proto/hub/v1/node";
import { ReadExternalFileResponseSchema } from "@tether/proto/node/v1/file";
import { SessionSchema } from "@tether/proto/node/v1/session";
import { WorkspaceSchema } from "@tether/proto/node/v1/workspace";

import { usePanes } from "~/state/panes";
import { useToastStore } from "~/state/toast";

import { takeExternal } from "./files";
import { openSessionFile, type FileOpener } from "./openFile";

const readExternalFile = vi.fn();
vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ files: { readExternalFile } }) }));
vi.mock("~/components/session/SessionActions", () => ({ copyText: vi.fn() }));

const at: FileOpener = {
  nodeId: "n1",
  node: create(NodeSchema, { name: "nodes/n1", info: { homeDir: "/home/me", user: "me" } }),
  session: create(SessionSchema, { name: "sessions/s1", workspace: "workspaces/w1" }),
  workspace: create(WorkspaceSchema, { name: "workspaces/w1", path: "/home/me/proj" }),
  scope: "n1/sessions/s1",
  canOpenIn: true,
};
const files = () => usePanes.getState().files["n1/workspaces/w1"];

beforeEach(() => {
  readExternalFile.mockReset();
  useToastStore.setState({ toasts: [] });
});

describe("openSessionFile", () => {
  it("opens a workspace file in its tree without asking the node", async () => {
    await openSessionFile(at, "/home/me/proj/web/x.ts", 12);
    expect(files()).toMatchObject({ active: "web/x.ts", line: 12 });
    expect(readExternalFile).not.toHaveBeenCalled();
  });

  it("opens the workspace itself as the tree, without a tab", async () => {
    usePanes.setState({ files: {} });
    await openSessionFile(at, "/home/me/proj");
    await openSessionFile(at, "./");
    expect(files()).toBeUndefined();
    expect(readExternalFile).not.toHaveBeenCalled();
  });

  it("opens an agent's plan outside the workspace as a read-only tab, read once", async () => {
    const plan = create(ReadExternalFileResponseSchema, { mimeType: "text/markdown", text: "# 计划" });
    readExternalFile.mockResolvedValue(plan);
    await openSessionFile(at, "~/.gemini/antigravity-cli/brain/b1/plan.md");
    expect(readExternalFile).toHaveBeenCalledWith({ path: "~/.gemini/antigravity-cli/brain/b1/plan.md" });
    expect(files()!.active).toBe("~/.gemini/antigravity-cli/brain/b1/plan.md");
    expect(takeExternal("n1", "~/.gemini/antigravity-cli/brain/b1/plan.md")).toBe(plan);
  });

  it("offers to copy the path or open it in the editor when the node refuses it", async () => {
    readExternalFile.mockRejectedValue(new ConnectError("可能含有凭据，不能读取", Code.PermissionDenied));
    await openSessionFile(at, "~/.ssh/config");
    const [t] = useToastStore.getState().toasts;
    expect(t!.title).toBe("无法预览这个文件");
    expect(t!.description).toContain("/home/me/.ssh/config");
    expect(t!.actions.map((a) => a.label)).toEqual(["复制路径", "在 VS Code 中打开"]);
    expect(files()!.active).not.toBe("~/.ssh/config");
  });
});
