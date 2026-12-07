// The agent chat on the IDE window's side (docs/ide.md §16.3): one of the
// workspace's conversations with the timeline, draft and annotations the
// Agents window shows for it (all kept by its scope, timelineKey), or a
// composer that starts a new one. Files its messages open go to the files of
// the workspace (panes.openFile), which the IDE window's editor shows.

import { useNavigate } from "@tanstack/react-router";
import { CheckIcon, ChevronDownIcon, PlusIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useState, type JSX, type ReactNode } from "react";

import type { Agent } from "@trizano/proto/node/v1/agent";
import type { Session } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { AgentIcon } from "~/components/AgentIcon";
import { StatusDot, useSessionStatus } from "~/components/SessionBits";
import { Composer, SessionComposer } from "~/components/session/composer/Composer";
import { ModelPicker } from "~/components/session/composer/ModelPicker";
import { ModeMenu } from "~/components/session/composer/ModeMenu";
import { PlanToggle } from "~/components/session/composer/PlanToggle";
import { DelegatedSubagentComposer, NativeSubagentComposer } from "~/components/session/composer/SubagentComposers";
import { SubagentOverlay } from "~/components/session/timeline/SubagentOverlay";
import { Timeline } from "~/components/session/timeline/Timeline";
import { useSessionHandlers } from "~/components/session/useSessionHandlers";
import { Ago } from "~/components/sidebar/SessionRow";
import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { Spinner } from "~/components/ui/spinner";
import { diffAnnotationLine } from "~/lib/diff";
import { usePrefs, type NewSessionPrefs } from "~/lib/prefs";
import { markSeen } from "~/lib/seen";
import { mergeSkillCommands, useWorkspaceSkills } from "~/lib/skills";
import type { SubagentRef } from "~/lib/subagents";
import type { UploadedAttachment } from "~/lib/uploads";
import { nodeApi } from "~/rpc/client";
import { annotationsStore, useScopeAnnotations } from "~/state/annotations";
import { updateDraft, useDraft } from "~/state/drafts";
import { panes, wsKey } from "~/state/panes";
import { sessionIdOf, timelineKey, useAppStore, useNode, useSession, useTimeline } from "~/state/store";
import { loadTimeline, openTimeline, putSession } from "~/state/sync";
import { attempt } from "~/state/toast";

import { newChatChoice, workspaceSessions } from "./agentPanel";
import { tr, trx } from "~/lib/i18n";

export interface IdeAgentPanelProps {
  nodeId: string;
  /** The workspace's resource name, "workspaces/…". */
  workspace: string;
  /** The session's resource name, "sessions/…"; undefined before one is chosen or created. */
  session: string | undefined;
  /** Shows another session of the workspace or the one just created; undefined for "新对话". */
  onSession: (session: string | undefined) => void;
}

export function IdeAgentPanel({ nodeId, workspace, session, onSession }: IdeAgentPanelProps): JSX.Element {
  const node = useNode(nodeId);
  const live = useAppStore((s) => s.stream === "live");
  const sessions = useMemo(() => workspaceSessions(Object.values(node?.sessions ?? {}), workspace), [node?.sessions, workspace]);
  const current = useSession(nodeId, session ?? "");
  // The machine's workspaces come with the rest of its state, before the stream is live.
  const ws = node?.workspaces[workspace];
  if (!node || !ws) return <Notice>{live ? tr("Workspace not found") : <Spinner />}</Notice>;

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col bg-background">
      <header className="flex h-9 shrink-0 items-center gap-1 border-divider border-b ps-1.5 pe-1">
        <Menu>
          <MenuTrigger className="group/title inline-flex h-7 min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-left text-sm outline-none transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent">
            {current && <AgentIcon agent={current.agent} className="size-3.5" />}
            <span className="min-w-0 truncate font-medium text-foreground">{session === undefined ? tr("New chat") : (current?.title ?? tr("Session not found"))}</span>
            <ChevronDownIcon className="size-3.5 shrink-0 text-muted-foreground/70 group-hover/title:text-foreground" />
          </MenuTrigger>
          <MenuPopup align="start" className="max-h-80 w-72">
            {sessions.length === 0 ? (
              <MenuItem disabled>{tr("No chats in this workspace yet")}</MenuItem>
            ) : (
              sessions.map((s) => (
                <MenuItem key={s.name} onClick={() => onSession(s.name)}>
                  <SessionLine nodeId={nodeId} session={s} current={s.name === session} />
                </MenuItem>
              ))
            )}
          </MenuPopup>
        </Menu>
        <Hint label={tr("New chat")} side="bottom">
          <Button variant="ghost" size="icon-xs" className="ms-auto" aria-label={tr("New chat")} onClick={() => onSession(undefined)}>
            <PlusIcon />
          </Button>
        </Hint>
      </header>
      {session === undefined ? (
        <NewChat nodeId={nodeId} agents={node.agents} workspace={ws} sessions={sessions} onShow={onSession} />
      ) : (
        <PanelChat key={session} nodeId={nodeId} agents={node.agents} sessionName={session} />
      )}
    </div>
  );
}

