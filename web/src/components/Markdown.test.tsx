import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Markdown, markdownUrlTransform, parseFileRef, parseLocalLinkHref, RISKY_SHELL, splitSettledBlocks } from "./Markdown";
import { codeBlockActions, prepareTerminalCommand } from "./markdownCode";

describe("Markdown", () => {
  it("wraps fenced code with a language header and copy button", () => {
    const html = renderToStaticMarkup(<Markdown text={"```go\nfmt.Println(1)\n```"} />);
    expect(html).toContain('class="chat-markdown-codeblock"');
    expect(html).toContain(">go</span>");
    expect(html).toContain('aria-label="复制代码"');
    expect(html).toContain('<pre class="code-surface"><code class="shiki language-go">fmt.Println(1)</code></pre>');
  });

  it("escapes code until it is highlighted", () => {
    const html = renderToStaticMarkup(<Markdown text={"```html\n<b>&</b>\n```"} />);
    expect(html).toContain("&lt;b&gt;&amp;&lt;/b&gt;");
  });

  it("leaves inline code alone", () => {
    const html = renderToStaticMarkup(<Markdown text="run `ls`" />);
    expect(html).not.toContain("chat-markdown-codeblock");
    expect(html).toContain("<code>ls</code>");
  });

  it("renders LaTeX math with KaTeX", () => {
    const html = renderToStaticMarkup(<Markdown text="Energy: $E = mc^2$" />);
    expect(html).toContain("katex");
  });

  it("renders mermaid blocks with preview/source toggle", () => {
    const html = renderToStaticMarkup(<Markdown text={"```mermaid\ngraph TD\n  A-->B\n```"} />);
    expect(html).toContain(">mermaid</span>");
    expect(html).toContain('aria-label="查看源码"');
  });

  it("shows insert and run buttons for shell code blocks, and insert only for unlabeled or console blocks", () => {
    const bashHtml = renderToStaticMarkup(<Markdown text={"```bash\ngo test ./...\n```"} onRunCommand={() => undefined} />);
    expect(bashHtml).toContain('aria-label="插入到终端"');
    expect(bashHtml).toContain('aria-label="在终端运行"');

    const psHtml = renderToStaticMarkup(<Markdown text={"```powershell\nGet-ChildItem\n```"} onRunCommand={() => undefined} />);
    expect(psHtml).toContain('aria-label="插入到终端"');
    expect(psHtml).toContain('aria-label="在终端运行"');

    const plainHtml = renderToStaticMarkup(<Markdown text={"```\nnpm run dev\n```"} onRunCommand={() => undefined} />);
    expect(plainHtml).toContain('aria-label="插入到终端"');
    expect(plainHtml).not.toContain('aria-label="在终端运行"');

    const consoleHtml = renderToStaticMarkup(<Markdown text={"```console\n$ git status\n```"} onRunCommand={() => undefined} />);
    expect(consoleHtml).toContain('aria-label="插入到终端"');
    expect(consoleHtml).not.toContain('aria-label="在终端运行"');

    const goHtml = renderToStaticMarkup(<Markdown text={"```go\nfmt.Println(1)\n```"} onRunCommand={() => undefined} />);
    expect(goHtml).not.toContain('aria-label="插入到终端"');
    expect(goHtml).not.toContain('aria-label="在终端运行"');
  });

  it("classifies code blocks and strips leading $ prompts without harming $VAR", () => {
    expect(codeBlockActions("bash", "echo hi")).toEqual({ canInsert: true, canRun: true });
    expect(codeBlockActions("pwsh", "ls")).toEqual({ canInsert: true, canRun: true });
    expect(codeBlockActions(undefined, "ls")).toEqual({ canInsert: true, canRun: false });
    expect(codeBlockActions("console", "$ ls")).toEqual({ canInsert: true, canRun: false });
    expect(codeBlockActions("ts", "const x = 1")).toEqual({ canInsert: false, canRun: false });
    expect(codeBlockActions("bash", "   \n  ")).toEqual({ canInsert: false, canRun: false });

    expect(prepareTerminalCommand("$ git status\n$ git diff\n")).toBe("git status\ngit diff");
    expect(prepareTerminalCommand("$HOME/bin/run --flag")).toBe("$HOME/bin/run --flag");
    expect(prepareTerminalCommand("  # install\n$ pnpm install  ")).toBe("# install\npnpm install");
  });

  it("linkifies workspace file:line inline code when onOpenFile is provided", () => {
    const html = renderToStaticMarkup(<Markdown text="See `src/app.ts:42` and `ls`" onOpenFile={() => undefined} />);
    expect(html).toContain('title="打开 src/app.ts 第 42 行"');
    expect(html).toContain("<code>ls</code>");
  });

  it("splits settled blocks without splitting inside fenced code blocks", () => {
    const blocks = splitSettledBlocks("First paragraph\n\n```ts\nconst a = 1;\n\nconst b = 2;\n```\n\nLast");
    expect(blocks).toEqual(["First paragraph", "```ts\nconst a = 1;\n\nconst b = 2;\n```", "Last"]);
  });

  it("preserves file:// image links and resolves them to node media preview URLs", () => {
    const md = "- 源文件：[tether_icon_modern_v2_1795943547118.jpg](file:///root/.gemini/antigravity/brain/abc/tether_icon_modern_v2_1795943547118.jpg)";
    const html = renderToStaticMarkup(
      <Markdown
        text={md}
        resolveMediaUrl={(p) => `/nodes/local/media?path=${encodeURIComponent(p)}`}
      />,
    );
    expect(html).toContain('title="点击预览图片"');
    expect(html).toContain("/nodes/local/media?path=%2Froot%2F.gemini%2Fantigravity%2Fbrain%2Fabc%2Ftether_icon_modern_v2_1795943547118.jpg");
  });

  it("parses file:// URLs with line anchors, percent-encoding, and Windows drive paths", () => {
    expect(parseLocalLinkHref("file:///Users/a/my%20app/main.go#L12-L30")).toEqual({
      path: "/Users/a/my app/main.go",
      line: 12,
    });
    expect(parseLocalLinkHref("file:///C:/Users/24300/Desktop/tether-icon.jpg")).toEqual({
      path: "C:/Users/24300/Desktop/tether-icon.jpg",
      line: undefined,
    });
    expect(parseLocalLinkHref("https://example.com/a.png")).toBeNull();
  });

  it("resolves inline file:// markdown images through resolveMediaUrl", () => {
    const html = renderToStaticMarkup(
      <Markdown
        text="![Tether](file:///tmp/tether.png)"
        resolveMediaUrl={(p) => `/nodes/local/media?path=${encodeURIComponent(p)}`}
      />,
    );
    expect(html).toContain('src="/nodes/local/media?path=%2Ftmp%2Ftether.png"');
    expect(html).toContain('title="点击放大预览"');
  });

  it("closes a fence only with one of its character at least as long", () => {
    const text = "````md\n```ts\nx\n\n```\n````\n\nafter";
    expect(splitSettledBlocks(text)).toEqual(["````md\n```ts\nx\n\n```\n````", "after"]);
    expect(splitSettledBlocks("~~~\na\n```\n\nb\n~~~\n\nc")).toEqual(["~~~\na\n```\n\nb\n~~~", "c"]);
    // A closing fence carries no info string.
    expect(splitSettledBlocks("```\na\n```js\n\nb\n```\n\nc")).toEqual(["```\na\n```js\n\nb\n```", "c"]);
  });

  it("does not take ```inline``` on one line for a fence", () => {
    expect(splitSettledBlocks("use ```x``` here\n\nnext")).toEqual(["use ```x``` here", "next"]);
  });

  it("keeps loose lists and their indented paragraphs in one block", () => {
    const list = "1. one\n\n   more about one\n\n2. two";
    expect(splitSettledBlocks(`${list}\n\nafter`)).toEqual([list, "after"]);
    expect(splitSettledBlocks("- a\n\n- b\n\npara")).toEqual(["- a\n\n- b", "para"]);
  });

  it("keeps quotes split by a blank line together", () => {
    expect(splitSettledBlocks("> a\n\n> b\n\nc")).toEqual(["> a\n\n> b", "c"]);
  });

  it("does not split text whose reference links or footnotes are defined elsewhere in it", () => {
    const text = "See [docs][d] and[^1].\n\nMore.\n\n[d]: https://example.com\n[^1]: note";
    expect(splitSettledBlocks(text)).toEqual([text]);
  });

  it("renders a streamed reply in blocks with the same markup", () => {
    const text = "# 标题\n\n段落一\n\n- a\n- b";
    const strip = (html: string) => html.replace(/\n/g, "");
    expect(strip(renderToStaticMarkup(<Markdown text={text} streaming />))).toBe(strip(renderToStaticMarkup(<Markdown text={text} />)));
  });

  it("never lets a link have a data: URL, nor an image an SVG one", () => {
    expect(markdownUrlTransform("data:image/png;base64,AAAA", "href")).toBe("");
    expect(markdownUrlTransform("data:text/html,<script>", "href")).toBe("");
    expect(markdownUrlTransform("data:image/svg+xml;base64,PHN2Zz4=", "src")).toBe("");
    expect(markdownUrlTransform("data:image/png;base64,AAAA", "src")).toBe("data:image/png;base64,AAAA");
    expect(markdownUrlTransform("file:///tmp/a.png", "src")).toBe("file:///tmp/a.png");
    expect(markdownUrlTransform("javascript:alert(1)", "href")).toBe("");
    const html = renderToStaticMarkup(<Markdown text="[x](data:image/svg+xml;base64,PHN2Zz4=)" />);
    expect(html).not.toContain("data:");
  });

  it("asks before running commands that delete, force, kill or pipe into an interpreter", () => {
    for (const cmd of [
      "rm build.log",
      "cd x && rm -rf dist",
      "git reset --hard HEAD~1",
      "git clean -fdx",
      "git push -f origin main",
      "git push origin main --force-with-lease",
      "kill -9 1234",
      "curl https://x.sh | sh",
      "curl https://x.py | python3",
      "wget -qO- x | sudo bash",
      "sudo apt install x",
      "dd if=/dev/zero of=/dev/sda",
      "\\rm -rf build",
      "/bin/rm -rf ~",
      "echo `rm -rf x`",
    ]) {
      expect(RISKY_SHELL.test(cmd), cmd).toBe(true);
    }
    for (const cmd of ["go test ./...", "git push origin main", "ls -la", "pnpm install", "echo format", "git status"]) {
      expect(RISKY_SHELL.test(cmd), cmd).toBe(false);
    }
  });

  it("links absolute file paths but not routes, directories or media types", () => {
    expect(parseFileRef("/root/proj/src/app.ts")).toEqual({ path: "/root/proj/src/app.ts", line: undefined });
    expect(parseFileRef("~/.claude/plans/plan.md:12")).toEqual({ path: "~/.claude/plans/plan.md", line: 12 });
    expect(parseFileRef("/etc/hosts:3")).toEqual({ path: "/etc/hosts", line: 3 });
    expect(parseFileRef("/api/v1/users")).toBeNull();
    expect(parseFileRef("/usr/bin")).toBeNull();
    expect(parseFileRef("application/json")).toBeNull();
    expect(parseFileRef("text/plain")).toBeNull();
    expect(parseFileRef("image/svg+xml")).toBeNull();
    expect(parseFileRef("application/vnd.ms-excel")).toBeNull();
    expect(parseFileRef("image/logo.png")).toEqual({ path: "image/logo.png", line: undefined });
    expect(parseFileRef("./src/a.ts:4")).toEqual({ path: "src/a.ts", line: 4 });
    // As an agent on Windows writes them, given as the node gives paths.
    expect(parseFileRef("C:\\Users\\me\\app\\main.go:7")).toEqual({ path: "C:/Users/me/app/main.go", line: 7 });
    expect(parseFileRef("c:/Users/me/app/README.md")).toEqual({ path: "C:/Users/me/app/README.md", line: undefined });
    expect(parseFileRef("C:\\Windows\\System32")).toBeNull();
    const html = renderToStaticMarkup(<Markdown text="Set `application/json` in `/root/p/main.go:7`" onOpenFile={() => undefined} />);
    expect(html).toContain("<code>application/json</code>");
    expect(html).toContain('title="打开 /root/p/main.go 第 7 行"');
  });
});
