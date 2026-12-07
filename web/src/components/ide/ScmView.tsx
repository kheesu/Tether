// Cursor/VS Code-style Source Control sidebar view for the IDE window
// (docs/ide.md §17.3 S1-E): branch switcher and push, commit message box with
// Commit/Amend split button, and collapsible "暂存的更改" / "更改" groups with
// per-group and per-file hover actions.

import {
  ArrowLeftIcon,
  ArrowUpIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  FileTextIcon,
  GitBranchIcon,
  GitBranchPlusIcon,
  MinusIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  Undo2Icon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { GitChange, type Branch, type GitFile, type GitStatus } from "@trizano/proto/node/v1/git";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { scmBadge, splitScmFiles, unstagePaths, type ScmEntry } from "~/components/ide/scm";
import { ViewButton, ViewHeader } from "~/components/ide/views";
import { baseName, dirName, filesView } from "~/components/panes/files/files";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Hint } from "~/components/ui/hint";
import { Menu, MenuItem, MenuPopup, MenuSeparator, MenuTrigger } from "~/components/ui/menu";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { Spinner } from "~/components/ui/spinner";
import { fileIcon } from "~/lib/fileIcon";
import { commitChanges, discardFiles, gitPath, pushBranch, stageFiles, switchBranch, unstageFiles, useGitStatus } from "~/lib/git";
import { keysLabel } from "~/lib/keybindings";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, useDiffJump, useFiles, wsKey } from "~/state/panes";
import { useReview } from "~/state/review";
import { attempt, toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

const POPOVER_ITEM = "flex h-7 w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 text-start text-[13px] outline-none hover:bg-accent focus-visible:bg-accent";

export function ScmView({ nodeId, workspace }: { nodeId: string; workspace: Workspace }) {
  const key = wsKey(nodeId, workspace.name);
  const git = useGitStatus(nodeId, workspace.name, "", { poll: true });
  const status = git.status;
  const active = useFiles(key).active;
  const review = useReview(nodeId, workspace.name);
  const reviewPaths = useMemo(() => new Set((review?.review?.files ?? []).map((f) => f.path)), [review]);

  const [message, setMessage] = useState("");
  const [stagedOpen, setStagedOpen] = useState(true);
  const [unstagedOpen, setUnstagedOpen] = useState(true);
  // Serialize git writes so concurrent commands never race on .git/index.lock.
  const [busyCount, setBusyCount] = useState(0);
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const busy = busyCount > 0;

  const runGit = (fn: () => Promise<unknown>) => {
    setBusyCount((n) => n + 1);
    const run = queue.current.then(fn).finally(() => setBusyCount((n) => n - 1));
    queue.current = run.catch(() => undefined);
    return run;
  };

  // A diff jump from the chat opens the requested file in the editor.
  const diffJump = useDiffJump((s) => s[key]);
  useEffect(() => {
    if (!diffJump || !status?.repository) return;
    panes.consumeDiffJump(key);
    const target = status.files.find((f) => f.path === diffJump.path || gitPath(status, f.path).relative === diffJump.path);
    const rel = target ? gitPath(status, target.path).relative : diffJump.path;
    panes.showFile(key, rel, diffJump.line);
  }, [diffJump, status, key]);

  const { staged, unstaged } = useMemo(() => splitScmFiles(status?.files ?? []), [status]);
  const hasChanges = staged.length > 0 || unstaged.length > 0;
  const trimmed = message.trim();
  const canCommit = !busy && trimmed !== "" && hasChanges;
  const canAmend = !busy && !!status?.head;

  const commit = async (amend: boolean, andPush: boolean) => {
    if (!amend && !trimmed) return;
    await runGit(async () => {
      if (!amend && staged.length === 0 && unstaged.length > 0) {
        const st = await stageFiles(nodeId, workspace.name, "", { all: true });
        if (!st) return;
      }
      const res = await commitChanges(nodeId, workspace.name, "", trimmed, amend);
      if (!res) return;
      setMessage("");
      const detail = res.sha ? (trimmed ? `${res.sha} · ${trimmed}` : res.sha) : trimmed;
      toast(amend ? tr("Amended the last commit") : tr("Commit created"), detail, { tone: "success", duration: 2500 });
      if (andPush && res.status?.branch) {
        const pushed = await pushBranch(nodeId, workspace.name, "", !res.status.upstream);
        if (pushed) toast(tr("Pushed"), pushed.output || res.status.branch, { tone: "success", duration: 2500 });
      }
    });
  };

  const push = () =>
    void runGit(async () => {
      const st = status!;
      const res = await pushBranch(nodeId, workspace.name, "", !st.upstream);
      if (res) toast(tr("Pushed"), res.output || st.branch || tr("Pushed to the remote"), { tone: "success", duration: 2500 });
    });

  const stage = (paths?: string[], all = false) => void runGit(() => stageFiles(nodeId, workspace.name, "", { paths, all }));

  const unstage = (file?: GitFile) =>
    void runGit(() => unstageFiles(nodeId, workspace.name, "", file ? { paths: unstagePaths(file) } : { all: true }));

  const discardOne = async (file: GitFile) => {
    const isUntracked = file.unstaged === GitChange.UNTRACKED && file.staged === GitChange.UNSPECIFIED;
    const ok = await confirm({
      title: tr("Discard changes to \"{0}\"?", baseName(file.path)),
      description: isUntracked ? tr("{0} is untracked and will be deleted permanently. This can't be undone.", file.path) : tr("The unstaged changes to {0} will be reverted to the index. This can't be undone.", file.path),
      action: tr("Discard changes"),
      destructive: true,
    });
    if (!ok) return;
    await runGit(async () => {
      if (await discardFiles(nodeId, workspace.name, "", { paths: [file.path] })) filesView.refresh(key);
    });
  };

  const discardAll = async () => {
    const paths = unstaged.map((e) => e.file.path);
    const untracked = unstaged.filter((e) => e.change === GitChange.UNTRACKED && e.file.staged === GitChange.UNSPECIFIED).length;
    const ok = await confirm({
      title: tr("Discard unstaged changes to all {0} files?", paths.length),
      description:
        untracked > 0
          ? tr("Tracked files will be reverted and {0} untracked files deleted permanently. This can't be undone.", untracked)
          : tr("All unstaged changes will be reverted to the index. This can't be undone."),
      action: tr("Discard all changes"),
      destructive: true,
    });
    if (!ok) return;
    await runGit(async () => {
      if (await discardFiles(nodeId, workspace.name, "", { paths })) filesView.refresh(key);
    });
  };

  const commitKey = keysLabel("mod+enter");
  const placeholder =
    staged.length > 0
      ? tr("Message ({0} to commit {1} staged files)", commitKey, staged.length)
      : unstaged.length > 0
        ? tr("Message ({0} to commit; all changes are staged automatically)", commitKey)
        : tr("Message ({0} to commit)", commitKey);

  return (
    <div className="flex h-full min-h-0 flex-col">
      <ViewHeader title={tr("Source control")}>
        <ViewButton label={tr("Refresh")} onClick={git.refresh}>
          <RefreshCwIcon />
        </ViewButton>
      </ViewHeader>
      {git.error && !status ? (
        <p className="px-4 text-destructive-foreground text-xs">{git.error}</p>
      ) : !status ? (
        <div className="flex justify-center py-6">
          <Spinner />
        </div>
      ) : !status.repository ? (
        <p className="px-4 text-muted-foreground text-xs">{tr("This workspace isn't in a git repository.")}</p>
      ) : (
        <>
          <div className="flex h-8 shrink-0 items-center gap-1.5 border-divider border-b px-2.5 text-xs">
            <BranchPicker nodeId={nodeId} workspace={workspace.name} wsKey={key} status={status} busy={busy} runGit={runGit} />
            {status.upstream && status.behind > 0 && (
              <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums" title={tr("{1} commits behind upstream {0}", status.upstream, status.behind)}>
                ↓{status.behind}
              </span>
            )}
            <Button
              variant={status.ahead > 0 || !status.upstream ? "outline" : "ghost"}
              size="xs"
              disabled={busy || !status.branch}
              onClick={push}
              className="ms-auto h-6 px-2 text-[11px]"
            >
              <ArrowUpIcon className="size-3" />
              {status.upstream ? (status.ahead > 0 ? tr("Push ↑{0}", status.ahead) : tr("Push")) : tr("Publish branch")}
            </Button>
          </div>
          <div className="shrink-0 border-divider border-b px-2.5 py-2">
            <textarea
              rows={2}
              aria-label={tr("Commit message")}
              value={message}
              placeholder={placeholder}
              onChange={(e) => setMessage(e.target.value)}
              onKeyDown={(e) => {
                if (isComposing(e.nativeEvent)) return;
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && canCommit) {
                  e.preventDefault();
                  void commit(false, false);
                }
              }}
              className="block max-h-36 min-h-[52px] w-full resize-none rounded-md border border-input bg-background px-2 py-1.5 text-[13px] leading-snug outline-none placeholder:text-placeholder focus:border-ring"
            />
            <div className="mt-1.5 flex h-7 w-full items-stretch overflow-hidden rounded-md">
              <button
                type="button"
                disabled={!canCommit}
                onClick={() => void commit(false, false)}
                className="flex min-w-0 flex-1 cursor-pointer items-center justify-center gap-1.5 bg-primary px-2 font-medium text-primary-foreground text-xs outline-none transition-colors hover:bg-primary/90 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none disabled:opacity-50"
              >
                <CheckIcon className="size-3.5 shrink-0" />{tr("Commit")}</button>
              <Menu>
                <MenuTrigger
                  aria-label={tr("More commit options")}
                  disabled={busy}
                  className="flex w-7 shrink-0 cursor-pointer items-center justify-center border-primary-foreground/20 border-s bg-primary text-primary-foreground outline-none transition-colors hover:bg-primary/90 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none disabled:opacity-50 data-popup-open:bg-primary/85"
                >
                  <ChevronDownIcon className="size-3.5" />
                </MenuTrigger>
                <MenuPopup align="end" className="w-48">
                  <MenuItem disabled={!canCommit} onClick={() => void commit(false, false)}>{tr("Commit")}</MenuItem>
                  <MenuItem disabled={!canAmend} onClick={() => void commit(true, false)}>{tr("Amend last commit")}</MenuItem>
                  <MenuSeparator />
                  <MenuItem disabled={!canCommit || !status.branch} onClick={() => void commit(false, true)}>{tr("Commit and push")}</MenuItem>
                  <MenuItem disabled={!canAmend || !status.branch} onClick={() => void commit(true, true)}>{tr("Amend and push")}</MenuItem>
                </MenuPopup>
              </Menu>
            </div>
          </div>
          <div className="pane-scroll min-h-0 flex-1 overflow-y-auto py-1">
            {!hasChanges ? (
              <p className="px-4 py-3 text-muted-foreground text-xs">{tr("No uncommitted changes.")}</p>
            ) : (
              <>
                {staged.length > 0 && (
                  <ScmSection
                    title={tr("Staged changes")}
                    count={staged.length}
                    open={stagedOpen}
                    onToggle={() => setStagedOpen((o) => !o)}
                    actions={
                      <RowAction label={tr("Unstage all changes")} disabled={busy} onClick={() => unstage()}>
                        <MinusIcon />
                      </RowAction>
                    }
                  >
                    {staged.map((entry) => (
                      <ScmFileRow
                        key={`s:${entry.file.path}`}
                        entry={entry}
                        status={status}
                        active={active}
                        reviewPaths={reviewPaths}
                        busy={busy}
                        onOpen={(rel) => panes.showFile(key, rel)}
                        actions={
                          <RowAction label={tr("Unstage changes")} disabled={busy} onClick={() => unstage(entry.file)}>
                            <MinusIcon />
                          </RowAction>
                        }
                      />
                    ))}
                  </ScmSection>
                )}
                {unstaged.length > 0 && (
                  <ScmSection
                    title={tr("Changes")}
                    count={unstaged.length}
                    open={unstagedOpen}
                    onToggle={() => setUnstagedOpen((o) => !o)}
                    actions={
                      <>
                        <RowAction label={tr("Discard all changes")} disabled={busy} onClick={() => void discardAll()}>
                          <Undo2Icon />
                        </RowAction>
                        <RowAction label={tr("Stage all changes")} disabled={busy} onClick={() => stage(undefined, true)}>
                          <PlusIcon />
                        </RowAction>
                      </>
                    }
                  >
                    {unstaged.map((entry) => (
                      <ScmFileRow
                        key={`u:${entry.file.path}`}
                        entry={entry}
                        status={status}
                        active={active}
                        reviewPaths={reviewPaths}
                        busy={busy}
                        onOpen={(rel) => panes.showFile(key, rel)}
                        actions={
                          <>
                            <RowAction label={tr("Discard changes")} disabled={busy} onClick={() => void discardOne(entry.file)}>
                              <Undo2Icon />
                            </RowAction>
                            <RowAction label={tr("Stage changes")} disabled={busy} onClick={() => stage([entry.file.path])}>
                              <PlusIcon />
                            </RowAction>
                          </>
                        }
                      />
                    ))}
                  </ScmSection>
                )}
              </>
            )}
          </div>
        </>
      )}
    </div>
  );
}

