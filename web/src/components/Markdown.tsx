import { CheckIcon, CodeIcon, CopyIcon, EyeIcon, Maximize2Icon, PlayIcon, TerminalIcon } from "lucide-react";
import {
  createContext,
  memo,
  use,
  useEffect,
  useId,
  useMemo,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ReactElement,
} from "react";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import rehypeKatex from "rehype-katex";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";

import { SessionState } from "@trizano/proto/node/v1/session";

import { codeBlockActions, prepareTerminalCommand, type TerminalCommandMode } from "~/components/markdownCode";
import { SubagentDoneMark, SubagentSpinner } from "~/components/SubagentMarks";
import { confirm } from "~/components/ui/confirm";
import { Dialog, DialogPopup } from "~/components/ui/dialog";
import { ImageLightbox, type ImageLightboxTarget } from "~/components/ui/ImageLightbox";
import { useCopyToClipboard } from "~/hooks/useCopyToClipboard";
import { desktopOpenExternal, isDesktop } from "~/lib/desktop";
import { isImagePath } from "~/lib/fileIcon";
import type { SubagentRef } from "~/lib/subagents";
import { useHighlightedLines } from "~/lib/highlight";
import { cn } from "~/lib/utils";
import { isExternalPath, slashPath } from "~/lib/paths";
import { useSession } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

type CodeElement = ReactElement<{ className?: string; children?: string }>;

export type MediaUrlResolver = (path: string, opts?: { download?: boolean }) => string | null;

interface MarkdownActions {
  onOpenFile?: (path: string, line?: number) => void;
  /** Opens a `trizano-session://` (or legacy scheme) link to a delegated child session in the subagent overlay. */
  onOpenSubagent?: (ref: SubagentRef) => void;
  onRunCommand?: (command: string, mode?: TerminalCommandMode) => void;
  resolveMediaUrl?: MediaUrlResolver;
  onPreviewImage?: (target: ImageLightboxTarget) => void;
}

const MarkdownActionsContext = createContext<MarkdownActions>({});
/** Whether the segment ends in a code fence the stream has not closed yet. */
const OpenFenceContext = createContext(false);

