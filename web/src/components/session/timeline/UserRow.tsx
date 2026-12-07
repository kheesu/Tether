// After t3code apps/web/src/components/chat/TimelineUserMessageRow.tsx (MIT, see web/LICENSE-t3code).

import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt";
import { Link } from "@tanstack/react-router";
import { ChevronDownIcon, DownloadIcon, MessageSquareIcon, PinIcon, PinOffIcon } from "lucide-react";
import { Fragment, useState } from "react";

import type { Attachment, PinnedKnowledge } from "@trizano/proto/node/v1/item";

import { AgentIcon } from "~/components/AgentIcon";
import { Button } from "~/components/ui/button";
import { ImageLightbox, type ImageLightboxTarget } from "~/components/ui/ImageLightbox";
import { parseDelegationSegments } from "~/lib/delegationTokens";
import { fileIcon } from "~/lib/fileIcon";
import { formatBytes } from "~/lib/format";
import { attachmentUrl, isImageMime } from "~/lib/uploads";
import { cn } from "~/lib/utils";
import { sessionIdOf } from "~/state/store";

import { CopyButton } from "./CopyButton";
import { hoverReveal, RowTime } from "./WorkLog";
import { tr, trx } from "~/lib/i18n";

const LONG_CHARS = 240;
const LONG_LINES = 4;
/** Messages younger than this pop in; older ones are history being loaded. */
const FRESH_MS = 5000;

function isLongText(text: string): boolean {
  if (text.length > LONG_CHARS) return true;
  let lines = 1;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10 && ++lines > LONG_LINES) return true;
  }
  return false;
}

