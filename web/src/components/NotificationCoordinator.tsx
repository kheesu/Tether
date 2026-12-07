// Delivery follows t3code (MIT License, see web/LICENSE-t3code):
// apps/web/src/components/ThreadNotificationCoordinator.tsx.

import { useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

import { SessionState, type Session } from "@trizano/proto/node/v1/session";

import {
  desktopNotificationPermission,
  desktopNotify,
  desktopRequestNotificationPermission,
  desktopSetBadge,
  isDesktop,
} from "~/lib/desktop";
import {
  countWaitingSessions,
  deliveryOf,
  noticeBody,
  noticeOf,
  noticeText,
  playSound,
  takeInterrupted,
  unlockSound,
  webNotificationPermission,
  type NoticeKind,
} from "~/lib/notifications";
import { readText, writeText } from "~/lib/safeStorage";
import { getSetting, onSettingsChange } from "~/lib/settings";
import { sessionIdOf, timelineKey, timelineShown, useAppStore } from "~/state/store";
import { toast, type ToastTone } from "~/state/toast";
import { tr } from "~/lib/i18n";

const TONE: Record<NoticeKind, ToastTone> = { input: "warning", completed: "success", failed: "error" };
const TITLE = "Trizano";
const WEB_PERMISSION_PROMPT_KEY = "trizano:notify-permission-prompted";

/**
 * Tells the person when a session on any machine finishes, fails or waits
 * for them: a system notification, a sound or a toast, as the settings say
 * and as the window is shown. Counts the waiting sessions in the page title.
 */
export function NotificationCoordinator() {
  const navigate = useNavigate();
  const params = useParams({ strict: false });
  const viewing = params.node && params.session ? timelineKey(params.node, `sessions/${params.session}`) : undefined;
  const latest = useRef({ navigate, viewing });
  const shown = useRef(new Map<string, Notification>());
  const desktopPerm = useRef<NotificationPermission>("granted");

  useEffect(() => {
    latest.current = { navigate, viewing };
    if (!viewing) return;
    shown.current.get(viewing)?.close();
    shown.current.delete(viewing);
  });

  // Sync native desktop notification permission and request once when enabled;
  // on Web, offer a one-time non-intrusive toast to grant browser notification permission.
  useEffect(() => {
    const mode = getSetting("notifications");
    const wantsSystem = mode === "system" || mode === "both";
    if (isDesktop()) {
      unlockSound();
      const syncDesktopPermission = () => {
        const currentMode = getSetting("notifications");
        const wants = currentMode === "system" || currentMode === "both";
        void desktopNotificationPermission()
          .then(async (perm) => {
            desktopPerm.current = perm;
            if (wants && perm === "default") {
              desktopPerm.current = await desktopRequestNotificationPermission();
            }
          })
          .catch(() => {});
      };
      syncDesktopPermission();
      return onSettingsChange(syncDesktopPermission);
    }
    if (!wantsSystem || webNotificationPermission() !== "default") return;
    if (readText(WEB_PERMISSION_PROMPT_KEY, "session")) return;
    writeText(WEB_PERMISSION_PROMPT_KEY, "1", "session");
    toast(tr("Turn on browser notifications"), tr("Get approval requests and finished-conversation alerts while in the background."), {
      tone: "info",
      duration: 10_000,
      actions: [
        {
          label: tr("Turn on notifications"),
          run: () => {
            void Notification.requestPermission().then((perm) => {
              if (perm === "granted") toast(tr("System notifications are on"), undefined, { tone: "success" });
              else if (perm === "denied") toast(tr("The browser denied notification permission"), tr("You can turn it back on in the site permissions in the address bar."), { tone: "warning" });
            });
          },
        },
      ],
    });
  }, []);

  // Dismiss any visible browser notification for the active session once the window regains focus.
  useEffect(() => {
    const onFocus = () => {
      const key = latest.current.viewing;
      if (!key) return;
      shown.current.get(key)?.close();
      shown.current.delete(key);
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, []);

  useEffect(() => {
    const present = (nodeId: string, session: Session, kind: NoticeKind) => {
      const { nodes, timelines } = useAppStore.getState();
      const data = nodes[nodeId]!;
      const key = timelineKey(nodeId, session.name);
      const items = timelines[key]?.items;
      const location = `${data.node.title} / ${data.workspaces[session.workspace]?.title ?? session.workspace}`;
      const title = noticeText(kind, session, items);
      const body = noticeBody(kind, session, items, location);
      const open = () =>
        void latest.current.navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(session.name) } });
      const desktop = isDesktop();
      const to = deliveryOf(kind, {
        visible: document.visibilityState === "visible",
        focused: document.hasFocus(),
        // Any view showing it counts: the routed one, the split's other side or a side chat.
        onScreen: latest.current.viewing === key || timelineShown(key),
        mode: getSetting("notifications"),
        inApp: getSetting("inAppNotifications"),
        permission: desktop ? desktopPerm.current : webNotificationPermission(),
      });
      if (to.sound) playSound(kind);
      if (to.toast) toast(title, body, { tone: TONE[kind], actions: [{ label: tr("Open"), run: open }] });
      if (to.system) {
        if (desktop) {
          void desktopNotify(title, body, key).catch((err) => {
            console.warn("desktop notification failed:", err);
          });
        } else {
          shown.current.get(key)?.close();
          try {
            const n = new Notification(title, { body, tag: key, icon: "/favicon.svg" });
            n.onclick = () => {
              window.focus();
              open();
              n.close();
            };
            shown.current.set(key, n);
          } catch (err) {
            console.warn("browser notification failed:", err);
          }
        }
      }
    };

    // Only changes the live stream brings count: loading everything again tells nothing new.
    return useAppStore.subscribe((state, prev) => {
      if (state.stream !== "live" || prev.stream !== "live") return;
      for (const [nodeId, data] of Object.entries(state.nodes)) {
        const before = prev.nodes[nodeId];
        if (!before || before.sessions === data.sessions) continue;
        for (const session of Object.values(data.sessions)) {
          const old = before.sessions[session.name];
          if (old === session) continue;
          const key = timelineKey(nodeId, session.name);
          if (old?.attention && !session.attention) {
            shown.current.get(key)?.close();
            shown.current.delete(key);
          }
          const kind = noticeOf(old, session);
          const stopped =
            old?.state === SessionState.RUNNING && session.state !== SessionState.RUNNING && takeInterrupted(key);
          if (kind && !(stopped && kind === "completed")) present(nodeId, session, kind);
        }
      }
    });
  }, []);

  useEffect(() => {
    const stop = () => {
      window.removeEventListener("pointerdown", unlock);
      window.removeEventListener("keydown", unlock);
    };
    const unlock = () => {
      unlockSound();
      stop();
    };
    window.addEventListener("pointerdown", unlock);
    window.addEventListener("keydown", unlock);
    return stop;
  }, []);

  const waiting = useAppStore((s) => countWaitingSessions(s.nodes));
  const running = useAppStore((s) =>
    Object.values(s.nodes).reduce(
      (n, d) => n + Object.values(d.sessions).filter((x) => x.state === SessionState.RUNNING && !x.archiveTime).length,
      0,
    ),
  );
  useEffect(() => {
    document.title = waiting > 0 ? `(${waiting}) ${TITLE}` : TITLE;
    if (isDesktop()) {
      void desktopSetBadge(waiting, running).catch(() => {});
    }
  }, [waiting, running]);

  // Signing out takes along what the device was told: its notifications, the count in the title and on the Dock.
  useEffect(
    () => () => {
      for (const n of shown.current.values()) n.close();
      shown.current.clear();
      document.title = TITLE;
      if (isDesktop()) void desktopSetBadge(0, 0).catch(() => {});
    },
    [],
  );

  return null;
}
