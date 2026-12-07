// Notes tab of the project knowledge pane: draft-backed top composer, fixed-height
// tonal cards with bottom fade preview, and in-place / wide-split detail view.

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useNavigate } from "@tanstack/react-router";
import {
  ArrowLeftIcon,
  CopyIcon,
  EllipsisIcon,
  EyeIcon,
  FileTextIcon,
  PencilIcon,
  PinIcon,
  PinOffIcon,
  Trash2Icon,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";

import { NoteSource, type Note, type Plan } from "@trizano/proto/node/v1/knowledge";
import type { Session } from "@trizano/proto/node/v1/session";

import { Markdown } from "~/components/Markdown";
import { copyText } from "~/components/session/SessionActions";
import { Button } from "~/components/ui/button";
import {
  Menu,
  MenuItem,
  MenuPopup,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuSub,
  MenuSubPopup,
  MenuSubTrigger,
  MenuTrigger,
} from "~/components/ui/menu";
import { formatRelativeTime } from "~/lib/format";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { scheduleKnowledgeDelete, toggleSessionPin } from "~/state/knowledge";
import { wsKey } from "~/state/panes";
import { sessionIdOf } from "~/state/store";
import { attempt } from "~/state/toast";

import { notePreview, noteTitle } from "./logic";
import { HighlightText, KnowledgeComposer } from "./shared";
import { tr } from "~/lib/i18n";

const AUTOSAVE_MS = 600;

export function NotesTab({
  nodeId,
  workspaceName,
  session,
  notes,
  plans,
  query,
  wide,
  selectedName,
  onSelect,
  onOpenPlan,
  readOnly,
}: {
  nodeId: string;
  workspaceName: string;
  session?: Session;
  notes: Note[];
  plans: Plan[];
  query: string;
  wide: boolean;
  selectedName: string | null;
  onSelect: (name: string | null) => void;
  onOpenPlan: (planName: string) => void;
  readOnly: boolean;
}) {
  const navigate = useNavigate();
  const key = wsKey(nodeId, workspaceName);
  const pinnedSet = new Set(session?.knowledgePins ?? []);
  const planTitleByName = new Map(plans.map((p) => [p.name, p.title]));
  const selected = selectedName ? (notes.find((n) => n.name === selectedName) ?? null) : null;

  const createNote = async (body: string) => {
    const res = await attempt(tr("Couldn't add the note"), () =>
      nodeApi(nodeId).knowledge.createNote({ workspace: workspaceName, body, source: NoteSource.MANUAL }),
    );
    return res !== undefined;
  };

  const linkPlan = (noteName: string, planName: string) => {
    void attempt(tr("Couldn't update the linked plan"), () =>
      nodeApi(nodeId).knowledge.updateNote({ name: noteName, plan: planName }),
    );
  };

  const deleteNote = (n: Note) => {
    if (selectedName === n.name) onSelect(null);
    scheduleKnowledgeDelete(nodeId, workspaceName, "note", n.name, noteTitle(n.body));
  };

  const listPane = (
    <div
      className={cn(
        "pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2.5 pb-4",
        wide ? "w-[360px] flex-none border-divider border-r" : selected ? "hidden" : "flex",
      )}
    >
      <KnowledgeComposer
        draftScope={`knowledge:note:${key}`}
        placeholder={tr("Add a note… (Shift+Enter for a new line)")}
        multiline
        readOnly={readOnly}
        onSubmit={createNote}
      />
      {notes.length === 0 && query.trim() !== "" ? (
        <p className="py-8 text-center text-muted-foreground text-xs">{tr("No matching notes")}</p>
      ) : (
        <div className="flex flex-col gap-2">
          {notes.map((n) => {
            const title = noteTitle(n.body);
            const preview = notePreview(n.body);
            const pinned = pinnedSet.has(n.name);
            const planTitle = n.plan ? planTitleByName.get(n.plan) : undefined;
            const time = n.updateTime ? formatRelativeTime(timestampDate(n.updateTime)) : "";
            const isSelected = selected?.name === n.name;
            return (
              <div
                key={n.name}
                role="button"
                tabIndex={0}
                onClick={() => onSelect(n.name)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    onSelect(n.name);
                  }
                }}
                className={cn(
                  "group relative flex h-[114px] cursor-pointer flex-col rounded-[10px] bg-accent px-3 pt-2.5 pb-2 text-left outline-none transition-colors hover:bg-selected focus-visible:ring-2 focus-visible:ring-ring",
                  isSelected && "bg-selected ring-1 ring-inset ring-border-strong",
                )}
              >
                <div className="mb-1 flex items-center gap-1.5">
                  <span className="min-w-0 flex-1 truncate font-semibold text-[12.5px] text-foreground">
                    <HighlightText text={title} query={query} />
                  </span>
                  <span
                    className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {session && !readOnly && (
                      <button
                        type="button"
                        title={pinned ? tr("Detach") : tr("Attach to this session")}
                        aria-label={pinned ? tr("Detach") : tr("Attach to this session")}
                        onClick={() => void toggleSessionPin(nodeId, session, n.name, !pinned)}
                        className={cn(
                          "flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-background/60 hover:text-foreground",
                          pinned && "text-foreground",
                        )}
                      >
                        <PinIcon className="size-3" />
                      </button>
                    )}
                    <NoteMenu
                      note={n}
                      plans={plans}
                      session={session}
                      pinned={pinned}
                      readOnly={readOnly}
                      onTogglePin={() => session && void toggleSessionPin(nodeId, session, n.name, !pinned)}
                      onLinkPlan={(p) => linkPlan(n.name, p)}
                      onDelete={() => deleteNote(n)}
                    />
                  </span>
                </div>
                <div
                  className="mb-0.5 min-h-0 flex-1 overflow-hidden text-[11.5px] text-muted-foreground leading-relaxed"
                  style={{
                    WebkitMaskImage: "linear-gradient(to bottom, #000 38%, transparent 100%)",
                    maskImage: "linear-gradient(to bottom, #000 38%, transparent 100%)",
                  }}
                >
                  {preview ? <HighlightText text={preview} query={query} /> : <span className="opacity-60">{tr("No body")}</span>}
                </div>
                <div className="flex shrink-0 items-center gap-1.5 pt-1 text-[10.5px] text-muted-foreground">
                  {n.originSession && (
                    <>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          void navigate({
                            to: "/s/$node/$session",
                            params: { node: nodeId, session: sessionIdOf(n.originSession) },
                          });
                        }}
                        className="cursor-pointer text-info-foreground hover:underline"
                      >{tr("From session ↗")}</button>
                      <span>·</span>
                    </>
                  )}
                  {time && <span className="tabular-nums">{time}</span>}
                  {planTitle && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenPlan(n.plan);
                      }}
                      className="max-w-28 cursor-pointer truncate rounded bg-background/60 px-1.5 py-px text-[10px] text-muted-foreground hover:text-foreground"
                    >
                      {planTitle}
                    </button>
                  )}
                  <span className="flex-1" />
                  {pinned && (
                    <span className="inline-flex items-center gap-0.5 text-foreground/80">
                      <PinIcon className="size-2.5" />{tr("Attached to this session")}</span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );

  return (
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {listPane}
      {selected ? (
        <NoteDetail
          key={selected.name}
          nodeId={nodeId}
          note={selected}
          plans={plans}
          session={session}
          pinned={pinnedSet.has(selected.name)}
          wide={wide}
          readOnly={readOnly}
          onBack={() => onSelect(null)}
          onLinkPlan={(p) => linkPlan(selected.name, p)}
          onDelete={() => deleteNote(selected)}
        />
      ) : (
        wide && (
          <div className="flex min-h-0 flex-1 items-center justify-center text-muted-foreground text-xs">{tr("Choose a note to view or edit")}</div>
        )
      )}
    </div>
  );
}

function NoteDetail({
  nodeId,
  note,
  plans,
  session,
  pinned,
  wide,
  readOnly,
  onBack,
  onLinkPlan,
  onDelete,
}: {
  nodeId: string;
  note: Note;
  plans: Plan[];
  session?: Session;
  pinned: boolean;
  wide: boolean;
  readOnly: boolean;
  onBack: () => void;
  onLinkPlan: (planName: string) => void;
  onDelete: () => void;
}) {
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [body, setBody] = useState(note.body);
  const [saving, setSaving] = useState(false);
  const savedBodyRef = useRef(note.body);
  const latestBodyRef = useRef(note.body);
  const dirty = body !== savedBodyRef.current;

  // Sync remote edits when not currently dirty.
  useEffect(() => {
    if (note.body !== savedBodyRef.current && latestBodyRef.current === savedBodyRef.current) {
      setBody(note.body);
      savedBodyRef.current = note.body;
      latestBodyRef.current = note.body;
    }
  }, [note.body]);

  const flushSave = useCallback(async () => {
    const next = latestBodyRef.current;
    if (readOnly || next === savedBodyRef.current || !next.trim()) return;
    setSaving(true);
    try {
      const res = await attempt(tr("Couldn't save the note"), () =>
        nodeApi(nodeId).knowledge.updateNote({ name: note.name, body: next }),
      );
      if (res?.note) savedBodyRef.current = res.note.body;
    } finally {
      setSaving(false);
    }
  }, [nodeId, note.name, readOnly]);

  // Debounced auto-save while editing; input stays enabled throughout.
  useEffect(() => {
    if (!editing || !dirty || readOnly) return;
    const t = setTimeout(() => void flushSave(), AUTOSAVE_MS);
    return () => clearTimeout(t);
  }, [editing, body, dirty, readOnly, flushSave]);

  const time = note.updateTime ? formatRelativeTime(timestampDate(note.updateTime)) : "";

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1.5 border-divider border-b px-3 py-2">
        {!wide && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => {
              void flushSave();
              onBack();
            }}
          >
            <ArrowLeftIcon className="size-3.5" />{tr("Back")}</Button>
        )}
        <div className="flex min-w-0 flex-1 items-center gap-1.5 text-muted-foreground text-xs">
          {note.originSession && (
            <>
              <button
                type="button"
                onClick={() =>
                  void navigate({
                    to: "/s/$node/$session",
                    params: { node: nodeId, session: sessionIdOf(note.originSession) },
                  })
                }
                className="shrink-0 cursor-pointer text-info-foreground hover:underline"
              >{tr("From session ↗")}</button>
              <span>·</span>
            </>
          )}
          {time && <span className="truncate tabular-nums">{time}</span>}
          {saving ? (
            <span className="shrink-0">{tr("· Saving…")}</span>
          ) : dirty ? (
            <span className="shrink-0 text-warning-foreground">{tr("· Unsaved")}</span>
          ) : (
            editing && <span className="shrink-0">{tr("· Autosave")}</span>
          )}
        </div>
        {session && !readOnly && (
          <Button
            type="button"
            variant={pinned ? "secondary" : "outline"}
            size="xs"
            onClick={() => void toggleSessionPin(nodeId, session, note.name, !pinned)}
          >
            <PinIcon className="size-3" />
            {pinned ? tr("Attached to this session") : tr("Attach to this session")}
          </Button>
        )}
        {!readOnly && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={editing ? tr("Preview note") : tr("Edit note")}
            title={editing ? tr("Preview") : tr("Edit")}
            onClick={() => {
              if (editing) void flushSave();
              setEditing((v) => !v);
            }}
          >
            {editing ? <EyeIcon className="size-3.5" /> : <PencilIcon className="size-3.5" />}
          </Button>
        )}
        <NoteMenu
          note={note}
          plans={plans}
          session={session}
          pinned={pinned}
          readOnly={readOnly}
          onTogglePin={() => session && void toggleSessionPin(nodeId, session, note.name, !pinned)}
          onLinkPlan={onLinkPlan}
          onDelete={onDelete}
        />
      </div>

      {editing ? (
        <textarea
          value={body}
          readOnly={readOnly}
          autoFocus
          onChange={(e) => {
            latestBodyRef.current = e.target.value;
            setBody(e.target.value);
          }}
          onBlur={() => void flushSave()}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
              e.preventDefault();
              void flushSave();
            }
          }}
          spellCheck={false}
          aria-label={tr("Edit note content")}
          className="pane-scroll min-h-0 flex-1 resize-none bg-transparent px-4 py-3 font-mono text-[12.5px] text-foreground leading-relaxed outline-none"
        />
      ) : (
        <div
          className="pane-scroll min-h-0 flex-1 overflow-y-auto px-4 py-3.5"
          onDoubleClick={() => !readOnly && setEditing(true)}
        >
          <div className="max-w-[720px]">
            <Markdown text={body} className="text-[13px]" />
          </div>
        </div>
      )}
    </div>
  );
}