function Notice({ children }: { children: ReactNode }) {
  return <div className="flex h-full flex-1 items-center justify-center text-muted-foreground text-sm">{children}</div>;
}

/** A conversation as its title menu and the new chat's recent list show it: agent, title, and what it needs or when it was last active. */
function SessionLine({ nodeId, session, current }: { nodeId: string; session: Session; current: boolean }) {
  const status = useSessionStatus(nodeId, session);
  return (
    <>
      <AgentIcon agent={session.agent} className="size-3.5" />
      <span className="min-w-0 flex-1 truncate">{session.title}</span>
      {current ? <CheckIcon className="size-3.5 shrink-0 text-primary" aria-label={tr("Current chat")} /> : status ? <StatusDot status={status} /> : <Ago time={session.updateTime} />}
    </>
  );
}

/** The chat column of SessionView, narrowed to the panel: the timeline under the composer, without the panes. */
function PanelChat({ nodeId, agents, sessionName }: { nodeId: string; agents: Agent[]; sessionName: string }) {
  const navigate = useNavigate();
  const session = useSession(nodeId, sessionName);
  const timeline = useTimeline(nodeId, sessionName);
  const live = useAppStore((s) => s.stream === "live");
  const scope = timelineKey(nodeId, sessionName);
  const annotations = useScopeAnnotations(scope);
  const handlers = useSessionHandlers(nodeId, sessionName, scope);
  const [composerHeight, setComposerHeight] = useState(0);
  const [activeSubagent, setActiveSubagent] = useState<SubagentRef | null>(null);
  const [backToBottom, setBackToBottom] = useState<() => void>();
  const takeBackToBottom = useCallback((back: (() => void) | undefined) => setBackToBottom(() => back), []);
  const [highlightedItemId, setHighlightedItemId] = useState<string>();
  const [scrollTarget, setScrollTarget] = useState<{ itemId: string; nonce: number }>();

  useEffect(() => {
    if (live) void attempt(tr("Couldn't open the session"), () => openTimeline(nodeId, sessionName));
  }, [live, nodeId, sessionName]);
  // What is on screen counts as seen, as in the session view.
  const rev = session?.rev;
  useEffect(() => {
    if (rev !== undefined) markSeen(nodeId, sessionName, rev);
  }, [nodeId, sessionName, rev]);

  if (!session) return <Notice>{live ? tr("Session not found") : <Spinner />}</Notice>;
  const key = wsKey(nodeId, session.workspace);
  const agent = agents.find((a) => a.id === session.agent);
  // A note on a file quote leads to it in the editor, one on a diff line to the diff, any other to its message.
  const jumpToAnnotation = (itemId: string) => {
    const ann = annotations.find((a) => a.itemId === itemId);
    if (ann?.location) return panes.openFile(scope, key, ann.location.path, ann.location.startLine);
    const line = diffAnnotationLine(itemId);
    if (line) panes.showDiffLine(scope, key, line.path, line.line);
    else setScrollTarget({ itemId, nonce: Date.now() });
  };

  return (
    <div className="@container/chat-panel relative flex min-h-0 min-w-0 flex-1 [&_.chat-lane]:px-4">
      <Timeline
        nodeId={nodeId}
        session={session}
        agent={agent}
        items={timeline?.items}
        earlier={timeline?.earlier ?? 0}
        onLoadEarlier={() => attempt(tr("Couldn't load earlier chats"), () => loadTimeline(nodeId, sessionName, true))}
        onAnswer={handlers.onAnswer}
        onOpenFile={handlers.onOpenFile}
        onRunCommand={handlers.onRunCommand}
        resolveMediaUrl={handlers.resolveMediaUrl}
        onOpenSubagent={setActiveSubagent}
        onBackToBottom={takeBackToBottom}
        highlightedItemId={highlightedItemId}
        scrollTarget={scrollTarget}
        onQuote={(itemId, quote) => annotationsStore.add(scope, itemId, quote, "")}
        bottomInset={composerHeight}
      />
      {activeSubagent && (
        <SubagentOverlay
          subagent={activeSubagent}
          parentNodeId={nodeId}
          parentSession={session}
          parentAgent={agent}
          parentItems={timeline?.items}
          parentHandlers={handlers}
          scope={scope}
          bottomInset={composerHeight}
          onOpenSubagent={setActiveSubagent}
          onExpand={(childNodeId, childSession) => {
            setActiveSubagent(null);
            void navigate({ to: "/s/$node/$session", params: { node: childNodeId, session: sessionIdOf(childSession) } });
          }}
          onClose={() => setActiveSubagent(null)}
        />
      )}
      <div className="chat-lane pointer-events-none absolute inset-x-0 bottom-0 z-20 bg-linear-to-t from-50% from-background to-transparent pb-3">
        <div className="chat-content pointer-events-auto">
          {activeSubagent?.kind === "session" ? (
            <DelegatedSubagentComposer
              nodeId={activeSubagent.nodeId}
              sessionName={activeSubagent.session}
              scope={scope}
              onOpenSubagent={setActiveSubagent}
              onHeightChange={setComposerHeight}
            />
          ) : activeSubagent?.kind === "native" ? (
            <NativeSubagentComposer
              nodeId={nodeId}
              sessionName={sessionName}
              toolItemId={activeSubagent.toolItem}
              onHeightChange={setComposerHeight}
            />
          ) : (
            <SessionComposer
              nodeId={nodeId}
              session={session}
              agent={agent}
              items={timeline?.items}
              onAnswer={handlers.onAnswer}
              onReview={(path) => (path ? panes.openFile(scope, key, path) : panes.open(scope, "files"))}
              markdown={handlers}
              onOpenSubagent={setActiveSubagent}
              onBackToBottom={backToBottom}
              annotations={annotations}
              onJumpAnnotation={jumpToAnnotation}
              onHoverAnnotation={setHighlightedItemId}
              onRemoveAnnotation={(id) => annotationsStore.remove(scope, id)}
              onClearAnnotations={() => annotationsStore.clear(scope)}
              onHeightChange={setComposerHeight}
            />
          )}
        </div>
      </div>
    </div>
  );
}

