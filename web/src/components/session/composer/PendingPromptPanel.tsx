// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerPendingUserInputPanel.tsx.

import { ChevronDownIcon, ChevronLeftIcon, ChevronRightIcon, ChevronUpIcon, ShieldQuestionIcon } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { create } from "zustand";

import { PromptKind, PromptOptionKind, PromptState, type Item, type Prompt, type PromptOption } from "@trizano/proto/node/v1/item";

import { Markdown } from "~/components/Markdown";
import { STATUS, StatusDot } from "~/components/SessionBits";
import { Button } from "~/components/ui/button";
import { Kbd } from "~/components/ui/kbd";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { cn, isComposing } from "~/lib/utils";
import type { PromptDraft } from "~/state/drafts";
import { isTopOverlay, useOverlay } from "~/state/overlay";
import { paneFocused } from "~/state/split";
import { tr } from "~/lib/i18n";

/** Answers a prompt; resolves to whether the node took the answer. */
export type AnswerFn = (item: Item, option: string, answers?: string[][], text?: string) => Promise<boolean>;

/** What the prompt's markdown does with the files, commands and images it names, as the timeline's does. */
export type MarkdownHandlers = Pick<ComponentProps<typeof Markdown>, "onOpenFile" | "onRunCommand" | "resolveMediaUrl">;

/** A single choice moves on to the next question after this long, unless anything else happens first. */
const ADVANCE_MS = 200;

/** What a waiting question or plan puts into the composer. */
export interface PromptSlots {
  attached?: ReactNode; // the panel over the input
  placeholder?: string;
  primary?: ReactNode; // in place of the send button
  onSubmit?: () => void; // what Enter and the send button do instead of sending
}

function isPendingPrompt(it: Item): boolean {
  return (
    it.body.case === "prompt" &&
    it.body.value.state === PromptState.PENDING &&
    (it.body.value.kind === PromptKind.QUESTION ||
      it.body.value.kind === PromptKind.PLAN ||
      it.body.value.kind === PromptKind.TOOL_APPROVAL)
  );
}

/** The prompts the agent waits on (questions, plans, tool approvals), oldest first. */
export function pendingPrompts(items: Item[] | undefined): Item[] {
  return items?.filter(isPendingPrompt) ?? [];
}

/** Which pending prompt shows: the one picked while it still waits, else the one now at its place, else the first. */
export function shownIndex(pending: readonly Item[], picked: { id: string; at: number } | undefined): number {
  if (!picked) return 0;
  const at = pending.findIndex((it) => it.id === picked.id);
  return at >= 0 ? at : Math.max(0, Math.min(picked.at, pending.length - 1));
}

/** Steps through the pending prompts one at a time. */
export interface PendingNav {
  index: number;
  count: number;
  go: (delta: number) => void;
  /** Counts the times the timeline led to the shown prompt, which flashes and takes the keyboard. */
  flash: number;
}

/** The pending prompt a timeline row last led to. */
const usePromptAsk = create<{ ask: { itemId: string; nonce: number } | null }>(() => ({ ask: null }));

/** Shows the pending prompt itemId over the composer waiting on it (a timeline row's "前往下方确认"). */
export function showPendingPrompt(itemId: string) {
  usePromptAsk.setState((s) => ({ ask: { itemId, nonce: (s.ask?.nonce ?? 0) + 1 } }));
}

/** The pending prompt to show over a composer, and the way to the others. */
export function usePendingPrompts(items: Item[] | undefined, onReveal?: () => void): { item: Item | undefined; nav: PendingNav } {
  const pending = pendingPrompts(items);
  const [picked, setPicked] = useState<{ id: string; at: number }>();
  const [flash, setFlash] = useState(0);
  const index = shownIndex(pending, picked);
  const revealRef = useRef(onReveal);
  revealRef.current = onReveal;
  // A row leading to a prompt this composer waits on shows it; only the ask starts this, read against what waits then.
  const ask = usePromptAsk((s) => s.ask);
  useEffect(() => {
    const at = ask ? pending.findIndex((it) => it.id === ask.itemId) : -1;
    if (at < 0) return;
    setPicked({ id: ask!.itemId, at });
    setFlash((f) => f + 1);
    revealRef.current?.();
  }, [ask]);
  const go = (delta: number) => {
    const at = (index + delta + pending.length) % pending.length;
    setPicked({ id: pending[at]!.id, at });
  };
  return { item: pending[index], nav: { index, count: pending.length, go, flash } };
}

