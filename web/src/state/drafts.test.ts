import { beforeEach, describe, expect, it, vi } from "vitest";

let held: Map<string, string>;

beforeEach(() => {
  held = new Map();
  vi.stubGlobal("sessionStorage", {
    getItem: (k: string) => held.get(k) ?? null,
    setItem: (k: string, v: string) => void held.set(k, v),
    removeItem: (k: string) => void held.delete(k),
  });
  vi.resetModules();
});

// Each test loads the module afresh, as a page load would.
const load = () => import("./drafts");
const uploaded = { id: "a1", name: "shot.png", mimeType: "image/png", size: 10 };

describe("drafts", () => {
  it("keep each conversation's text, uploaded attachments and answers across a reload", async () => {
    const d = await load();
    d.updateDraft("n1/sessions/a", (x) => ({
      ...x,
      text: "还没写完",
      attachments: [
        { key: "k1", name: "shot.png", mimeType: "image/png", size: 10, previewUrl: "blob:x", uploaded },
        { key: "k2", name: "big.zip", mimeType: "application/zip", size: 99 },
      ],
      prompt: { item: "p1", index: 1, chosen: [["OAuth"], []], own: ["", ""], collapsed: false },
    }));
    d.updateDraft("n1/sessions/b", (x) => ({ ...x, text: "另一个" }));

    const reloaded = await (vi.resetModules(), load());
    const a = reloaded.draftOf("n1/sessions/a");
    expect(a.text).toBe("还没写完");
    // The upload that had not finished, and the local preview URL, do not outlive the page.
    expect(a.attachments).toEqual([{ key: "k1", name: "shot.png", mimeType: "image/png", size: 10, uploaded }]);
    expect(a.prompt).toMatchObject({ item: "p1", index: 1, chosen: [["OAuth"], []] });
    expect(reloaded.draftOf("n1/sessions/b").text).toBe("另一个");
  });

  it("forget a draft once it is empty", async () => {
    const d = await load();
    d.updateDraft("s", (x) => ({ ...x, text: "x" }));
    d.updateDraft("s", (x) => ({ ...x, text: "" }));
    expect(held.size).toBe(0);
  });

  it("read nothing from a stored draft of another shape", async () => {
    held.set("tether:draft:s", '{"text":3}');
    held.set("tether:draft:t", "not json");
    const d = await load();
    expect(d.draftOf("s")).toEqual({ text: "", attachments: [] });
    expect(d.draftOf("t")).toEqual({ text: "", attachments: [] });
  });
});

describe("unsentText", () => {
  it("keeps what was typed while the message was on its way", async () => {
    const { unsentText } = await load();
    expect(unsentText("修一下", "修一下")).toBe("");
    expect(unsentText("修一下\n再跑测试", "修一下")).toBe("再跑测试");
    expect(unsentText("改过了", "修一下")).toBe("改过了");
  });
});
