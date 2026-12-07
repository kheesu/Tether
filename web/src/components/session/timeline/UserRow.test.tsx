import { create } from "@bufbuild/protobuf";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { AttachmentSchema, PinnedKnowledgeSchema } from "@tether/proto/node/v1/item";

import { UserRow } from "./UserRow";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to }: { children: React.ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

function imageAttachment(id: string) {
  return create(AttachmentSchema, { id, name: `${id}.png`, mimeType: "image/png", size: 1024n });
}

function fileAttachment(id: string) {
  return create(AttachmentSchema, { id, name: `${id}.txt`, mimeType: "text/plain", size: 512n });
}

describe("UserRow", () => {
  it("renders image attachments in a compact single-row strip by default so sticky headers stay short", () => {
    const html = renderToStaticMarkup(
      <UserRow
        nodeId="n1"
        text="看下这几张截图"
        attachments={[imageAttachment("a1"), imageAttachment("a2"), imageAttachment("a3"), imageAttachment("a4")]}
        time={undefined}
        sticky
      />,
    );
    expect(html).toContain("sticky top-0");
    expect(html).toContain("flex-nowrap items-center gap-1.5 overflow-x-auto overflow-y-hidden");
    expect(html).toContain("size-12 rounded-lg sm:size-14");
    expect(html).not.toContain("max-h-52 max-w-64");
    expect(html).toContain('aria-label="展开图片"');
  });

  it("keeps file attachment strips single-row when collapsed and adds an expand trigger when many files exist", () => {
    const html = renderToStaticMarkup(
      <UserRow
        nodeId="n1"
        text="处理这些文件"
        attachments={[fileAttachment("f1"), fileAttachment("f2"), fileAttachment("f3"), fileAttachment("f4")]}
        time={undefined}
        sticky
      />,
    );
    expect(html).toContain("flex-nowrap items-center overflow-x-auto overflow-y-hidden");
    expect(html).toContain('aria-label="展开附件"');
  });

  it("avoids duplicate expand buttons when both images and long text are present", () => {
    const html = renderToStaticMarkup(
      <UserRow
        nodeId="n1"
        text={"第一行\n第二行\n第三行\n第四行\n第五行"}
        attachments={[imageAttachment("a1")]}
        time={undefined}
        sticky
      />,
    );
    expect(html).not.toContain('aria-label="展开图片"');
    expect(html).toContain("line-clamp-4");
    expect(html).toContain(">展开<");
  });

  it("renders attached and detached UserMessage.pinned pills without body text", () => {
    const html = renderToStaticMarkup(
      <UserRow
        nodeId="n1"
        text="继续实现"
        pinned={[
          create(PinnedKnowledgeSchema, { name: "workspaces/w1/notes/n1", title: "锁文件方案", attached: true }),
          create(PinnedKnowledgeSchema, { name: "workspaces/w1/plans/p1", title: "M4 面板", attached: true }),
          create(PinnedKnowledgeSchema, { name: "workspaces/w1/notes/n2", title: "旧方案", attached: false }),
        ]}
        time={undefined}
      />,
    );
    expect(html).toContain("附上了 笔记 锁文件方案、计划 M4 面板");
    expect(html).toContain("已取消挂接");
    expect(html).toContain("line-through");
    expect(html).toContain("笔记 旧方案");
  });
});