type Draft = PromptDraft;

const freshDraft = (item: Item, prompt: Prompt): Draft => ({
  item: item.id,
  index: 0,
  chosen: prompt.questions.map(() => []),
  own: prompt.questions.map(() => ""),
  collapsed: false,
});

/**
 * Turns the pending prompt into composer slots. The composer's text is the
 * free answer to the shown question, or the feedback that sends a plan back;
 * a tool approval leaves it alone. Once an answer is on its way the panel
 * takes no other until the prompt goes, or the answer failed. The answers
 * being written are held by the caller, so they outlive the view.
 */
export function usePromptSlots({
  item,
  nav,
  agentTitle,
  text,
  setText,
  held,
  setHeld,
  onAnswer,
  markdown = {},
  paneId,
  onBackToBottom,
}: {
  item: Item | undefined;
  /** The way to the other pending prompts, when the caller shows one of several. */
  nav?: PendingNav;
  agentTitle: string;
  text: string;
  setText: (text: string) => void;
  held: Draft | undefined;
  setHeld: (f: (held: Draft | undefined) => Draft) => void;
  onAnswer: AnswerFn;
  markdown?: MarkdownHandlers;
  /** The split pane the composer is in: its keys act while that pane is focused. */
  paneId?: string;
  /** Present while the timeline is scrolled away from the bottom: collapses the card to a single bar. */
  onBackToBottom?: () => void;
}): PromptSlots {
  const [answering, setAnswering] = useState<string>(); // the prompt an answer went to
  const prompt = item?.body.case === "prompt" ? item.body.value : undefined;
  // The pending move to the next question; typing, another choice, going elsewhere or answering cancels it.
  const advanceTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const cancelAdvance = () => clearTimeout(advanceTimer.current);
  const later = (move: () => void) => {
    cancelAdvance();
    advanceTimer.current = setTimeout(move, ADVANCE_MS);
  };
  useEffect(() => () => clearTimeout(advanceTimer.current), [item?.id]);
  useEffect(() => {
    if (text) clearTimeout(advanceTimer.current);
  }, [text]);
  const slots: Slots | undefined = (() => {
    if (!item || !prompt) return undefined;
    if (onBackToBottom) {
      return {
        attached: <CollapsedPromptBar prompt={prompt} agentTitle={agentTitle} nav={nav} onBackToBottom={onBackToBottom} />,
      };
    }
    const draft = held?.item === item.id ? held : freshDraft(item, prompt);
    const update = (f: (d: Draft) => Draft) => setHeld((h) => f(h?.item === item.id ? h : freshDraft(item, prompt)));
    const busy = answering === item.id;
    const answer: AnswerFn = async (...args) => {
      if (busy) return false;
      cancelAdvance();
      setAnswering(item.id);
      const ok = await onAnswer(...args);
      // The text answered a question or sent a plan back; beside an approval it is a draft of the next message.
      if (ok && prompt.kind !== PromptKind.TOOL_APPROVAL) setText("");
      if (!ok) setAnswering(undefined);
      return ok;
    };
    const args = { item, prompt, draft, update, text, setText, busy, nav, onAnswer: answer, md: markdown, later, cancelAdvance };
    if (prompt.kind === PromptKind.TOOL_APPROVAL) return approvalSlots(args);
    const own = prompt.kind === PromptKind.PLAN ? planSlots({ ...args, agentTitle }) : questionSlots(args);
    // An approval shows the way to the others in its header; a question or plan above itself.
    if (!nav || nav.count < 2) return own;
    return {
      ...own,
      attached: (
        <>
          <div className="flex justify-end px-3 pt-1.5">
            <PendingSwitcher nav={nav} />
          </div>
          {own.attached}
        </>
      ),
    };
  })();
  useDigitShortcuts(slots?.choose, paneId);
  // Esc denies a waiting approval, and Enter allows it once, while no field has the keys and nothing is open over it.
  useOverlay("approval", slots?.deny !== undefined, () => slots!.deny!(), () => !typing() && paneFocused(paneId));
  useEnterAllows(slots?.allow, paneId);
  return slots ?? {};
}

