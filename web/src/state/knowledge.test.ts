import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { KnowledgeChangedSchema } from "@tether/proto/node/v1/event";
import { NoteSchema, type Note } from "@tether/proto/node/v1/knowledge";

import { wsKey } from "./panes";
import {
  UNDO_DELETE_MS,
  applyKnowledgeChanged,
  refreshKnowledge,
  resetKnowledge,
  scheduleKnowledgeDelete,
  undoKnowledgeDelete,
  useKnowledgeStore,
  watchKnowledge,
} from "./knowledge";

const rpc = vi.hoisted(() => ({
  notes: [] as Note[],
  failGet: false,
  deletedNotes: [] as string[],
}));

vi.mock("~/rpc/client", () => ({
  nodeApi: () => ({
    knowledge: {
      getKnowledge: async () => {
        if (rpc.failGet) throw new Error("node timeout");
        return { notes: rpc.notes, todos: [], plans: [] };
      },
      deleteNote: async ({ name }: { name: string }) => {
        rpc.deletedNotes.push(name);
        return {};
      },
    },
  }),
}));

const note = (id: string, body: string) => create(NoteSchema, { name: `workspaces/w1/notes/${id}`, body });

beforeEach(() => {
  resetKnowledge();
  rpc.notes = [];
  rpc.failGet = false;
  rpc.deletedNotes = [];
});

afterEach(() => {
  vi.useRealTimers();
});

describe("knowledge store", () => {
  it("refreshes watched workspaces on KnowledgeChanged and preserves snapshot when a later load fails", async () => {
    const ws = "workspaces/w1";
    const key = wsKey("n1", ws);
    rpc.notes = [note("1", "第一条")];

    const unwatch = watchKnowledge("n1", ws);
    await vi.waitFor(() => expect(useKnowledgeStore.getState().byWs[key]?.loaded).toBe(true));
    expect(useKnowledgeStore.getState().byWs[key]!.notes.map((n) => n.body)).toEqual(["第一条"]);

    rpc.notes = [note("1", "第一条"), note("2", "第二条")];
    applyKnowledgeChanged("n1", create(KnowledgeChangedSchema, { workspace: ws }));
    await vi.waitFor(() => expect(useKnowledgeStore.getState().byWs[key]!.notes).toHaveLength(2));

    rpc.failGet = true;
    await refreshKnowledge("n1", ws);
    const failed = useKnowledgeStore.getState().byWs[key]!;
    expect(failed.error).toContain("node timeout");
    expect(failed.loaded).toBe(true);
    expect(failed.notes).toHaveLength(2);
    unwatch();
  });

  it("delays DELETE behind an independent undo timer and cancels when undone", async () => {
    vi.useFakeTimers();
    const ws = "workspaces/w1";
    const id1 = scheduleKnowledgeDelete("n1", ws, "note", "workspaces/w1/notes/1", "笔记一");
    const id2 = scheduleKnowledgeDelete("n1", ws, "note", "workspaces/w1/notes/2", "笔记二");

    expect(useKnowledgeStore.getState().pendingDeletes.map((d) => d.name)).toEqual([
      "workspaces/w1/notes/1",
      "workspaces/w1/notes/2",
    ]);
    expect(rpc.deletedNotes).toEqual([]);

    undoKnowledgeDelete(id1);
    expect(useKnowledgeStore.getState().pendingDeletes.map((d) => d.id)).toEqual([id2]);

    await vi.advanceTimersByTimeAsync(UNDO_DELETE_MS);
    expect(rpc.deletedNotes).toEqual(["workspaces/w1/notes/2"]);
    expect(useKnowledgeStore.getState().pendingDeletes).toEqual([]);
  });
});
