import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { NodeKind, NodeSchema } from "@tether/proto/hub/v1/node";
import { NodeInfoSchema } from "@tether/proto/node/v1/system";

let held: Map<string, string>;

beforeEach(() => {
  held = new Map();
  vi.stubGlobal("window", {
    localStorage: {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
      removeItem: (k: string) => void held.delete(k),
    },
    addEventListener: () => {},
    removeEventListener: () => {},
  });
  vi.stubGlobal("location", { hostname: "localhost" });
  vi.resetModules();
});

const load = () => import("./openIn");
const hex = (s: string) => Array.from(new TextEncoder().encode(s), (b) => b.toString(16).padStart(2, "0")).join("");

describe("openInUrl", () => {
  it("opens on this machine through file URLs", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: null, path: "/home/u/app", directory: true })).toBe("vscode://file/home/u/app");
    expect(openInUrl("vscode", { host: null, path: "/home/u/app/a.go", directory: false })).toBe("vscode://file/home/u/app/a.go");
    expect(openInUrl("cursor", { host: null, path: "/home/u/app/a.go", line: 12, directory: false })).toBe(
      "cursor://file/home/u/app/a.go:12:1",
    );
    expect(openInUrl("zed", { host: null, path: "/home/u/app", directory: true })).toBe("zed://file/home/u/app");
  });

  it("opens folders and files over Remote-SSH, each VS Code kind with its scheme", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: "devbox", path: "/home/u/app", directory: true })).toBe(
      "vscode://vscode-remote/ssh-remote+devbox/home/u/app?windowId=_blank",
    );
    expect(openInUrl("windsurf", { host: "devbox", path: "/home/u/app/a.go", directory: false })).toBe(
      "windsurf://vscode-remote/ssh-remote+devbox/home/u/app/a.go:1:1",
    );
    expect(openInUrl("vscode-insiders", { host: "root@1.2.3.4", path: "/srv/a.go", line: 7, directory: false })).toBe(
      "vscode-insiders://vscode-remote/ssh-remote+root%401.2.3.4/srv/a.go:7:1",
    );
  });

  it("opens over ssh in Zed, at the line, with the port's colon kept", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("zed", { host: "root@1.2.3.4", path: "/srv/app", directory: true })).toBe("zed://ssh/root@1.2.3.4/srv/app");
    expect(openInUrl("zed", { host: "devbox", path: "/srv/a.go", line: 3, directory: false })).toBe("zed://ssh/devbox/srv/a.go:3:1");
    expect(openInUrl("zed", { host: null, path: "/srv/a.go", line: 9, directory: false })).toBe("zed://file/srv/a.go:9:1");
    expect(openInUrl("zed", { host: "me@box:2222", path: "/srv", directory: true })).toBe("zed://ssh/me@box:2222/srv");
    expect(openInUrl("zed", { host: "box:22", path: "/srv", directory: true })).toBe("zed://ssh/box:22/srv");
  });

  it("opens a Windows path as /C:/… with forward slashes", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: null, path: "C:\\Users\\me\\my app\\a.go", line: 3, directory: false })).toBe(
      "vscode://file/C:/Users/me/my%20app/a.go:3:1",
    );
    expect(openInUrl("cursor", { host: "winbox", path: "D:/src/app", directory: true })).toBe(
      "cursor://vscode-remote/ssh-remote+winbox/D:/src/app?windowId=_blank",
    );
    // A backslash is only a character in a POSIX name.
    expect(openInUrl("vscode", { host: null, path: "/tmp/a\\b", directory: false })).toBe("vscode://file/tmp/a%5Cb");
  });

  it("falls back to the first editor for one it does not know", async () => {
    const { editorOf } = await load();
    expect(editorOf("gone" as never).id).toBe("vscode");
  });

  it("encodes each path segment", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: "devbox", path: "/home/u/我的 项目", directory: true })).toBe(
      "vscode://vscode-remote/ssh-remote+devbox/home/u/%E6%88%91%E7%9A%84%20%E9%A1%B9%E7%9B%AE?windowId=_blank",
    );
    expect(openInUrl("zed", { host: null, path: "/a b/c#d", directory: false })).toBe("zed://file/a%20b/c%23d");
  });

  it("sends a destination holding + as hex JSON", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: "me+x@box", path: "/w", directory: true })).toBe(
      `vscode://vscode-remote/ssh-remote+${hex('{"hostName":"box","user":"me+x"}')}/w?windowId=_blank`,
    );
    expect(openInUrl("vscode", { host: "box+1", path: "/w", directory: true })).toBe(
      `vscode://vscode-remote/ssh-remote+${hex('{"hostName":"box+1"}')}/w?windowId=_blank`,
    );
  });
});