/** Commands that delete, rewrite history, kill, escalate or pipe into an interpreter ask before they run. */
export const RISKY_SHELL =
  /(?:^|[\s;&|(`/\\])(?:rm|sudo|mkfs(?:\.\w+)?|shutdown|reboot|killall)(?:\s|$)|\bdd\s+if=|\bchmod\s+(?:-R\s+)?777\b|\bgit\s+(?:reset|clean)\b|\bgit\s+push\b.*\s(?:-f|--force)\b|\b(?:kill|pkill)\s+-(?:9|KILL)\b|\|\s*(?:sudo\s+)?(?:sh|bash|zsh|python\d*(?:\.\d+)?|node|perl|ruby)\b|>\s*\/dev\//i;
// Matches file paths with either a slash or an explicit :line suffix (avoids plain words like `ls`).
// On Windows also C:\Users\me\a.go and C:/Users/me/a.go.
const FILE_REF_RE =
  /^([A-Za-z]:[\\/][\w@.-]+(?:[\\/][\w@.-]+)*|(?:~\/|\/|\.{1,2}\/)?[\w@.-]+(?:\/[\w@.-]+)+|[\w.-]+\.[a-zA-Z0-9]{1,8})(?::(\d+)(?:-\d+)?(?::\d+)?)?$/;
// `application/json`, `text/plain`, `image/svg+xml`, `application/vnd.ms-excel` are media types, not paths.
const MIME_RE = /^(?:application|text|image|audio|video|font|multipart|message|model)\/(?:[\w-]+|(?:vnd|x|prs)[.-][\w.+-]+|[\w.-]+\+[\w.-]+)$/i;
const FILE_EXT_RE = /\.[a-zA-Z0-9]{1,8}$/;
const EXTERNAL_PROTO_RE = /^(https?:|mailto:|tel:|javascript:|data:|blob:|#)/i;
const SESSION_LINK_RE = /^trizano-session:\/\/([^/\s]+)\/(sessions\/[^\s#?]+)$/i;

/** Parses `trizano-session://<node>/sessions/<id>` links to delegated child sessions. */
function parseSubagentLinkHref(href: string | undefined): { nodeId: string; session: string } | undefined {
  const m = SESSION_LINK_RE.exec(href ?? "");
  return m ? { nodeId: m[1]!, session: m[2]! } : undefined;
}

/**
 * Lets `file://` and `trizano-session://` links through, which react-markdown's
 * default sanitizer strips to "", and inline `data:image/` sources other than SVG.
 * A link never gets a `data:` URL.
 */
export function markdownUrlTransform(url: string, key?: string): string {
  const trimmed = url.trim();
  if (/^file:\/\//i.test(trimmed)) return trimmed;
  if (key !== "src" && /^trizano-session:\/\//i.test(trimmed)) return trimmed;
  if (key === "src" && /^data:image\//i.test(trimmed) && !/^data:image\/svg/i.test(trimmed)) return trimmed;
  if (/^[A-Za-z]:[\\/]/.test(trimmed)) return trimmed;
  return defaultUrlTransform(url);
}

function safeDecode(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

function baseNameOf(path: string): string {
  const normalized = path.replace(/\\/g, "/");
  const idx = normalized.lastIndexOf("/");
  return idx >= 0 ? normalized.slice(idx + 1) : normalized;
}

/**
 * Parses `file://` URLs, absolute filesystem paths, `~/...` paths, and relative
 * file links from Markdown anchors/images into a clean path + optional 1-based line.
 */
export function parseLocalLinkHref(href: string | undefined): { path: string; line?: number } | null {
  if (!href) return null;
  const trimmed = href.trim();
  if (!trimmed || EXTERNAL_PROTO_RE.test(trimmed) || trimmed.startsWith("/nodes/")) return null;

  let body = trimmed;
  let line: number | undefined;

  const hashIdx = body.indexOf("#");
  if (hashIdx >= 0) {
    const hash = body.slice(hashIdx + 1);
    body = body.slice(0, hashIdx);
    const lm = /^L?(\d+)(?:-L?\d+)?$/i.exec(hash);
    if (lm) line = Number(lm[1]);
  }

  const queryIdx = body.indexOf("?");
  if (queryIdx >= 0) {
    body = body.slice(0, queryIdx);
  }

  if (/^file:\/\//i.test(body)) {
    body = body.replace(/^file:\/\/localhost/i, "").replace(/^file:\/\//i, "");
    body = safeDecode(body);
    // Normalize `file:///C:/Users/...` -> `C:/Users/...`
    if (/^\/[A-Za-z]:[\\/]/.test(body)) {
      body = body.slice(1);
    }
  } else {
    // Reject unknown URI schemes such as `conversation://...` or `vscode://...`,
    // while keeping Windows drive paths (`C:/...`).
    if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(body)) return null;
    body = safeDecode(body);
  }

  // Strip optional `:line` or `:line-end` suffix (preserving Windows drive `C:`).
  const colonMatch = /^(.+?):(\d+)(?:-\d+)?(?::\d+)?$/.exec(body);
  if (colonMatch && colonMatch[1] && !/^[A-Za-z]$/.test(colonMatch[1])) {
    body = colonMatch[1];
    if (line === undefined) line = Number(colonMatch[2]);
  }

  if (!body) return null;
  return { path: body, line };
}

/**
 * The file an inline code span names, if it reads as one. An absolute path
 * (`/…`, `~/…`) must end in a file name with an extension or carry a line,
 * so routes like `/api/v1/users` and directories stay plain.
 */
export function parseFileRef(raw: string): { path: string; line?: number } | null {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > 260 || trimmed.includes("://") || MIME_RE.test(trimmed)) return null;
  const m = FILE_REF_RE.exec(trimmed);
  if (!m) return null;
  const path = slashPath(m[1]!);
  const hasLine = m[2] !== undefined;
  if (!path.includes("/") && !hasLine) return null;
  if (isExternalPath(path) && !hasLine && !FILE_EXT_RE.test(path)) return null;
  return { path: path.replace(/^\.\//, ""), line: hasLine ? Number(m[2]) : undefined };
}

function subscribeDark(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  return () => observer.disconnect();
}

/** Whether the page is drawn dark, following the theme as it switches. */
function useDark(): boolean {
  return useSyncExternalStore(
    subscribeDark,
    () => document.documentElement.classList.contains("dark"),
    () => false,
  );
}

/** Lazily loads mermaid only when a diagram block is actually rendered; a fence still being streamed shows its source. */
function MermaidBlock({ code, pending }: { code: string; pending: boolean }) {
  const id = useId().replace(/:/g, "");
  const dark = useDark();
  const [svg, setSvg] = useState<string>();
  const [error, setError] = useState<string>();
  const [view, setView] = useState<"preview" | "source">("preview");
  const [zoom, setZoom] = useState(false);
  const { copyToClipboard, isCopied } = useCopyToClipboard();
  const CopyIco = isCopied ? CheckIcon : CopyIcon;

  useEffect(() => {
    if (pending) return;
    let alive = true;
    const renderId = `mmd-${id}-${Date.now()}`;
    void import("mermaid")
      .then(async (mod) => {
        const mermaid = mod.default;
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          suppressErrorRendering: true,
          theme: dark ? "dark" : "default",
        });
        const rendered = await mermaid.render(renderId, code);
        if (alive) {
          setSvg(rendered.svg);
          setError(undefined);
        }
      })
      .catch((err) => {
        // Mermaid leaves its scratch container in <body> when a diagram fails to parse.
        document.getElementById(`d${renderId}`)?.remove();
        document.getElementById(renderId)?.remove();
        if (alive) setError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      alive = false;
    };
  }, [code, id, dark, pending]);

  return (
    <div className="chat-markdown-codeblock">
      <div className="flex h-8 items-center justify-between ps-3.5 pe-2">
        <span className="font-mono text-2xs text-muted-foreground">mermaid</span>
        <div className="flex items-center gap-1">
          <button
            type="button"
            aria-label={view === "preview" ? tr("View source") : tr("View diagram")}
            onClick={() => setView((v) => (v === "preview" ? "source" : "preview"))}
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-2xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
          >
            {view === "preview" ? <CodeIcon className="size-3" /> : <EyeIcon className="size-3" />}
            <span>{view === "preview" ? tr("Source") : tr("Preview")}</span>
          </button>
          {svg && view === "preview" && (
            <button
              type="button"
              aria-label={tr("View larger")}
              onClick={() => setZoom(true)}
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <Maximize2Icon className="size-3" />
            </button>
          )}
          <button
            aria-label={isCopied ? tr("Copied") : tr("Copy code")}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            onClick={() => copyToClipboard(code)}
            type="button"
          >
            <CopyIco className="size-3" />
          </button>
        </div>
      </div>
      {view === "source" || pending || error || !svg ? (
        <pre className="code-surface">
          <code>{code}</code>
          {error && !pending && <div className="mt-2 text-destructive-foreground text-xs">{trx("Mermaid rendering failed: {0}", error)}</div>}
        </pre>
      ) : (
        <div
          className="flex justify-center overflow-x-auto bg-card/50 p-4 [&_svg]:h-auto [&_svg]:max-w-full"
          dangerouslySetInnerHTML={{ __html: svg }}
        />
      )}
      {svg && (
        <Dialog open={zoom} onOpenChange={setZoom}>
          <DialogPopup className="w-auto max-w-[min(94vw,1400px)] p-4" bottomStickOnMobile={false}>
            <div
              className="max-h-[82vh] overflow-auto [&_svg]:mx-auto [&_svg]:h-auto [&_svg]:max-w-full"
              dangerouslySetInnerHTML={{ __html: svg }}
            />
          </DialogPopup>
        </Dialog>
      )}
    </div>
  );
}

/** Fenced block: language label, optional terminal runner, and copy button over highlighted code. */
function CodeBlock({ children }: ComponentProps<"pre">) {
  const code = children as CodeElement;
  const language = /language-(\S+)/.exec(code.props.className ?? "")?.[1];
  const text = String(code.props.children ?? "").replace(/\n$/, "");
  const actions = use(MarkdownActionsContext);
  const openFence = use(OpenFenceContext);
  const { copyToClipboard, isCopied } = useCopyToClipboard();
  const Icon = isCopied ? CheckIcon : CopyIcon;

  if (language?.toLowerCase() === "mermaid") {
    return <MermaidBlock code={text} pending={openFence} />;
  }

  return (
    <HighlightedCodeBlock
      codeClassName={code.props.className}
      language={language}
      text={text}
      pending={openFence}
      Icon={Icon}
      isCopied={isCopied}
      copyToClipboard={copyToClipboard}
      onRunCommand={actions.onRunCommand}
    />
  );
}

function HighlightedCodeBlock({
  codeClassName,
  language,
  text,
  pending,
  Icon,
  isCopied,
  copyToClipboard,
  onRunCommand,
}: {
  codeClassName?: string;
  language?: string;
  text: string;
  pending: boolean;
  Icon: typeof CopyIcon;
  isCopied: boolean;
  copyToClipboard: (t: string) => void;
  onRunCommand?: (cmd: string, mode?: TerminalCommandMode) => void;
}) {
  const lines = useHighlightedLines(text, language);
  const { canInsert, canRun } = onRunCommand && !pending ? codeBlockActions(language, text) : { canInsert: false, canRun: false };

  const handleInsert = () => {
    if (!onRunCommand) return;
    onRunCommand(prepareTerminalCommand(text), "insert");
  };

  const handleRun = async () => {
    if (!onRunCommand) return;
    const prepared = prepareTerminalCommand(text);
    const needsConfirm = prepared.includes("\n") || RISKY_SHELL.test(prepared);
    if (needsConfirm) {
      const ok = await confirm({
        title: tr("Run the command in the terminal?"),
        description: prepared.length > 240 ? `${prepared.slice(0, 240)}…` : prepared,
        action: tr("Run it"),
        destructive: RISKY_SHELL.test(prepared),
      });
      if (!ok) return;
    }
    onRunCommand(prepared, "run");
  };

  return (
    <div className="chat-markdown-codeblock">
      <div className="flex h-8 items-center justify-between ps-3.5 pe-2">
        <span className="font-mono text-2xs text-muted-foreground">{language}</span>
        <div className="flex items-center gap-1">
          {canInsert && (
            <button
              type="button"
              aria-label={tr("Insert into terminal")}
              title={tr("Insert into terminal (don't run)")}
              onClick={handleInsert}
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-2xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <TerminalIcon className="size-3" />
              <span>{tr("Insert")}</span>
            </button>
          )}
          {canRun && (
            <button
              type="button"
              aria-label={tr("Run in terminal")}
              title={tr("Run in the workspace terminal")}
              onClick={() => void handleRun()}
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-2xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <PlayIcon className="size-3" />
              <span>{tr("Run")}</span>
            </button>
          )}
          <button
            aria-label={isCopied ? tr("Copied") : tr("Copy code")}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            onClick={() => copyToClipboard(text)}
            type="button"
          >
            <Icon className="size-3" />
          </button>
        </div>
      </div>
      <pre className="code-surface">
        <code className={cn("shiki", codeClassName)} dangerouslySetInnerHTML={{ __html: lines.join("\n") }} />
      </pre>
    </div>
  );
}

function InlineCode({ node: _node, className, children, ...props }: ComponentProps<"code"> & { node?: unknown }) {
  const { onOpenFile, resolveMediaUrl, onPreviewImage } = use(MarkdownActionsContext);
  if (!className && typeof children === "string") {
    const trimmed = children.trim();
    const isAbsImage =
      resolveMediaUrl &&
      onPreviewImage &&
      trimmed.length <= 400 &&
      isExternalPath(slashPath(trimmed)) &&
      isImagePath(trimmed);
    if (isAbsImage) {
      const src = resolveMediaUrl(trimmed);
      if (src) {
        const downloadUrl = resolveMediaUrl(trimmed, { download: true }) ?? undefined;
        return (
          <code
            {...props}
            role="button"
            tabIndex={0}
            title={tr("Click to preview the image")}
            onClick={(e) => {
              e.preventDefault();
              onPreviewImage({
                src,
                title: baseNameOf(trimmed),
                subtitle: trimmed,
                downloadUrl,
                onOpenInFiles: onOpenFile ? () => onOpenFile(trimmed) : undefined,
              });
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                onPreviewImage({
                  src,
                  title: baseNameOf(trimmed),
                  subtitle: trimmed,
                  downloadUrl,
                  onOpenInFiles: onOpenFile ? () => onOpenFile(trimmed) : undefined,
                });
              }
            }}
            className="cursor-zoom-in underline decoration-clay/50 underline-offset-2 transition-colors hover:text-clay hover:decoration-clay"
          >
            {children}
          </code>
        );
      }
    }

    if (onOpenFile) {
      const ref = parseFileRef(children);
      if (ref) {
        return (
          <code
            {...props}
            role="button"
            tabIndex={0}
            title={ref.line ? tr("Open {0} at line {1}", ref.path, ref.line) : tr("Open {0}", ref.path)}
            onClick={(e) => {
              e.preventDefault();
              onOpenFile(ref.path, ref.line);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                onOpenFile(ref.path, ref.line);
              }
            }}
            className="cursor-pointer underline decoration-clay/50 underline-offset-2 transition-colors hover:text-clay hover:decoration-clay"
          >
            {children}
          </code>
        );
      }
    }
  }
  return (
    <code className={className} {...props}>
      {children}
    </code>
  );
}

function SubagentSessionLink({
  nodeId,
  sessionName,
  href,
  onOpenSubagent,
  onClick,
  className,
  children,
  ...props
}: ComponentProps<"a"> & {
  nodeId: string;
  sessionName: string;
  href: string;
  onOpenSubagent: (ref: SubagentRef) => void;
}) {
  const session = useSession(nodeId, sessionName);
  return (
    <a
      {...props}
      href={href}
      onClick={(e) => {
        onClick?.(e);
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        onOpenSubagent({ kind: "session", nodeId, session: sessionName });
      }}
      className={cn(
        "inline-flex cursor-pointer items-center gap-1 align-baseline font-medium text-info-foreground no-underline hover:underline",
        className,
      )}
    >
      {session?.state === SessionState.RUNNING ? <SubagentSpinner className="size-3" /> : <SubagentDoneMark />}
      <span>{children}</span>
    </a>
  );
}

function MarkdownLink({ node: _node, href, children, onClick, ...props }: ComponentProps<"a"> & { node?: unknown }) {
  const { onOpenFile, onOpenSubagent, resolveMediaUrl, onPreviewImage } = use(MarkdownActionsContext);

  // 0. A delegated child session's link opens it in the subagent overlay, where there is one.
  const subagentLink = onOpenSubagent && parseSubagentLinkHref(href);
  if (subagentLink) {
    return (
      <SubagentSessionLink
        {...props}
        href={href!}
        nodeId={subagentLink.nodeId}
        sessionName={subagentLink.session}
        onOpenSubagent={onOpenSubagent}
        onClick={onClick}
      >
        {children}
      </SubagentSessionLink>
    );
  }

  const local = parseLocalLinkHref(href);

  // 1. Local or `file://` image link -> open full-size ImageLightbox immediately.
  if (local && isImagePath(local.path) && resolveMediaUrl && onPreviewImage) {
    const src = resolveMediaUrl(local.path);
    if (src) {
      const downloadUrl = resolveMediaUrl(local.path, { download: true }) ?? undefined;
      const inWorkspace = src.includes("/raw?");
      return (
        <a
          {...props}
          href={src}
          title={tr("Click to preview the image")}
          onClick={(e) => {
            onClick?.(e);
            if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
            e.preventDefault();
            onPreviewImage({
              src,
              title: baseNameOf(local.path),
              subtitle: local.path,
              downloadUrl,
              onOpenInFiles: inWorkspace && onOpenFile ? () => onOpenFile(local.path, local.line) : undefined,
            });
          }}
        >
          {children}
        </a>
      );
    }
  }

  // 2. Local or `file://` non-image file link -> open in the workspace Files pane at line.
  if (local && onOpenFile) {
    return (
      <a
        {...props}
        href={href}
        title={local.line ? tr("Open {0} at line {1}", local.path, local.line) : tr("Open {0}", local.path)}
        onClick={(e) => {
          onClick?.(e);
          if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
          e.preventDefault();
          onOpenFile(local.path, local.line);
        }}
      >
        {children}
      </a>
    );
  }

  // 3. Direct `/nodes/...` image link -> open ImageLightbox.
  if (href && href.startsWith("/nodes/") && isImagePath(href) && onPreviewImage) {
    const downloadUrl = `${href}${href.includes("?") ? "&" : "?"}download=1`;
    return (
      <a
        {...props}
        href={href}
        title={tr("Click to preview the image")}
        onClick={(e) => {
          onClick?.(e);
          if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
          e.preventDefault();
          onPreviewImage({
            src: href,
            title: baseNameOf(href.split("?", 1)[0] ?? href),
            downloadUrl,
          });
        }}
      >
        {children}
      </a>
    );
  }

  // 4. External http(s) links open in a new tab (or OS default browser on desktop).
  const isHttp = !!href && /^https?:\/\//i.test(href);
  return (
    <a
      {...props}
      href={href}
      target={isHttp ? "_blank" : props.target}
      rel={isHttp ? "noopener noreferrer" : props.rel}
      onClick={(e) => {
        onClick?.(e);
        if (isHttp && href && isDesktop()) {
          e.preventDefault();
          void desktopOpenExternal(href);
        }
      }}
    >
      {children}
    </a>
  );
}

function MarkdownImage({ node: _node, src, alt, className, ...props }: ComponentProps<"img"> & { node?: unknown }) {
  const { resolveMediaUrl, onPreviewImage, onOpenFile } = use(MarkdownActionsContext);
  const local = parseLocalLinkHref(src);
  const resolvedSrc = local && resolveMediaUrl ? (resolveMediaUrl(local.path) ?? src) : src;
  const downloadUrl = local && resolveMediaUrl ? (resolveMediaUrl(local.path, { download: true }) ?? undefined) : resolvedSrc;
  const title = alt || (local ? baseNameOf(local.path) : baseNameOf(resolvedSrc ?? ""));
  const inWorkspace = !!resolvedSrc && resolvedSrc.includes("/raw?");

  if (!resolvedSrc) return null;

  return (
    <img
      {...props}
      src={resolvedSrc}
      alt={alt ?? ""}
      loading="lazy"
      title={tr("Click to enlarge")}
      onClick={() => {
        onPreviewImage?.({
          src: resolvedSrc,
          title,
          subtitle: local?.path,
          downloadUrl,
          onOpenInFiles: inWorkspace && local && onOpenFile ? () => onOpenFile(local.path, local.line) : undefined,
        });
      }}
      className={cn(
        "my-2 max-h-[380px] max-w-full cursor-zoom-in rounded-lg border border-border/70 bg-card/40 object-contain transition-opacity hover:opacity-95",
        className,
      )}
    />
  );
}

const components: Components = { pre: CodeBlock, code: InlineCode, a: MarkdownLink, img: MarkdownImage };
const REMARK_PLUGINS = [remarkGfm, remarkMath];
const REHYPE_PLUGINS = [rehypeKatex];

const FENCE_OPEN_RE = /^(`{3,}|~{3,})(.*)$/;
const FENCE_CLOSE_RE = /^(`{3,}|~{3,})\s*$/;
const LIST_ITEM_RE = /^\s*(?:[-*+]|\d{1,9}[.)])(?:\s|$)/;
// Reference links and footnotes resolve across the whole message: their definitions keep it in one piece.
const DEFINITION_RE = /^ {0,3}\[[^\]\n]+\]:[ \t]*\S/m;

/** Whether the paragraph after a blank line still belongs to the block before it: a loose list or a quote. */
function continuesBlock(block: string[], next: string): boolean {
  if (block.some((l) => LIST_ITEM_RE.test(l)) && (/^\s/.test(next) || LIST_ITEM_RE.test(next))) return true;
  return next.trimStart().startsWith(">") && block.at(-1)!.trimStart().startsWith(">");
}

/**
 * Splits markdown at the blank lines between top-level blocks, never inside
 * a fenced code block (closed only by a fence of its character at least as
 * long) or a $$ math block, and not within a list or quote. open tells
 * whether the text ends inside a fence or math block.
 */
function scanBlocks(text: string): { blocks: string[]; open: boolean } {
  const whole = DEFINITION_RE.test(text);
  const blocks: string[] = [];
  let buf: string[] = [];
  let blanks: string[] = [];
  let fence: { char: string; len: number } | null = null;
  let inMath = false;

  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (!fence && !inMath && trimmed === "") {
      if (buf.length > 0) blanks.push(line);
      continue;
    }
    if (blanks.length > 0) {
      if (whole || continuesBlock(buf, line)) buf.push(...blanks);
      else {
        blocks.push(buf.join("\n"));
        buf = [];
      }
      blanks = [];
    }
    buf.push(line);
    if (fence) {
      const close = FENCE_CLOSE_RE.exec(trimmed);
      if (close && close[1]![0] === fence.char && close[1]!.length >= fence.len) fence = null;
      continue;
    }
    const open = FENCE_OPEN_RE.exec(trimmed);
    // A backtick fence's info string has no backticks: ```a``` on one line is inline code.
    if (open && !(open[1]![0] === "`" && open[2]!.includes("`"))) fence = { char: open[1]![0]!, len: open[1]!.length };
    else if (trimmed === "$$") inMath = !inMath;
  }
  if (buf.length > 0) blocks.push(buf.join("\n"));
  return { blocks, open: fence !== null || inMath };
}

/** The settled top-level blocks of markdown, rendered one by one so a streaming reply only redraws its last. */
export function splitSettledBlocks(text: string): string[] {
  return scanBlocks(text).blocks;
}

const MarkdownSegment = memo(function MarkdownSegment({ text, openFence = false }: { text: string; openFence?: boolean }) {
  return (
    <OpenFenceContext value={openFence}>
      <ReactMarkdown
        components={components}
        urlTransform={markdownUrlTransform}
        remarkPlugins={REMARK_PLUGINS}
        rehypePlugins={REHYPE_PLUGINS}
      >
        {text}
      </ReactMarkdown>
    </OpenFenceContext>
  );
});

/** Agent output and prompts, styled by the .chat-markdown rules in index.css. */
export function Markdown({
  text,
  className,
  streaming = false,
  onOpenFile,
  onRunCommand,
  resolveMediaUrl,
  onOpenSubagent,
}: {
  text: string;
  className?: string;
  streaming?: boolean;
  onOpenFile?: (path: string, line?: number) => void;
  onOpenSubagent?: (ref: SubagentRef) => void;
  onRunCommand?: (command: string, mode?: TerminalCommandMode) => void;
  resolveMediaUrl?: MediaUrlResolver;
}) {
  const [preview, setPreview] = useState<ImageLightboxTarget | null>(null);
  const actions = useMemo(
    () => ({ onOpenFile, onRunCommand, resolveMediaUrl, onOpenSubagent, onPreviewImage: setPreview }),
    [onOpenFile, onRunCommand, resolveMediaUrl, onOpenSubagent],
  );
  // A reply that streamed stays in blocks once it is done, so nothing it drew is mounted again.
  const [streamed, setStreamed] = useState(streaming);
  if (streaming && !streamed) setStreamed(true);
  const split = useMemo(() => (streamed || streaming ? scanBlocks(text) : undefined), [streamed, streaming, text]);

  return (
    <MarkdownActionsContext value={actions}>
      <div className={cn("chat-markdown text-foreground", className)}>
        {split ? (
          split.blocks.map((block, i) => (
            <MarkdownSegment key={i} text={block} openFence={streaming && split.open && i === split.blocks.length - 1} />
          ))
        ) : (
          <MarkdownSegment text={text} />
        )}
      </div>
      <ImageLightbox target={preview} onClose={() => setPreview(null)} />
    </MarkdownActionsContext>
  );
}
