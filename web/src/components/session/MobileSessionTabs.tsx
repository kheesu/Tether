import { Link, useNavigate } from "@tanstack/react-router";
import { XIcon } from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { SessionState, type Session } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { keyOf, readDismissed, readTabs, visited, writeDismissed, writeTabs, type SessionTabRef } from "~/components/session/sessionTabs";
import { cn } from "~/lib/utils";
import { sessionIdOf, useAppStore } from "~/state/store";
import { tr } from "~/lib/i18n";

/**
 * The phone's strip of session tabs over a conversation: the sessions shown
 * lately with the current one's parent and children, each where it first
 * came, so switching keeps the thumb's memory of where a tab is.
 */
export function MobileSessionTabs({ nodeId, session }: { nodeId: string; session: Session }) {
  const nodes = useAppStore((s) => s.nodes);
  const navigate = useNavigate();
  const currentKey = `${nodeId}/${session.name}`;

  // The current session in tree order with its parent and its children, from any machine.
  const family = useMemo(() => {
    const parent = session.parent?.session ? [{ nodeId: session.parent.nodeId || nodeId, sessionName: session.parent.session }] : [];
    const children = Object.entries(nodes).flatMap(([nid, n]) =>
      Object.values(n.sessions)
        .filter((s) => s.archiveTime === undefined && s.parent?.session === session.name && (s.parent.nodeId || nid) === nodeId)
        .map((s) => ({ nodeId: nid, sessionName: s.name })),
    );
    return [...parent, { nodeId, sessionName: session.name }, ...children];
  }, [nodes, nodeId, session]);
  const familyKeys = family.map(keyOf);
  const familyKey = familyKeys.join("\n");

  // Showing a session brings back its tab even when closed before.
  const visit = (tabs: SessionTabRef[]) => {
    const dismissed = readDismissed();
    if (dismissed.delete(currentKey)) writeDismissed(dismissed);
    return visited(tabs, family, { nodeId, sessionName: session.name }, dismissed);
  };
  const [recent, setRecent] = useState(() => visit(readTabs()));
  useEffect(() => setRecent(visit), [familyKey]);
  useEffect(() => writeTabs(recent), [recent]);

  const tabs = recent.flatMap((ref) => {
    const s = nodes[ref.nodeId]?.sessions[ref.sessionName];
    return s && s.archiveTime === undefined ? [{ ref, session: s }] : [];
  });
  if (tabs.length < 2) return null;

  const close = (keys: string[]) => {
    const dismissed = readDismissed();
    for (const k of keys) dismissed.add(k);
    writeDismissed(dismissed);
    setRecent(recent.filter((t) => !keys.includes(keyOf(t))));
  };
  // The current tab closes into its right-hand neighbor, or its left-hand one at the end.
  const closeCurrent = () => {
    const i = tabs.findIndex((t) => keyOf(t.ref) === currentKey);
    const next = (tabs[i + 1] ?? tabs[i - 1])!.ref;
    close([currentKey]);
    void navigate({ to: "/s/$node/$session", params: { node: next.nodeId, session: sessionIdOf(next.sessionName) } });
  };

  return (
    <nav
      aria-label={tr("Recent and related sessions")}
      className="glass-surface hairline-b flex h-12 shrink-0 items-center border-divider border-b md:hidden"
    >
      <TabStrip activeKey={currentKey}>
        {tabs.map(({ ref, session: s }) => {
          const k = keyOf(ref);
          const active = k === currentKey;
          const relation = k === familyKeys[0] && session.parent?.session ? tr("Parent") : !active && familyKeys.includes(k) ? tr("Child") : undefined;
          const busy = s.state === SessionState.RUNNING;
          return (
            <div
              key={k}
              data-active={active || undefined}
              className={cn(
                "inline-flex h-9 shrink-0 items-center rounded-full border text-xs transition-colors",
                active
                  ? "border-primary/25 bg-card ps-3 pe-0.5 font-medium text-foreground shadow-2xs"
                  : "border-transparent bg-accent/60 px-3 text-muted-foreground",
              )}
            >
              <Link
                to="/s/$node/$session"
                params={{ node: ref.nodeId, session: sessionIdOf(ref.sessionName) }}
                className="inline-flex h-full max-w-40 items-center gap-1.5"
              >
                <AgentIcon agent={s.agent} className="size-3.5 shrink-0" />
                {relation && <span className="shrink-0 text-[10px] text-muted-foreground">{relation}</span>}
                <span className="truncate">{s.title}</span>
                {(busy || s.attention) && (
                  <span className={cn("size-1.5 shrink-0 rounded-full", s.attention ? "bg-warning" : "bg-clay status-pulse")} />
                )}
              </Link>
              {/* Only the current tab closes, set apart from its title: a tap on another tab always goes to it. */}
              {active && (
                <button
                  type="button"
                  aria-label={tr("Close tab {0}", s.title)}
                  onClick={closeCurrent}
                  className="ms-1.5 flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full border-divider border-s text-muted-foreground hover:bg-accent hover:text-foreground"
                >
                  <XIcon className="size-3.5" />
                </button>
              )}
            </div>
          );
        })}
      </TabStrip>
      {tabs.length >= 3 && (
        <button
          type="button"
          onClick={() => close(tabs.map((t) => keyOf(t.ref)).filter((k) => k !== currentKey))}
          className="h-9 shrink-0 cursor-pointer px-3 text-muted-foreground text-xs hover:text-foreground"
        >{tr("Clear others")}</button>
      )}
    </nav>
  );
}

// The strip comes again with each session shown; where it was scrolled to outlives it.
let stripScroll = 0;

/** The tabs scrolling sideways, back where they were and with the active one in sight. */
function TabStrip({ activeKey, children }: { activeKey: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const strip = ref.current!;
    strip.scrollLeft = stripScroll;
    // An archived session shows without a tab of its own.
    const tab = strip.querySelector("[data-active]")?.getBoundingClientRect();
    if (tab) {
      const box = strip.getBoundingClientRect();
      strip.scrollLeft += Math.max(0, tab.right - box.right) + Math.min(0, tab.left - box.left);
    }
    stripScroll = strip.scrollLeft;
  }, [activeKey]);
  return (
    <div
      ref={ref}
      onScroll={(e) => (stripScroll = e.currentTarget.scrollLeft)}
      className="flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto px-2.5 [scrollbar-width:none]"
    >
      {children}
    </div>
  );
}