function ScmSection(p: {
  title: string;
  count: number;
  open: boolean;
  onToggle: () => void;
  actions: ReactNode;
  children: ReactNode;
}) {
  return (
    <section aria-label={p.title} className="mb-1">
      <div className="group/sec flex h-6 items-center gap-1 ps-2 pe-2 text-[11px] font-semibold text-muted-foreground hover:bg-accent/60">
        <button
          type="button"
          aria-expanded={p.open}
          onClick={p.onToggle}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 text-left uppercase tracking-wide outline-none focus-visible:text-foreground"
        >
          <ChevronRightIcon className={cn("size-3.5 shrink-0 transition-transform", p.open && "rotate-90")} />
          <span className="truncate">{p.title}</span>
        </button>
        <div className="hidden shrink-0 items-center gap-0.5 group-hover/sec:flex group-focus-within/sec:flex pointer-coarse:flex">{p.actions}</div>
        <span className="flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-accent px-1.5 font-medium text-[10px] text-muted-foreground tabular-nums">
          {p.count}
        </span>
      </div>
      {p.open && <ul className="px-1.5 py-0.5">{p.children}</ul>}
    </section>
  );
}

function ScmFileRow(p: {
  entry: ScmEntry;
  status: GitStatus;
  active: string | null;
  reviewPaths: ReadonlySet<string>;
  busy: boolean;
  onOpen: (relative: string) => void;
  actions: ReactNode;
}) {
  const { file, change } = p.entry;
  const at = gitPath(p.status, file.path);
  const shown = at.relative === at.absolute ? file.path : at.relative;
  const name = baseName(shown);
  const dir = dirName(shown);
  const badge = scmBadge(change);
  const Icon = fileIcon(name);
  const deleted = change === GitChange.DELETED;
  const openable = !deleted || p.reviewPaths.has(at.relative);
  const isActive = at.relative === p.active;
  const tooltip = file.fromPath ? `${file.fromPath} → ${shown}` : shown;

  return (
    <li>
      <div
        className={cn(
          "group/row flex h-[22px] items-center gap-1 rounded px-1.5 text-[13px] hover:bg-accent",
          isActive && "bg-accent text-foreground",
        )}
      >
        <button
          type="button"
          title={tooltip}
          disabled={!openable}
          onClick={() => openable && p.onOpen(at.relative)}
          className={cn(
            "flex min-w-0 flex-1 items-center gap-1.5 text-left outline-none",
            openable ? "cursor-pointer" : "cursor-default",
          )}
        >
          <Icon className="size-3.5 shrink-0 text-subtle" />
          <span className={cn("max-w-[65%] shrink-0 truncate", deleted && "text-muted-foreground line-through")}>{name}</span>
          {dir && (
            <span className="min-w-0 flex-1 truncate text-left text-muted-foreground text-xs [direction:rtl]">
              <bdi>{dir}</bdi>
            </span>
          )}
        </button>
        <div className="hidden shrink-0 items-center gap-0.5 group-hover/row:flex group-focus-within/row:flex pointer-coarse:flex">
          {openable && (
            <RowAction label={tr("Open file")} disabled={false} onClick={() => p.onOpen(at.relative)}>
              <FileTextIcon />
            </RowAction>
          )}
          {p.actions}
        </div>
        <span title={badge.label} className={cn("w-3.5 shrink-0 text-center font-mono font-semibold text-[11px]", badge.color)}>
          {badge.letter}
        </span>
      </div>
    </li>
  );
}

