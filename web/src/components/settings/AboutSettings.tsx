import { useEffect, useState } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";

import { pendingUpdate } from "~/components/NodeUpdate";
import {
  AlertDialog,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Switch } from "~/components/ui/switch";
import {
  checkDesktopUpdate,
  desktopPlatform,
  desktopVersion,
  getDesktopState,
  getDesktopUpdate,
  isDesktop,
  relaunchDesktopUpdate,
  setDesktopUpdateSettings,
  type DesktopPlatform,
  type DesktopRelaunchAction,
  type DesktopUpdateState,
} from "~/lib/desktop";
import { formatRelativeTime } from "~/lib/format";
import { useAppStore } from "~/state/store";
import { attempt } from "~/state/toast";

import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr, trx } from "~/lib/i18n";

const PLATFORM_LABELS: Record<DesktopPlatform, string> = {
  macos: "macOS",
  windows: "Windows",
  linux: "Linux",
};

/** Which node program each machine runs, and the update the hub still owes it. */
export function AboutSettings() {
  const nodes = useAppStore((s) => s.nodes);
  const order = useAppStore((s) => s.nodeOrder);
  const desktop = isDesktop();
  return (
    <>
      {desktop && <DesktopAppSection />}
      <SettingsSection id="about" title={tr("Version")}>
        {order.map((id) => {
          const { node } = nodes[id]!;
          const info = node.state === NodeState.ONLINE ? node.info! : undefined;
          const update = pendingUpdate(node);
          const baseDesc = info ? tr("Node {0} · build {1}", info.version, info.build) : tr("Offline");
          return (
            <SettingsRow
              key={id}
              id={`about-${id}`}
              title={
                <>
                  {node.title}
                  {update && <Badge variant="warning">{tr("Update pending")}</Badge>}
                </>
              }
              description={
                update ? (
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span>{baseDesc}</span>
                    <span className="text-warning-foreground">{update}</span>
                  </span>
                ) : (
                  baseDesc
                )
              }
            />
          );
        })}
      </SettingsSection>
      <p className="px-3 text-muted-foreground text-xs sm:px-4">{tr("Parts of the web interface come from t3code (MIT license).")}</p>
    </>
  );
}

