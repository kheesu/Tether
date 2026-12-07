import { create } from "@bufbuild/protobuf";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { NodeSchema } from "@tether/proto/hub/v1/node";
import { SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import { resetAppStore, useAppStore } from "~/state/store";

import { AgentRoleBadge } from "./SessionRow";

vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ sessions: {} }) }));
vi.mock("~/state/store", async (importOriginal) => {
  const actual = await importOriginal<typeof import("~/state/store")>();
  return {
    ...actual,
    useAppStore: Object.assign(
      <T,>(selector: (s: ReturnType<typeof actual.useAppStore.getState>) => T): T => selector(actual.useAppStore.getState()),
      actual.useAppStore,
    ),
  };
});

afterEach(() => {
  resetAppStore();
});

describe("AgentRoleBadge", () => {
  it("labels top-level sessions as 主代理 and includes child count in tooltip", () => {
    const main = create(SessionSchema, { name: "sessions/root", title: "总控", state: SessionState.RUNNING });
    const html = renderToStaticMarkup(<AgentRoleBadge nodeId="n1" session={main} childCount={3} />);
    expect(html).toContain("主代理");
    expect(html).toContain('title="主代理 · 3 个子代理"');
  });

  it("labels delegated sessions as 子代理 and includes parent title in tooltip", () => {
    const parent = create(SessionSchema, { name: "sessions/root", title: "改名Tether重写文档和wiki", state: SessionState.RUNNING });
    const child = create(SessionSchema, {
      name: "sessions/sub1",
      title: "Wiki A: 新手指引",
      state: SessionState.RUNNING,
      parent: { nodeId: "n1", session: "sessions/root", hopCount: 0 },
    });
    useAppStore.setState({
      nodeOrder: ["n1"],
      nodes: {
        n1: {
          node: create(NodeSchema, { name: "nodes/n1", title: "vps-89" }),
          agents: [],
          workspaces: {},
          sessions: { [parent.name]: parent, [child.name]: child },
          terminals: {},
          browserTabs: {},
          tasks: {},
          settings: undefined,
          rateLimits: {},
        },
      },
    });
    const html = renderToStaticMarkup(<AgentRoleBadge nodeId="n1" session={child} />);
    expect(html).toContain("子代理");
    expect(html).toContain('title="子代理 · 主代理：改名Tether重写文档和wiki"');
  });
});