const TEXT_FIELD = "input, textarea, select, [contenteditable]";
const typing = () => document.activeElement?.closest(TEXT_FIELD) != null;

// Enter on any of these is theirs: it presses the button, follows the link, picks the item.
const CONTROL = `${TEXT_FIELD}, button, a[href], [role=button], [role=tab], [role=menuitem], [role=option], [role=checkbox], [role=radio]`;

/** Enter allows the shown approval once, while it is what Esc would answer too and no control has the keyboard. */
function useEnterAllows(allow: (() => void) | undefined, paneId: string | undefined) {
  const latest = useRef(allow);
  useEffect(() => {
    latest.current = allow;
  });
  const on = allow !== undefined;
  useEffect(() => {
    if (!on) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || e.defaultPrevented || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey || isComposing(e)) return;
      if (!paneFocused(paneId) || (e.target as Element).closest(CONTROL) || !isTopOverlay("approval")) return;
      e.preventDefault();
      latest.current?.();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [on, paneId]);
}

/** Single-line summary shown while the reader scrolled up through history: no direct approval, only back-to-bottom. */
function CollapsedPromptBar({
  prompt,
  agentTitle,
  nav,
  onBackToBottom,
}: {
  prompt: Prompt;
  agentTitle: string;
  nav: PendingNav | undefined;
  onBackToBottom: () => void;
}) {
  const status = prompt.kind === PromptKind.PLAN ? "plan" : prompt.kind === PromptKind.QUESTION ? "question" : "approval";
  const summary =
    prompt.kind === PromptKind.PLAN
      ? tr("{0} proposed a plan", agentTitle)
      : prompt.kind === PromptKind.QUESTION
        ? prompt.questions[0]?.question || prompt.title
        : prompt.title;
  const info = STATUS[status];
  return (
    <div
      role="region"
      aria-label={prompt.title}
      className={cn(
        "-mb-2 flex items-center gap-2 rounded-t-composer px-3.5 py-2 text-xs",
        status === "approval" && "bg-warning-surface/60",
      )}
    >
      <StatusDot status={status} />
      <span className={cn("shrink-0 font-semibold", info.text)}>{info.label}</span>
      <span className="min-w-0 flex-1 truncate text-foreground/85">{summary}</span>
      {nav && nav.count > 1 && (
        <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
          {nav.index + 1} / {nav.count}
        </span>
      )}
      <Button variant="secondary" size="xs" className="h-6 shrink-0 px-2 text-[11px]" onClick={onBackToBottom}>{tr("Back to the bottom and expand")}</Button>
    </div>
  );
}

/** ‹ 1 / N ›: the shown prompt among those waiting. */
function PendingSwitcher({ nav }: { nav: PendingNav }) {
  return (
    <span className="flex shrink-0 items-center gap-0.5 text-muted-foreground text-xs tabular-nums">
      <Button variant="ghost" size="icon-xs" aria-label={tr("Previous pending item")} onClick={() => nav.go(-1)}>
        <ChevronLeftIcon className="size-3.5" />
      </Button>
      <span aria-live="polite">
        {nav.index + 1} / {nav.count}
      </span>
      <Button variant="ghost" size="icon-xs" aria-label={tr("Next pending item")} onClick={() => nav.go(1)}>
        <ChevronRightIcon className="size-3.5" />
      </Button>
    </span>
  );
}

/** Keys 1–9 pick a choice, unless the person is typing somewhere. */
function useDigitShortcuts(choose: ((i: number) => void) | undefined, paneId: string | undefined) {
  useEffect(() => {
    if (!choose) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || !paneFocused(paneId)) return;
      const target = e.target as HTMLElement;
      if (target.isContentEditable || target.closest("input, textarea, select, [role=dialog], [data-slot$=popup]")) return;
      const digit = Number.parseInt(e.key, 10);
      if (!(digit >= 1 && digit <= 9)) return;
      e.preventDefault();
      choose(digit - 1);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [choose, paneId]);
}

