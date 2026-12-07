import { desktopStartForward, isDesktop } from "~/lib/desktop";
import { nodeApi } from "~/rpc/client";
import { forwardTabsStore } from "~/state/forwardTabs";
import { panes } from "~/state/panes";
import { attempt } from "~/state/toast";

import { parseLoopbackPort } from "./url";
import { tr } from "~/lib/i18n";

/**
 * Opens a URL in the browser pane. On desktop, http loopback URLs start a local
 * same-port forward and open a client-local forwarded tab; external URLs and
 * pure-Web clients use the node's streaming BrowserService.
 */
export async function openBrowserUrl(
  scope: string,
  nodeId: string,
  workspaceName: string,
  rawUrl: string,
  opts?: { title?: string; width?: number; height?: number; navigateExisting?: boolean },
): Promise<string | null> {
  if (isDesktop()) {
    const loopback = parseLoopbackPort(rawUrl);
    if (loopback) {
      const started = await attempt(tr("Couldn't start port forwarding"), () => desktopStartForward(nodeId, loopback.port));
      if (!started) return null;
      const id = forwardTabsStore.open(nodeId, loopback.port, loopback.url, {
        title: opts?.title,
        navigate: opts?.navigateExisting,
      });
      panes.openBrowserTab(scope, nodeId, id);
      return id;
    }
  }
  const res = await attempt(tr("Couldn't open the browser tab"), () =>
    nodeApi(nodeId).browser.createTab({
      workspace: workspaceName,
      url: rawUrl,
      width: opts?.width,
      height: opts?.height,
    }),
  );
  if (res?.tab) {
    panes.openBrowserTab(scope, nodeId, res.tab.name);
    return res.tab.name;
  }
  return null;
}