/** Starts a conversation in the workspace; its draft is the workspace's, kept while the panel shows another. */
function NewChat({
  nodeId,
  agents,
  workspace,
  sessions,
  onShow,
}: {
  nodeId: string;
  agents: Agent[];
  workspace: Workspace;
  sessions: Session[];
  /** Shows a conversation: the one just created, or a recent one picked instead. */
  onShow: (session: string) => void;
}) {
  const prefs = usePrefs(nodeId);
  const [picked, setPicked] = useState<NewSessionPrefs>();
  const choice = picked ?? newChatChoice(sessions, prefs, agents);
  const agent = choice && agents.find((a) => a.id === choice.agent)!;
  const choose = (next: Partial<NewSessionPrefs>) => setPicked({ ...choice!, ...next });
  const skills = useWorkspaceSkills(nodeId, workspace.name);
  const commands = useMemo(() => mergeSkillCommands(agent?.commands ?? [], skills), [agent?.commands, skills]);
  const draftScope = `ide-new:${wsKey(nodeId, workspace.name)}`;
  const { text, attachments } = useDraft(draftScope);

  const start = async (text: string, atts: UploadedAttachment[]) => {
    const res = await attempt(tr("Couldn't create the session"), () =>
      nodeApi(nodeId).sessions.createSession({ workspace: workspace.name, ...choice!, text, attachments: atts.map((a) => a.id) }),
    );
    if (!res) return false;
    // The panel finds it in the store at once, instead of after its created event comes by.
    putSession(nodeId, res.session!);
    onShow(res.session!.name);
    return true;
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col px-4 pb-3">
      <div className="flex min-h-0 flex-1 flex-col justify-center gap-4 overflow-y-auto py-4">
        <p className="text-center text-muted-foreground text-sm">{trx("Start a new chat in \"{0}\"", workspace.title)}</p>
        {sessions.length > 0 && (
          <div className="flex flex-col">
            <span className="px-2 pb-1 text-muted-foreground text-xs">{tr("Recent chats")}</span>
            {sessions.slice(0, 5).map((s) => (
              <button
                key={s.name}
                type="button"
                onClick={() => onShow(s.name)}
                className="flex h-7 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm outline-none transition-colors hover:bg-accent focus-visible:bg-accent"
              >
                <SessionLine nodeId={nodeId} session={s} current={false} />
              </button>
            ))}
          </div>
        )}
      </div>
      <Composer
        text={text}
        onTextChange={(next) => updateDraft(draftScope, (d) => ({ ...d, text: typeof next === "function" ? next(d.text) : next }))}
        attachments={attachments}
        onAttachmentsChange={(next) =>
          updateDraft(draftScope, (d) => ({ ...d, attachments: typeof next === "function" ? next(d.attachments) : next }))
        }
        placeholder={agent ? tr("Describe your task to {0}…", agent.title) : tr("No agents available on this machine")}
        running={false}
        disabled={!agent}
        uploadNodeId={nodeId}
        onSend={start}
        menu={{ nodeId, workspace: workspace.name, commands }}
        footer={
          choice &&
          agent && (
            <>
              <ModelPicker
                nodeId={nodeId}
                agents={agents}
                value={choice}
                onChange={(next) => {
                  const switched = agents.find((a) => a.id === next.agent)!;
                  choose(next.agent === choice.agent ? next : { ...next, mode: switched.defaultMode, plan: false });
                }}
              />
              <ModeMenu agent={agent} value={choice.mode} onChange={(mode) => choose({ mode })} />
              <PlanToggle agent={agent} value={choice.plan} onChange={(plan) => choose({ plan })} />
            </>
          )
        }
      />
    </div>
  );
}