interface SlotArgs {
  item: Item;
  prompt: Prompt;
  draft: Draft;
  update: (f: (d: Draft) => Draft) => void;
  text: string;
  setText: (text: string) => void;
  busy: boolean; // an answer is on its way
  nav: PendingNav | undefined;
  onAnswer: AnswerFn;
  md: MarkdownHandlers;
  /** Runs move after ADVANCE_MS unless cancelled first. */
  later: (move: () => void) => void;
  cancelAdvance: () => void;
}

/** Besides the slots, what the keys do: 1–9 pick a choice, Enter allows an approval once, Esc denies it. */
type Slots = PromptSlots & { choose?: (i: number) => void; allow?: () => void; deny?: () => void };

const SUBMIT_BUTTON =
  "h-7 cursor-pointer rounded-full bg-primary px-4 font-medium text-primary-foreground text-sm transition-opacity hover:bg-primary/90 disabled:cursor-default disabled:opacity-40";

/** A question prompt that came with no questions: its text asks, and the composer's text answers. */
function freeAnswerSlots({ item, prompt, text, busy, onAnswer, md }: SlotArgs): Slots {
  // With no submit option the node takes its default one.
  const submit = prompt.options.find((o) => o.kind === PromptOptionKind.ALLOW_ONCE)?.id ?? "";
  const decline = prompt.options.find((o) => o.kind === PromptOptionKind.DENY);
  const answer = text.trim();
  // An empty answer would spend the question.
  const send = () => {
    if (answer) void onAnswer(item, submit, [], answer);
  };
  return {
    placeholder: tr("Write your answer"),
    onSubmit: send,
    primary: (
      <div className="flex shrink-0 items-center gap-1">
        {decline && (
          <Button variant="ghost" size="xs" className="text-muted-foreground" disabled={busy} onClick={() => void onAnswer(item, decline.id)}>{tr("Skip")}</Button>
        )}
        <button type="button" disabled={busy || !answer} onClick={send} className={SUBMIT_BUTTON}>{tr("Commit")}</button>
      </div>
    ),
    attached: (
      <div className="max-h-[40dvh] overflow-y-auto px-4 pt-1.5 pb-1">
        <p className="text-muted-foreground text-sm">{prompt.title}</p>
        {prompt.body && <Markdown text={prompt.body} className="text-foreground/85" {...md} />}
      </div>
    ),
  };
}