function DesktopAppSection() {
  const nodes = useAppStore((s) => s.nodes);
  const order = useAppStore((s) => s.nodeOrder);
  const desktopState = useAppStore((s) => s.desktopState);
  const [update, setUpdate] = useState<DesktopUpdateState | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirmTasks, setConfirmTasks] = useState<number | null>(null);

  useEffect(() => {
    let active = true;
    const refresh = () => {
      void getDesktopUpdate()
        .then((next) => {
          if (!active) return;
          setUpdate(next);
          setLoadError(null);
        })
        .catch((err) => {
          if (!active) return;
          setLoadError(err instanceof Error ? err.message : String(err));
        });
    };
    refresh();
    if (!desktopState) {
      void getDesktopState()
        .then((st) => {
          if (active) useAppStore.setState({ desktopState: st });
        })
        .catch(() => {});
    }
    const timer = window.setInterval(refresh, 3000);
    window.addEventListener("focus", refresh);
    return () => {
      active = false;
      window.clearInterval(timer);
      window.removeEventListener("focus", refresh);
    };
  }, [desktopState]);

  const platform = desktopPlatform();
  const appVer = update?.currentVersion || desktopVersion() || "";
  const entryNode = order
    .map((id) => nodes[id]!.node)
    .find((n) => n.entryHost && n.state === NodeState.ONLINE);
  const isStandalone = desktopState?.mode === "standalone";
  const activeHub = desktopState?.hubs.find((h) => h.id === desktopState.activeId);
  const hubVersion = isStandalone ? (entryNode?.info?.version ?? appVer) : entryNode?.info?.version;

  let versionDesc = tr("Desktop {0}", appVer);
  if (isStandalone) {
    const hostSuffix = entryNode ? ` · ${entryNode.title}` : "";
    versionDesc += tr(" · connected to hub {0} (standalone{1})", hubVersion, hostSuffix);
  } else if (hubVersion) {
    const hubSuffix = activeHub?.title ? tr(" ({0})", activeHub.title) : "";
    versionDesc += tr(" · connected to hub {0}{1}", hubVersion, hubSuffix);
  } else if (activeHub?.title) {
    versionDesc += tr(" · connected to hub ({0})", activeHub.title);
  }

  const handleCheck = async () => {
    setBusy(true);
    try {
      await attempt(tr("Couldn't check for updates"), async () => {
        setUpdate(await checkDesktopUpdate());
        setLoadError(null);
      });
    } finally {
      setBusy(false);
    }
  };

  const handleSetting = async (patch: { automaticChecks?: boolean; automaticDownloads?: boolean }) => {
    setBusy(true);
    try {
      await attempt(tr("Couldn't save update settings"), async () => {
        setUpdate(await setDesktopUpdateSettings(patch));
      });
    } finally {
      setBusy(false);
    }
  };

  const handleRelaunch = async (action: DesktopRelaunchAction) => {
    setConfirmTasks(null);
    setBusy(true);
    try {
      await attempt(tr("Couldn't restart to update"), async () => {
        setUpdate(await relaunchDesktopUpdate(action));
      });
    } finally {
      setBusy(false);
    }
  };

  const onClickRelaunch = async () => {
    setBusy(true);
    try {
      const fresh = await getDesktopUpdate();
      setUpdate(fresh);
      if (isStandalone && (fresh.runningTasks ?? 0) > 0) {
        setConfirmTasks(fresh.runningTasks!);
        return;
      }
      await attempt(tr("Couldn't restart to update"), async () => {
        setUpdate(await relaunchDesktopUpdate("now"));
      });
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const unsupported = update?.status === "unsupported";
  const statusRow = renderUpdateStatus(update, loadError, appVer, busy, {
    onCheck: handleCheck,
    onRelaunchClick: onClickRelaunch,
    onRelaunchAction: handleRelaunch,
  });

  return (
    <>
      <SettingsSection id="about-desktop" title={tr("Desktop app")}>
        <SettingsRow
          id="about-desktop-version"
          title={
            <>
              <span>{tr("Trizano desktop")}</span>
              {platform && <Badge variant="secondary">{PLATFORM_LABELS[platform]}</Badge>}
            </>
          }
          description={versionDesc}
        />
        <SettingsRow
          id="about-desktop-update"
          title={statusRow.title}
          description={statusRow.description}
          control={statusRow.control}
        />
        <SettingsRow
          id="about-desktop-auto-check"
          title={tr("Check for updates automatically")}
          description={tr("Quietly checks for new versions every 24 hours in the background without interrupting sessions")}
          control={
            <Switch
              checked={update?.automaticChecks ?? false}
              disabled={!update || unsupported || busy}
              onCheckedChange={(checked) => void handleSetting({ automaticChecks: checked })}
            />
          }
        />
        <SettingsRow
          id="about-desktop-auto-download"
          title={tr("Download and install updates automatically")}
          description={tr("Downloads and verifies new versions in the background; they take effect the next time Trizano starts")}
          control={
            <Switch
              checked={update?.automaticDownloads ?? false}
              disabled={!update || unsupported || busy}
              onCheckedChange={(checked) => void handleSetting({ automaticDownloads: checked })}
            />
          }
        />
      </SettingsSection>

      <AlertDialog open={confirmTasks !== null} onOpenChange={(open) => !open && setConfirmTasks(null)}>
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{tr("Restart to finish updating")}</AlertDialogTitle>
            <AlertDialogDescription>{trx("{0} tasks are still running on this machine. They continue in the background and the interface reconnects briefly", confirmTasks)}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <Button variant="outline" onClick={() => setConfirmTasks(null)}>{tr("Cancel")}</Button>
            <Button variant="outline" onClick={() => void handleRelaunch("wait")}>{tr("Restart when tasks finish")}</Button>
            <Button onClick={() => void handleRelaunch("now")}>{tr("Restart anyway")}</Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </>
  );
}

function renderUpdateStatus(
  update: DesktopUpdateState | null,
  loadError: string | null,
  appVer: string,
  busy: boolean,
  actions: {
    onCheck: () => void;
    onRelaunchClick: () => void;
    onRelaunchAction: (action: DesktopRelaunchAction) => void;
  },
) {
  if (loadError) {
    return {
      title: (
        <>
          <span>{tr("Software update")}</span>
          <Badge variant="error">{tr("Couldn't read")}</Badge>
        </>
      ),
      description: (
        <div className="mt-1 rounded-md bg-destructive/8 px-2 py-1 font-mono text-[11px] text-destructive-foreground break-all dark:bg-destructive/16">
          {loadError}
        </div>
      ),
      control: (
        <Button size="sm" variant="outline" onClick={actions.onCheck} disabled={busy}>{tr("Retry")}</Button>
      ),
    };
  }

  if (!update) {
    return {
      title: <span>{tr("Software update")}</span>,
      description: tr("Reading update status…"),
      control: (
        <Button size="sm" variant="outline" disabled>{tr("Check for updates")}</Button>
      ),
    };
  }

  const avail = update.availableVersion ?? "";
  switch (update.status) {
    case "unsupported":
      return {
        title: (
          <>
            <span>{tr("Software update")}</span>
            <Badge variant="secondary">{tr("Updated by the system package manager")}</Badge>
          </>
        ),
        description: tr("This install location doesn't support in-app updates. Update through the system package manager or an installer."),
        control: (
          <Button size="sm" variant="outline" disabled>{tr("Check for updates")}</Button>
        ),
      };

    case "available":
      return {
        title: (
          <>
            <span>{tr("Software update")}</span>
            <Badge variant="info">{trx("{0} available", avail)}</Badge>
          </>
        ),
        description: tr("Current {0} → new {1}; click to open the release notes and install", appVer, avail),
        control: (
          <Button size="sm" onClick={actions.onCheck} disabled={busy}>{tr("Install update")}</Button>
        ),
      };

    case "ready":
      if (update.pendingRestart) {
        return {
          title: (
            <>
              <span>{tr("Software update")}</span>
              <Badge variant="warning">{tr("Waiting for tasks to finish")}</Badge>
            </>
          ),
          description: tr("{0} tasks are still running on this machine; it restarts to update to {1} when they all finish", update.runningTasks ?? 0, avail),
          control: (
            <>
              <Button size="sm" variant="outline" onClick={() => actions.onRelaunchAction("cancel")} disabled={busy}>{tr("Stop waiting")}</Button>
              <Button size="sm" onClick={() => actions.onRelaunchAction("now")} disabled={busy}>{tr("Restart anyway")}</Button>
            </>
          ),
        };
      }
      return {
        title: (
          <>
            <span>{tr("Software update")}</span>
            <Badge variant="success">{tr("Restart pending")}</Badge>
          </>
        ),
        description: tr("Trizano {0} is downloaded and verified; it takes effect after a restart", avail),
        control: (
          <Button size="sm" onClick={actions.onRelaunchClick} disabled={busy}>{tr("Restart now")}</Button>
        ),
      };

    case "idle":
      return {
        title: (
          <>
            <span>{tr("Software update")}</span>
            <Badge variant="success">{tr("Up to date")}</Badge>
          </>
        ),
        description: update.lastCheck
          ? tr("{0} is the latest version · last checked: {1}", appVer, formatRelativeTime(new Date(update.lastCheck)))
          : tr("{0} is the latest version", appVer),
        control: (
          <Button size="sm" variant="outline" onClick={actions.onCheck} disabled={busy}>{tr("Check for updates")}</Button>
        ),
      };
  }
}
