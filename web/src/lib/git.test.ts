import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { GitStatusSchema } from "@tether/proto/node/v1/git";
import { SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import { useAppStore, type NodeData } from "~/state/store";

const getGitStatus = vi.hoisted(() => vi.fn());
const switchBranchRpc = vi.hoisted(() => vi.fn());
vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ git: { getGitStatus, switchBranch: switchBranchRpc } }) }));
vi.mock("~/state/toast", () => ({ attempt: (_: string, run: () => Promise<unknown>) => run().catch(() => undefined) }));

vi.stubGlobal("window", Object.assign(new EventTarget(), { localStorage: { getItem: () => null, setItem: () => {} } }));
vi.stubGlobal("document", Object.assign(new EventTarget(), { visibilityState: "visible" }));

const { switchBranch, watchGit } = await import("./git");

const status = (branch: string) => create(GitStatusSchema, { repository: true, branch });
const session = (state: SessionState, rev: bigint, workspace = "workspaces/w") =>
  create(SessionSchema, { name: "sessions/s", workspace, state, rev });
const setSession = (s: ReturnType<typeof session>) =>
  useAppStore.setState({ nodes: { n: { sessions: { [s.name]: s } } as unknown as NodeData } });
/** Lets the mocked fetches resolve; the timers are fake. */
const flush = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  getGitStatus.mockReset().mockResolvedValue({ status: status("main") });
  setSession(session(SessionState.IDLE, 1n));
});

afterEach(() => vi.useRealTimers());

describe("watchGit", () => {
  it("fetches for the first watcher only, and again when the window comes back", async () => {
    const stop = [watchGit("n", "workspaces/w", ""), watchGit("n", "workspaces/w", "")];
    expect(getGitStatus).toHaveBeenCalledTimes(1);
    expect(getGitStatus).toHaveBeenCalledWith({ workspace: "workspaces/w", worktree: "" });
    await flush();
    window.dispatchEvent(new Event("focus"));
    expect(getGitStatus).toHaveBeenCalledTimes(2);
    stop.forEach((s) => s());
    window.dispatchEvent(new Event("focus"));
    expect(getGitStatus).toHaveBeenCalledTimes(2);
  });

  it("fetches when a session of the workspace ends its turn, and after its edits settle during one", async () => {
    const stop = watchGit("n", "workspaces/w", "");
    await flush();
    setSession(session(SessionState.RUNNING, 2n));
    setSession(session(SessionState.RUNNING, 3n));
    expect(getGitStatus).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1_500);
    expect(getGitStatus).toHaveBeenCalledTimes(2);
    await flush();
    setSession(session(SessionState.IDLE, 4n));
    expect(getGitStatus).toHaveBeenCalledTimes(3);
    await flush();
    setSession(session(SessionState.RUNNING, 5n, "workspaces/other"));
    setSession(session(SessionState.IDLE, 6n, "workspaces/other"));
    vi.advanceTimersByTime(1_500);
    expect(getGitStatus).toHaveBeenCalledTimes(3);
    stop();
  });

  it("fetches once more when asked during a fetch", async () => {
    let answer!: (v: unknown) => void;
    getGitStatus.mockReturnValueOnce(new Promise((r) => (answer = r)));
    const stop = watchGit("n", "workspaces/w", "");
    setSession(session(SessionState.RUNNING, 2n));
    setSession(session(SessionState.IDLE, 3n));
    setSession(session(SessionState.RUNNING, 4n));
    setSession(session(SessionState.IDLE, 5n));
    expect(getGitStatus).toHaveBeenCalledTimes(1);
    answer({ status: status("main") });
    await flush();
    expect(getGitStatus).toHaveBeenCalledTimes(2);
    stop();
  });
});

describe("coming back to the window", () => {
  it("fetches once though both focus and visibilitychange say so", async () => {
    const stop = watchGit("n", "workspaces/w", "");
    await flush();
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
    expect(getGitStatus).toHaveBeenCalledTimes(2);
    await flush();
    expect(getGitStatus).toHaveBeenCalledTimes(2);
    stop();
  });
});

describe("switchBranch", () => {
  it("returns the node's new status, or undefined when it refused", async () => {
    switchBranchRpc.mockResolvedValueOnce({ status: status("feature") });
    expect((await switchBranch("n", "workspaces/w", "", "feature"))?.branch).toBe("feature");
    expect(switchBranchRpc).toHaveBeenCalledWith({ workspace: "workspaces/w", worktree: "", branch: "feature", create: undefined });
    switchBranchRpc.mockRejectedValueOnce(new Error("busy"));
    expect(await switchBranch("n", "workspaces/w", "", "x", true)).toBeUndefined();
  });
});