function questionSlots(args: SlotArgs): Slots {
  if (args.prompt.questions.length === 0) return freeAnswerSlots(args);
  const { item, prompt, draft, update, text, setText, busy, onAnswer, md, later, cancelAdvance } = args;
  const { index, chosen, own } = draft;
  const question = prompt.questions[index]!;
  const last = index === prompt.questions.length - 1;
  const ownAt = (i: number) => (i === index ? text : own[i]!).trim();
  const answerAt = (i: number) => {
    const typed = ownAt(i);
    if (!typed) return chosen[i]!;
    return prompt.questions[i]!.multiSelect ? [...chosen[i]!, typed] : [typed];
  };
  const canAdvance = question.optional || answerAt(index).length > 0;
  // With no submit option the node takes its default one.
  const submit = prompt.options.find((o) => o.kind === PromptOptionKind.ALLOW_ONCE)?.id ?? "";
  const decline = prompt.options.find((o) => o.kind === PromptOptionKind.DENY);

  const go = (to: number, typed = text) => {
    cancelAdvance();
    update((d) => ({ ...d, index: to, own: d.own.with(index, typed) }));
    setText(own[to]!);
  };
  const advance = () => {
    if (!canAdvance) return;
    if (!last) return go(index + 1);
    void onAnswer(item, submit, prompt.questions.map((_, i) => answerAt(i)));
  };
  const choose = (i: number) => {
    if (i >= question.choices.length || draft.collapsed || busy) return;
    const label = question.choices[i]!.label;
    const labels = chosen[index]!;
    const next = !question.multiSelect ? [label] : labels.includes(label) ? labels.filter((l) => l !== label) : [...labels, label];
    update((d) => ({ ...d, chosen: d.chosen.with(index, next) }));
    // For single-select, a picked choice answers instead of the typed text.
    if (!question.multiSelect) setText("");
    if (!question.multiSelect && !last) later(() => go(index + 1, ""));
    else cancelAdvance();
  };
  const picked = (label: string) => (question.multiSelect || !text.trim()) && chosen[index]!.includes(label);

  return {
    choose,
    placeholder: question.choices.length > 0 ? tr("Pick one, or write your own answer") : question.optional ? tr("Optional; leave empty to continue") : tr("Write your answer"),
    onSubmit: advance,
    primary: (
      <div className="flex shrink-0 items-center gap-1">
        {decline && (
          <Button variant="ghost" size="xs" className="text-muted-foreground" disabled={busy} onClick={() => void onAnswer(item, decline.id)}>{tr("Skip")}</Button>
        )}
        {index > 0 && (
          <Button variant="ghost" size="xs" disabled={busy} onClick={() => go(index - 1)}>{tr("Previous question")}</Button>
        )}
        <button type="button" disabled={busy || !canAdvance} onClick={advance} className={SUBMIT_BUTTON}>
          {last ? tr("Commit") : tr("Next question")}
        </button>
      </div>
    ),
    attached: (
      <div>
        <button
          type="button"
          onClick={() => update((d) => ({ ...d, collapsed: !d.collapsed }))}
          aria-expanded={!draft.collapsed}
          className="flex w-full cursor-pointer items-center gap-2 px-4 py-1.5 text-left text-sm"
        >
          <span className="shrink-0 text-muted-foreground">{question.header || prompt.title}</span>
          {draft.collapsed && <span className="min-w-0 flex-1 truncate text-foreground/80">{question.question}</span>}
          <span className="ms-auto flex shrink-0 items-center gap-1 text-muted-foreground text-xs tabular-nums">
            {prompt.questions.length > 1 && `${index + 1}/${prompt.questions.length}`}
            <ChevronDownIcon className={cn("size-3.5 transition-transform", draft.collapsed && "rotate-180")} />
          </span>
        </button>
        {!draft.collapsed && (
          <div className="max-h-[40dvh] overflow-y-auto ps-4 pe-3 pb-1">
            <Markdown text={question.question} className="text-foreground/85" {...md} />
            {question.multiSelect && <p className="mt-0.5 text-muted-foreground text-xs">{tr("Multiple choice")}</p>}
            {question.choices.length > 0 && (
              <div className="-ms-2 mt-1.5">
                {question.choices.map((c, i) => (
                  <button
                    key={`${i}-${c.label}`}
                    type="button"
                    aria-pressed={picked(c.label)}
                    disabled={busy}
                    onClick={() => choose(i)}
                    className={cn(
                      "flex w-full cursor-pointer items-start gap-2.5 rounded-md py-1.5 ps-2 text-left outline-none transition-colors focus-visible:ring-1 focus-visible:ring-primary/25 focus-visible:ring-inset",
                      picked(c.label) ? "text-foreground" : "text-foreground/70 hover:bg-foreground/[0.04]",
                    )}
                  >
                    <span className="flex h-5 shrink-0 items-center">
                      <Mark multi={question.multiSelect} checked={picked(c.label)} />
                    </span>
                    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <span className="font-medium text-sm">{c.label}</span>
                      {c.description && c.description !== c.label && <span className="text-2xs text-subtle">{c.description}</span>}
                    </span>
                    {i < 9 && (
                      <span className="flex h-5 w-7 shrink-0 items-center justify-center">
                        <Kbd>{i + 1}</Kbd>
                      </span>
                    )}
                  </button>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    ),
  };
}

function Mark({ multi, checked }: { multi: boolean; checked: boolean }) {
  return (
    <span
      aria-hidden
      className={cn(
        "relative inline-flex size-4 shrink-0 items-center justify-center border border-foreground/55 bg-background",
        multi ? "rounded-[4px]" : "rounded-full",
      )}
    >
      {checked &&
        (multi ? (
          <span className="-inset-px absolute flex items-center justify-center rounded-[4px] bg-primary text-primary-foreground">
            <svg viewBox="0 0 12 12" className="size-3" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
              <path d="M2.5 6.2 5 8.5 9.5 3.5" />
            </svg>
          </span>
        ) : (
          <span className="-inset-px absolute flex items-center justify-center rounded-full bg-primary before:size-1.5 before:rounded-full before:bg-primary-foreground" />
        ))}
    </span>
  );
}

function planSlots({ item, prompt, agentTitle, text, busy, onAnswer, md }: SlotArgs & { agentTitle: string }): Slots {
  const execute = prompt.options.find((o) => o.kind === PromptOptionKind.ALLOW_ONCE);
  const always = prompt.options.find((o) => o.kind === PromptOptionKind.ALLOW_ALWAYS);
  const keep = prompt.options.find((o) => o.kind === PromptOptionKind.DENY);
  const feedback = text.trim();
  const sendBack = keep && (() => void onAnswer(item, keep.id, undefined, feedback));
  return {
    ...(keep ? { placeholder: tr("Write what to change, or carry out the plan") } : {}),
    ...(feedback && sendBack ? { onSubmit: sendBack } : {}),
    attached: (
      <PlanPanel key={item.id} title={tr("{0} proposed a plan", agentTitle)} body={prompt.body} md={md}>
        {keep && sendBack && (
          <Button variant="secondary" size="sm" disabled={busy} onClick={sendBack}>
            {feedback ? tr("Revise as noted") : keep.label}
          </Button>
        )}
        <div className="flex">
          {/* With no execute option the node takes its default one. */}
          <Button size="sm" disabled={busy} className={cn(always && "rounded-e-none")} onClick={() => void onAnswer(item, execute?.id ?? "")}>
            {execute?.label ?? tr("Carry out plan")}
          </Button>
          {always && (
            <Menu>
              <MenuTrigger
                disabled={busy}
                render={<Button size="sm" aria-label={tr("More ways to carry out")} className="rounded-s-none border-s-primary-foreground/20 px-1.5" />}
              >
                <ChevronDownIcon />
              </MenuTrigger>
              <MenuPopup side="top" align="end">
                <MenuItem onClick={() => void onAnswer(item, always.id)}>{always.label}</MenuItem>
              </MenuPopup>
            </Menu>
          )}
        </div>
      </PlanPanel>
    ),
  };
}

/**
 * Splits tool-approval options into directly actionable controls:
 * primary deny, primary single-use allow, primary session/class allow,
 * and any extra options behind the overflow menu.
 */
export function partitionApprovalOptions(options: readonly PromptOption[]) {
  const deny = options.find((o) => o.kind === PromptOptionKind.DENY);
  const allowOnce =
    options.find((o) => o.kind === PromptOptionKind.ALLOW_ONCE) ??
    options.find((o) => o !== deny && o.kind !== PromptOptionKind.ALLOW_ALWAYS);
  const allowAlways = options.find((o) => o.kind === PromptOptionKind.ALLOW_ALWAYS && o !== allowOnce);
  const more = options.filter((o) => o !== deny && o !== allowOnce && o !== allowAlways);
  return { deny, allowOnce, allowAlways, more };
}

/**
 * The one place a tool approval is answered: docked over the composer, so it
 * stays in reach wherever the timeline is scrolled, with the way to the other
 * approvals waiting, if any. Enter allows it once and Esc denies it, while no
 * field has the keys.
 */
function approvalSlots({ item, prompt, draft, update, busy, nav, onAnswer, md }: SlotArgs): Slots {
  const { deny, allowOnce, allowAlways, more } = partitionApprovalOptions(prompt.options);
  const hasBody = prompt.body.trim().length > 0;
  const toggleCollapse = () => update((d) => ({ ...d, collapsed: !d.collapsed }));
  const answer = (o: PromptOption | undefined) => o && (() => void onAnswer(item, o.id));

  return {
    allow: busy ? undefined : answer(allowOnce),
    deny: busy ? undefined : answer(deny),
    attached: (
      <ApprovalCard key={`${item.id}:${nav?.flash ?? 0}`} title={prompt.title} flash={(nav?.flash ?? 0) > 0}>
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-xs">
            <ShieldQuestionIcon className="size-3.5 shrink-0 text-amber-600 dark:text-amber-300" />
            <span className="truncate font-medium text-foreground">{tr("Needs approval:")}<span className="select-text font-normal">{prompt.title}</span>
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {nav && nav.count > 1 && <PendingSwitcher nav={nav} />}
            {hasBody && (
              <button
                type="button"
                aria-label={draft.collapsed ? tr("Show details") : tr("Hide details")}
                onClick={toggleCollapse}
                className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
              >
                {draft.collapsed ? <ChevronDownIcon className="size-3.5" /> : <ChevronUpIcon className="size-3.5" />}
              </button>
            )}
          </div>
        </div>
        {hasBody && !draft.collapsed && (
          <div className="max-h-[160px] overflow-auto rounded-lg border border-divider/70 bg-background/60 px-3 py-2">
            <Markdown text={prompt.body} className="text-xs" {...md} />
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-amber-600 text-xs dark:text-amber-300/90">{tr("Waiting for your approval")}</span>
          {(allowOnce || deny) && (
            <span className="hidden text-2xs text-muted-foreground pointer-fine:inline">
              {allowOnce && (
                <>
                  <Kbd>Enter</Kbd> {allowOnce.label}
                </>
              )}
              {allowOnce && deny && " · "}
              {deny && (
                <>
                  <Kbd>Esc</Kbd> {deny.label}
                </>
              )}
            </span>
          )}
          <div className="ms-auto flex flex-wrap items-center gap-2">
            {deny && (
              <Button variant="secondary" size="xs" disabled={busy} onClick={answer(deny)}>
                {deny.label}
              </Button>
            )}
            {allowAlways && (
              <Button variant="outline" size="xs" disabled={busy} title={allowAlways.label} className="max-w-64 truncate" onClick={answer(allowAlways)}>
                {allowAlways.label}
              </Button>
            )}
            {allowOnce && (
              <Button size="xs" disabled={busy} onClick={answer(allowOnce)}>
                {allowOnce.label}
              </Button>
            )}
            {more.length > 0 && (
              <Menu>
                <MenuTrigger disabled={busy} render={<Button variant="ghost" size="xs" />}>{tr("More")}<ChevronDownIcon />
                </MenuTrigger>
                <MenuPopup side="top" align="end">
                  {more.map((o) => (
                    <MenuItem key={o.id} className={cn(o.kind === PromptOptionKind.DENY && "text-destructive")} onClick={answer(o)}>
                      {o.label}
                    </MenuItem>
                  ))}
                </MenuPopup>
              </Menu>
            )}
          </div>
        </div>
      </ApprovalCard>
    ),
  };
}

/** The approval's card; led to from the timeline, it flashes and takes the keyboard, so Enter and Esc answer it. */
function ApprovalCard({ title, flash, children }: { title: string; flash: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (flash) ref.current!.focus({ preventScroll: true });
  }, [flash]);
  return (
    <div
      ref={ref}
      role="region"
      tabIndex={-1}
      aria-label={title}
      className={cn("flex flex-col gap-2 rounded-t-composer px-4 pt-2.5 pb-1.5 outline-none", flash && "animate-quote-flash")}
    >
      {children}
    </div>
  );
}

/** Plans taller than this show their start, faded out, until expanded. */
const PLAN_PEEK_PX = 300;

function PlanPanel({ title, body, md, children }: { title: string; body: string; md: MarkdownHandlers; children: ReactNode }) {
  const [expanded, setExpanded] = useState(false);
  const [long, setLong] = useState(false);
  const content = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const el = content.current!;
    const observer = new ResizeObserver(() => setLong(el.offsetHeight > PLAN_PEEK_PX));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  return (
    <div className="flex flex-col gap-2 px-4 pt-2.5 pb-1">
      <p className="text-muted-foreground text-xs">{title}</p>
      <div
        className={cn(
          long && !expanded && "max-h-[300px] overflow-hidden [mask-image:linear-gradient(to_bottom,black_calc(100%-40px),transparent)]",
          expanded && "max-h-[50dvh] overflow-y-auto",
        )}
      >
        <div ref={content}>
          <Markdown text={body} {...md} />
        </div>
      </div>
      <div className="flex items-center gap-2">
        {long && (
          <Button variant="link" size="xs" className="px-0 text-muted-foreground" onClick={() => setExpanded(!expanded)}>
            {expanded ? tr("Collapse plan") : tr("View full plan")}
          </Button>
        )}
        <div className="ms-auto flex items-center gap-2">{children}</div>
      </div>
    </div>
  );
}