function RowAction(p: { label: string; disabled: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <Hint label={p.label} side="top">
      <button
        type="button"
        aria-label={p.label}
        disabled={p.disabled}
        onClick={(e) => {
          e.stopPropagation();
          p.onClick();
        }}
        className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none hover:bg-background/80 hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-40 [&_svg]:size-3.5"
      >
        {p.children}
      </button>
    </Hint>
  );
}

function BranchPicker(p: {
  nodeId: string;
  workspace: string;
  wsKey: string;
  status: GitStatus;
  busy: boolean;
  runGit: (fn: () => Promise<unknown>) => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
  const label = p.status.branch || p.status.head || tr("No commits");
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        disabled={p.busy}
        title={p.status.branch ? tr("Switch branch (current: {0})", p.status.branch) : tr("Switch branch")}
        className="flex h-6 min-w-0 max-w-40 cursor-pointer items-center gap-1 rounded px-1.5 text-foreground/90 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50 data-popup-open:bg-accent"
      >
        <GitBranchIcon className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="min-w-0 truncate font-medium">{label}</span>
        <ChevronDownIcon className="size-3 shrink-0 text-muted-foreground" />
      </PopoverTrigger>
      <PopoverPopup align="start" className="w-64 rounded-menu bg-popover shadow-panel before:hidden *:data-[slot=popover-viewport]:p-1">
        {open && <BranchPickerBody {...p} onClose={() => setOpen(false)} />}
      </PopoverPopup>
    </Popover>
  );
}

