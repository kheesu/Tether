// The open file, drawn by kind (research2/desktop-panes.md §6.5): images and
// media from /raw, Markdown rendered, other text as numbered, highlighted
// lines; binary files offer a download. A file outside the workspace (its
// path absolute) is read through ReadExternalFile and its media through
// /media, read-only.

import { Code, ConnectError } from "@connectrpc/connect";
import { FileQuestionIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type { ReadFileResponse } from "@trizano/proto/node/v1/file";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { Markdown } from "~/components/Markdown";
import { PaneEmpty } from "~/components/panes/PaneEmpty";
import {
  baseName,
  dirName,
  download,
  isRelativeRef,
  joinPath,
  mediaUrl,
  rawUrl,
  resolveNodeMediaUrl,
  takeExternal,
  versioned,
} from "~/components/panes/files/files";
import { copyText } from "~/components/session/SessionActions";
import { Dialog, DialogPopup } from "~/components/ui/dialog";
import { Skeleton } from "~/components/ui/skeleton";
import { isMarkdown, langOf } from "~/lib/fileIcon";
import { useHighlightedLines } from "~/lib/highlight";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { isExternalPath } from "~/lib/paths";
import { nodeApi } from "~/rpc/client";
import { tr } from "~/lib/i18n";

/** Larger texts are shown plain: highlighting them would hold the page up. */
const HIGHLIGHT_MAX = 200_000;

/** What the preview draws of a file, read from the workspace or from outside it. */
type Shown = Pick<ReadFileResponse, "mimeType" | "text" | "binary" | "truncated">;

type Read = { path: string; file: Shown } | { path: string; error: ConnectError };

function readShown(nodeId: string, workspace: string, path: string): Promise<Shown> {
  if (!isExternalPath(path)) return nodeApi(nodeId).files.readFile({ workspace, path });
  const held = takeExternal(nodeId, path);
  return (held ? Promise.resolve(held) : nodeApi(nodeId).files.readExternalFile({ path })).then((f) => ({ ...f, truncated: false }));
}

export function FilePreview(props: {
  nodeId: string;
  workspace: Workspace;
  path: string;
  line?: number;
  lineNonce?: number;
  /** Bumped by every refresh, which reads the file again. */
  version: number;
  /** Markdown as source rather than rendered. */
  source: boolean;
  /** Opens a file a Markdown link names, as the link gives it. */
  onOpenLink: (from: string, ref: string, line?: number) => void;
}) {
  const { nodeId, workspace, path, version } = props;
  const external = isExternalPath(path);
  const [read, setRead] = useState<Read>();
  // What the page shows carries the refresh, so a changed image loads again; a download needs none.
  const url = (opts?: { download?: boolean }) =>
    versioned(external ? mediaUrl(nodeId, path, opts) : rawUrl(nodeId, workspace.name, path, opts), opts?.download ? 0 : version);
  // Images a Markdown file names relative to itself are beside it.
  const resolveMediaUrl = (ref: string, opts?: { download?: boolean }) => {
    const src = resolveNodeMediaUrl(nodeId, external ? undefined : workspace, isRelativeRef(ref.trim()) ? joinPath(dirName(path), ref.trim()) : ref, opts);
    return src && versioned(src, opts?.download ? 0 : version);
  };

  useEffect(() => {
    let live = true;
    readShown(nodeId, workspace.name, path)
      .then(
        (file) => live && setRead({ path, file }),
        (err) => live && setRead({ path, error: ConnectError.from(err) }),
      );
    return () => {
      live = false;
    };
  }, [nodeId, workspace.name, path, version]);

  // The previous file stays up while a refresh reads this one again; another file starts from the skeleton.
  if (read?.path !== path) {
    return (
      <div className="flex flex-col gap-2.5 p-4">
        <Skeleton className="h-4 w-3/5" />
        <Skeleton className="h-4 w-4/5" />
        <Skeleton className="h-4 w-2/5" />
      </div>
    );
  }
  if ("error" in read) {
    return (
      <PaneEmpty icon={FileQuestionIcon} action={external ? { label: tr("Copy path"), run: () => void copyText(path, tr("Path copied")) } : undefined}>
        {read.error.code === Code.NotFound ? tr("The file doesn't exist or was deleted.") : read.error.rawMessage}
      </PaneEmpty>
    );
  }

  const { file } = read;
  const mime = file.mimeType;
  if (mime.startsWith("image/")) return <ImagePreview src={url()} name={baseName(path)} />;
  if (file.binary && mime.startsWith("video/")) return <video controls src={url()} className="size-full bg-background object-contain p-3" />;
  if (file.binary && mime.startsWith("audio/")) {
    return (
      <div className="flex h-full items-center justify-center p-6">
        <audio controls src={url()} className="w-full max-w-md" />
      </div>
    );
  }
  if (file.binary && external) {
    return <PaneEmpty action={{ label: tr("Copy path"), run: () => void copyText(path, tr("Path copied")) }}>{tr("Can't preview this file.")}</PaneEmpty>;
  }
  if (file.binary) {
    return <PaneEmpty action={{ label: tr("Download"), run: () => download(url({ download: true })) }}>{tr("Can't preview this file.")}</PaneEmpty>;
  }

  return (
    <div className="flex h-full flex-col">
      <div className="relative min-h-0 flex-1">
        {isMarkdown(path) && !props.source ? (
          <div className="pane-scroll h-full overflow-auto">
            <Markdown
              text={file.text}
              resolveMediaUrl={resolveMediaUrl}
              onOpenFile={(ref, line) => props.onOpenLink(path, ref, line)}
              className="mx-auto max-w-[720px] px-4 py-4"
            />
          </div>
        ) : (
          <CodePreview key={path} path={path} text={file.text} line={props.line} lineNonce={props.lineNonce} />
        )}
      </div>
      {file.truncated && (
        <div className="shrink-0 border-divider border-t px-3 py-2 text-muted-foreground text-xs">{tr("The file is over 1 MiB; only the beginning is shown.")}<a href={url({ download: true })} download className="ms-1 text-foreground underline underline-offset-4">{tr("Download")}</a>
        </div>
      )}
    </div>
  );
}

/** Fitted into the pane; a click shows it at full size. */
function ImagePreview({ src, name }: { src: string; name: string }) {
  const [full, setFull] = useState(false);
  return (
    <>
      <button
        type="button"
        aria-label={tr("Full-size preview")}
        onClick={() => setFull(true)}
        className="flex size-full cursor-zoom-in items-center justify-center p-3 outline-none"
      >
        <img src={src} alt={name} className="max-h-full max-w-full object-contain" />
      </button>
      <Dialog open={full} onOpenChange={setFull}>
        <DialogPopup className="w-auto max-w-[min(92vw,1600px)] p-3" bottomStickOnMobile={false}>
          <img src={src} alt={name} className="max-h-[85vh] max-w-full object-contain" />
        </DialogPopup>
      </Dialog>
    </>
  );
}

/** Numbered lines, highlighted once Shiki is ready; the line asked for is centered and marked. */
function CodePreview({ path, text, line, lineNonce }: { path: string; text: string; line?: number; lineNonce?: number }) {
  // The newline that ends the last line starts no line of its own.
  const lines = useHighlightedLines(text.replace(/\n$/, ""), text.length <= HIGHLIGHT_MAX ? langOf(path) : undefined);
  const wrap = useSetting("codeWrap");
  const target = useRef<HTMLDivElement>(null);

  // Chromium's scrollIntoView returns a promise, which an effect must not.
  useEffect(() => {
    target.current?.scrollIntoView({ block: "center" });
  }, [line, lineNonce]);

  return (
    <div className="pane-scroll h-full overflow-auto">
      <div className={cn("code-surface grid grid-cols-[auto_1fr] py-2", wrap ? "w-full" : "w-max min-w-full")}>
        {lines.map((html, i) => (
          <div
            key={i}
            ref={i + 1 === line ? target : undefined}
            className={cn("col-span-2 grid grid-cols-subgrid", i + 1 === line && "bg-info-surface")}
          >
            <span className="select-none ps-3 pe-4 text-end text-muted-foreground tabular-nums">{i + 1}</span>
            <span className="shiki pe-4" dangerouslySetInnerHTML={{ __html: html }} />
          </div>
        ))}
      </div>
    </div>
  );
}