function NoteMenu({
  note,
  plans,
  session,
  pinned,
  readOnly,
  onTogglePin,
  onLinkPlan,
  onDelete,
}: {
  note: Note;
  plans: Plan[];
  session?: Session;
  pinned: boolean;
  readOnly: boolean;
  onTogglePin: () => void;
  onLinkPlan: (planName: string) => void;
  onDelete: () => void;
}) {
  return (
    <Menu>
      <MenuTrigger
        aria-label={tr("More actions")}
        className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground data-popup-open:bg-accent"
      >
        <EllipsisIcon className="size-3.5" />
      </MenuTrigger>
      <MenuPopup align="end" className="w-44">
        {session && !readOnly && (
          <MenuItem onClick={onTogglePin}>
            {pinned ? <PinOffIcon /> : <PinIcon />}
            {pinned ? tr("Detach") : tr("Attach to this session")}
          </MenuItem>
        )}
        <MenuItem onClick={() => void copyText(note.body, tr("Note content copied"))}>
          <CopyIcon />{tr("Copy content")}</MenuItem>
        {!readOnly && plans.length > 0 && (
          <MenuSub>
            <MenuSubTrigger>
              <FileTextIcon />{tr("Linked plan")}</MenuSubTrigger>
            <MenuSubPopup className="w-48">
              <MenuRadioGroup value={note.plan} onValueChange={onLinkPlan}>
                <MenuRadioItem value="">{tr("No linked plan")}</MenuRadioItem>
                {plans.map((p) => (
                  <MenuRadioItem key={p.name} value={p.name}>
                    <span className="truncate">{p.title}</span>
                  </MenuRadioItem>
                ))}
              </MenuRadioGroup>
            </MenuSubPopup>
          </MenuSub>
        )}
        {!readOnly && (
          <>
            <MenuSeparator />
            <MenuItem variant="destructive" onClick={onDelete}>
              <Trash2Icon />{tr("Delete")}</MenuItem>
          </>
        )}
      </MenuPopup>
    </Menu>
  );
}