function BranchPickerBody(p: {
  nodeId: string;
  workspace: string;
  wsKey: string;
  runGit: (fn: () => Promise<unknown>) => Promise<unknown>;
  onClose: () => void;
}) {
  const [branches, setBranches] = useState<Branch[]>();
  const [query, setQuery] = useState("");
  const [creating, setCreating] = useState(false);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    let live = true;
    void attempt(tr("Couldn't list branches"), () => nodeApi(p.nodeId).git.listBranches({ workspace: p.workspace })).then(
      (res) => live && res && setBranches(res.branches),
    );
    return () => {
      live = false;
    };
  }, [p.nodeId, p.workspace]);

  const shown = branches?.filter((b) => b.name.toLowerCase().includes(query.toLowerCase())) ?? [];

  const choose = (name: string, create = false) =>
    void p.runGit(async () => {
      const next = await switchBranch(p.nodeId, p.workspace, "", name, create);
      if (!next) return;
      filesView.refresh(p.wsKey);
      p.onClose();
      toast(create ? tr("Created and switched to the branch") : tr("Switched branch"), name, { tone: "success", duration: 2000 });
    });

  return (
    <div>
      <label className="flex h-8 items-center gap-2 px-2 text-[13px]">
        {creating ? <GitBranchPlusIcon className="size-3.5 shrink-0 text-subtle" /> : <SearchIcon className="size-3.5 shrink-0 text-subtle" />}
        <input
          ref={input}
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || isComposing(e.nativeEvent)) return;
            e.preventDefault();
            const first = shown.find((b) => !b.current);
            if (creating && query.trim()) choose(query.trim(), true);
            else if (!creating && first) choose(first.name);
          }}
          placeholder={creating ? tr("New branch name, Enter to create") : tr("Find branch…")}
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-placeholder"
        />
      </label>
      <div className="my-1 border-border border-t" />
      {creating ? (
        <div className="flex items-center justify-end gap-1 px-1 py-1">
          <Button
            variant="ghost"
            size="xs"
            onClick={() => {
              setCreating(false);
              input.current!.focus();
            }}
          >
            <ArrowLeftIcon />{tr("Back")}</Button>
          <Button size="xs" disabled={!query.trim()} onClick={() => choose(query.trim(), true)}>{tr("Create")}</Button>
        </div>
      ) : (
        <>
          <div className="pane-scroll max-h-60 overflow-y-auto">
            {branches === undefined ? (
              <div className="flex h-8 items-center justify-center">
                <Spinner className="size-4" />
              </div>
            ) : shown.length === 0 ? (
              <p className="px-2 py-1.5 text-muted-foreground text-xs">{tr("No matching branches")}</p>
            ) : (
              shown.map((b) => (
                <button
                  key={b.name}
                  type="button"
                  disabled={b.current}
                  className={cn(POPOVER_ITEM, b.remote && "text-muted-foreground", b.current && "cursor-default hover:bg-transparent")}
                  onClick={() => choose(b.name)}
                >
                  <CheckIcon className={cn("size-3.5 shrink-0", !b.current && "invisible")} />
                  <span className="truncate">{b.name}</span>
                </button>
              ))
            )}
          </div>
          <div className="my-1 border-border border-t" />
          <button
            type="button"
            className={POPOVER_ITEM}
            onClick={() => {
              setCreating(true);
              input.current!.focus();
            }}
          >
            <GitBranchPlusIcon className="size-3.5 shrink-0 text-subtle" />{tr("New branch…")}</button>
        </>
      )}
    </div>
  );
}