describe("WSL", () => {
  it("opens a distribution of this machine through Remote-WSL", async () => {
    const { openInUrl } = await load();
    expect(openInUrl("vscode", { host: null, wsl: "Ubuntu-24.04", path: "/home/u/app", directory: true })).toBe(
      "vscode://vscode-remote/wsl+Ubuntu-24.04/home/u/app?windowId=_blank",
    );
    expect(openInUrl("cursor", { host: null, wsl: "Ubuntu", path: "/home/u/a.go", line: 4, directory: false })).toBe(
      "cursor://vscode-remote/wsl+Ubuntu/home/u/a.go:4:1",
    );
  });

  it("refuses what no editor URL reaches: WSL behind ssh, or Zed", async () => {
    const { openInUrl } = await load();
    expect(() => openInUrl("vscode", { host: "win-pc", wsl: "Ubuntu", path: "/home/u", directory: true })).toThrow(/WSL Ubuntu/);
    expect(() => openInUrl("zed", { host: null, wsl: "Ubuntu", path: "/home/u", directory: true })).toThrow(/WSL Ubuntu/);
  });

  it("targets the node's distribution unless this device names an ssh host for it", async () => {
    const { editorTarget } = await load();
    const wsl = create(NodeSchema, { name: "nodes/wsl-ubuntu", wslDistro: "Ubuntu", info: create(NodeInfoSchema, { user: "u" }) });
    expect(editorTarget(wsl)).toEqual({ host: null, wsl: "Ubuntu" });
    const remote = create(NodeSchema, { name: "nodes/win-pc-ubuntu", sshHost: "win-pc", wslDistro: "Ubuntu" });
    expect(editorTarget(remote)).toEqual({ host: "win-pc", wsl: "Ubuntu" });
    const { setSetting } = await import("./settings");
    setSetting("editorHosts", { "win-pc-ubuntu": "ubuntu-on-win" });
    expect(editorTarget(remote)).toEqual({ host: "ubuntu-on-win" });
  });
});

describe("editorHost", () => {
  const node = (sshHost: string) => create(NodeSchema, { name: "nodes/mac", sshHost, info: create(NodeInfoSchema, { user: "xc" }) });

  it("prefers this device's setting, then the hub's ssh destination", async () => {
    const { editorHost } = await load();
    expect(editorHost(node("vps-hk"))).toBe("vps-hk");
    const { setSetting } = await import("./settings");
    setSetting("editorHosts", { mac: "devbox" });
    expect(editorHost(node("vps-hk"))).toBe("devbox");
  });

  it("reaches the hub's own machine at the page's host, or opens locally on it", async () => {
    const { editorHost } = await load();
    expect(editorHost(node(""))).toBeNull();
    vi.stubGlobal("location", { hostname: "[::1]" });
    expect(editorHost(node(""))).toBeNull();
    vi.stubGlobal("location", { hostname: "mac-mini.tailnet.ts.net" });
    expect(editorHost(node(""))).toBe("xc@mac-mini.tailnet.ts.net");
  });

  it("logs in as ssh's default user on a node that has not reported yet", async () => {
    const { editorHost } = await load();
    vi.stubGlobal("location", { hostname: "mac-mini.tailnet.ts.net" });
    expect(editorHost(create(NodeSchema, { name: "nodes/mac" }))).toBe("mac-mini.tailnet.ts.net");
  });

  it("does not fall back to hubHost for reverse-enrolled nodes", async () => {
    const { defaultEditorHost, editorTarget } = await load();
    const rev = create(NodeSchema, {
      name: "nodes/home-pc",
      kind: NodeKind.REVERSE,
      info: create(NodeInfoSchema, { user: "alice" }),
    });
    expect(defaultEditorHost(rev, "mac-mini.tailnet.ts.net")).toBeNull();
    expect(() => editorTarget(rev, "mac-mini.tailnet.ts.net")).toThrow(/主动接入/);

    const { setSetting } = await import("./settings");
    setSetting("editorHosts", { "home-pc": "alice@home-pc.ts.net" });
    expect(editorTarget(rev, "mac-mini.tailnet.ts.net")).toEqual({ host: "alice@home-pc.ts.net" });
  });
});

describe("openIn", () => {
  const mac = create(NodeSchema, { name: "nodes/mac", info: create(NodeInfoSchema, { user: "xc" }) });

  async function onDesktop(state: { mode: string; activeId: string; hubs: { id: string; url: string }[] }) {
    const opened = vi.fn(async (_url: string) => {});
    vi.doMock("./desktop", () => ({ isDesktop: () => true, getDesktopState: async () => state, desktopOpenExternal: opened }));
    // The desktop page is its own loopback proxy.
    vi.stubGlobal("location", { hostname: "127.0.0.1" });
    const { openIn } = await load();
    return { openIn, opened };
  }

  afterEach(() => void vi.doUnmock("./desktop"));

  it("reaches the desktop app's remote hub at its host, not at the loopback proxy", async () => {
    const { openIn, opened } = await onDesktop({
      mode: "remote",
      activeId: "h2",
      hubs: [
        { id: "h1", url: "https://other.example" },
        { id: "h2", url: "https://mac-mini.tailnet.ts.net" },
      ],
    });
    openIn("vscode", mac, "/Users/xc/app", { directory: true });
    await vi.waitFor(() => expect(opened).toHaveBeenCalled());
    expect(opened).toHaveBeenCalledWith("vscode://vscode-remote/ssh-remote+xc%40mac-mini.tailnet.ts.net/Users/xc/app?windowId=_blank");
  });

  it("opens locally for the desktop app's bundled hub", async () => {
    const { openIn, opened } = await onDesktop({ mode: "standalone", activeId: "", hubs: [] });
    openIn("vscode", mac, "/Users/xc/app/a.go", { line: 4 });
    await vi.waitFor(() => expect(opened).toHaveBeenCalledWith("vscode://file/Users/xc/app/a.go:4:1"));
  });
});