export function UserRow({
  nodeId,
  text,
  attachments = [],
  pinned = [],
  time,
  sticky = false,
  className,
}: {
  nodeId: string;
  text: string;
  attachments?: Attachment[];
  pinned?: PinnedKnowledge[];
  time: Timestamp | undefined;
  sticky?: boolean;
  className?: string;
}) {
  const [expanded, setExpanded] = useState(false);
  const [preview, setPreview] = useState<ImageLightboxTarget | null>(null);
  const [fresh] = useState(() => time !== undefined && Date.now() - timestampMs(time) < FRESH_MS);

  const images = attachments.filter((a) => isImageMime(a.mimeType));
  const files = attachments.filter((a) => !isImageMime(a.mimeType));
  const attachedPins = pinned.filter((p) => p.attached);
  const detachedPins = pinned.filter((p) => !p.attached);
  const pinLabel = (p: PinnedKnowledge) => `${p.name.includes("/plans/") ? tr("Plan") : tr("Notes")} ${p.title}`;
  const segments = text ? parseDelegationSegments(text) : [];
  const plainCopyText = segments
    .map((seg) => (seg.kind === "text" ? seg.text : seg.kind === "delegate" ? `#${seg.label}` : `@${seg.label}`))
    .join("");
  const long = isLongText(plainCopyText);
  const collapsed = long && !expanded;
  const compactImages = images.length > 0 && !expanded;
  const compactFiles = files.length > 0 && !expanded;

  return (
    <div
      tabIndex={-1}
      className={cn(
        "group/timeline-row relative flex w-full flex-col items-start gap-1.5 outline-none",
        sticky && !expanded && "sticky top-0 z-10 bg-background",
        className,
      )}
    >
      {pinned.length > 0 && (
        <div className={cn("flex w-full flex-wrap items-center gap-1.5", fresh && "animate-user-bubble-enter")}>
          {attachedPins.length > 0 && (
            <span className="inline-flex max-w-full items-center gap-1 rounded-full border border-border bg-card px-2 py-0.5 text-[11px] text-muted-foreground">
              <PinIcon className="size-3 shrink-0" />
              <span className="truncate">{trx("Attached {0}", attachedPins.map(pinLabel).join(tr(",")))}</span>
            </span>
          )}
          {detachedPins.length > 0 && (
            <span className="inline-flex max-w-full items-center gap-1 rounded-full border border-border/70 bg-muted/50 px-2 py-0.5 text-[11px] text-muted-foreground">
              <PinOffIcon className="size-3 shrink-0" />
              <span className="truncate">{tr("Detached")}{" "}<span className="line-through">{detachedPins.map(pinLabel).join(tr(","))}</span>
              </span>
            </span>
          )}
        </div>
      )}
      {images.length > 0 && (
        <div
          className={cn(
            "flex w-full justify-start",
            compactImages ? "flex-nowrap items-center gap-1.5 overflow-x-auto overflow-y-hidden" : "flex-wrap gap-2",
            fresh && "animate-user-bubble-enter",
          )}
        >
          {images.map((img) => (
            <button
              key={img.id}
              type="button"
              onClick={() =>
                setPreview({
                  src: attachmentUrl(nodeId, img.id),
                  title: img.name,
                  subtitle: formatBytes(img.size),
                  downloadUrl: attachmentUrl(nodeId, img.id, { download: true }),
                })
              }
              title={img.name}
              className={cn(
                "group/img shrink-0 overflow-hidden border border-border/70 bg-card shadow-xs transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                compactImages ? "size-12 rounded-lg sm:size-14" : "rounded-xl",
              )}
            >
              <img
                src={attachmentUrl(nodeId, img.id)}
                alt={img.name}
                className={cn("cursor-zoom-in object-cover", compactImages ? "size-full" : "max-h-52 max-w-64")}
              />
            </button>
          ))}
          {compactImages && !long && (
            <button
              type="button"
              onClick={() => setExpanded(true)}
              aria-label={tr("Expand images")}
              title={tr("Expand images")}
              className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-muted-foreground text-xs transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ChevronDownIcon className="size-3.5 shrink-0" />
              <span>{tr("Expand")}</span>
            </button>
          )}
        </div>
      )}
      {files.length > 0 && (
        <div
          className={cn(
            "flex w-full justify-start gap-1.5",
            compactFiles ? "flex-nowrap items-center overflow-x-auto overflow-y-hidden" : "flex-wrap",
            fresh && "animate-user-bubble-enter",
          )}
        >
          {files.map((f) => {
            const Icon = fileIcon(f.name);
            return (
              <a
                key={f.id}
                href={attachmentUrl(nodeId, f.id, { download: true })}
                download={f.name}
                title={f.name}
                className="flex h-8 max-w-60 shrink-0 items-center gap-1.5 rounded-lg border border-border bg-card px-2.5 text-foreground text-xs transition-colors hover:bg-accent"
              >
                <Icon className="size-3.5 shrink-0 text-subtle" />
                <span className="min-w-0 truncate">{f.name}</span>
                <span className="shrink-0 text-muted-foreground tabular-nums">{formatBytes(f.size)}</span>
                <DownloadIcon className="size-3 shrink-0 text-muted-foreground" />
              </a>
            );
          })}
          {compactFiles && files.length > 3 && !long && images.length === 0 && (
            <button
              type="button"
              onClick={() => setExpanded(true)}
              aria-label={tr("Expand attachments")}
              title={tr("Expand attachments")}
              className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-muted-foreground text-xs transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ChevronDownIcon className="size-3.5 shrink-0" />
              <span>{tr("Expand")}</span>
            </button>
          )}
        </div>
      )}
      {text && (
        <div
          className={cn(
            "relative w-full select-text rounded-xl border border-border bg-card px-3.5 py-2.5 text-left text-[15px] text-foreground leading-[22px]",
            fresh && "animate-user-bubble-enter",
          )}
        >
          <div className={cn("whitespace-pre-wrap break-words", collapsed && "line-clamp-4")}>
            {segments.map((seg, i) => {
              if (seg.kind === "text") return <Fragment key={i}>{seg.text}</Fragment>;
              if (seg.kind === "delegate") {
                return (
                  <span
                    key={i}
                    className="mx-0.5 inline-flex items-center gap-1 rounded-md border border-border/70 bg-background/70 px-1.5 py-0.5 align-baseline font-medium text-foreground text-xs"
                  >
                    <AgentIcon agent={seg.agentId} className="size-3.5 shrink-0" />
                    <span>#{seg.label}</span>
                  </span>
                );
              }
              const targetId = sessionIdOf(seg.sessionName);
              return (
                <Link
                  key={i}
                  to="/s/$node/$session"
                  params={{ node: seg.nodeId || nodeId, session: targetId }}
                  className="mx-0.5 inline-flex items-center gap-1 rounded-md border border-border/70 bg-background/70 px-1.5 py-0.5 align-baseline font-medium text-primary text-xs hover:bg-accent"
                >
                  <MessageSquareIcon className="size-3 shrink-0" />
                  <span>@{seg.label}</span>
                </Link>
              );
            })}
          </div>
          {(time || plainCopyText) && (
            <div className={cn(hoverReveal, "absolute top-1.5 right-2 rounded-md bg-card/90 px-1 backdrop-blur-xs")}>
              <RowTime time={time} className="opacity-100" />
              {plainCopyText && <CopyButton text={plainCopyText} />}
            </div>
          )}
        </div>
      )}
      {(long || expanded) && (
        <Button variant="ghost" size="xs" onClick={() => setExpanded(!expanded)}>
          {expanded ? tr("Collapse") : tr("Expand")}
        </Button>
      )}
      <ImageLightbox target={preview} onClose={() => setPreview(null)} />
    </div>
  );
}
