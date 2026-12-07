// Desktop bridge over the local per-launch secret-protected
// `/_desktop/*` control API hosted on the same loopback server as the bundled
// Web UI. Zero extra npm dependencies and zero remote-URL ACL fragility.

import type { MouseEvent } from "react";
import { tr } from "~/lib/i18n";

export type DesktopPlatform = "macos" | "windows" | "linux";
export type DesktopMode = "unset" | "standalone" | "remote";

export interface DesktopInfo {
  platform: DesktopPlatform;
  version: string;
  hostname?: string;
  deviceTitle?: string;
  secret?: string;
  customTitleBar?: boolean;
}

export interface DesktopHub {
  id: string;
  title: string;
  url: string;
  currentOrigin: string;
  currentTitle: string;
  deviceName?: string;
  hasToken: boolean;
}

export interface StandaloneStatus {
  running: boolean;
  port: number;
  listenAll: boolean;
  url: string;
  webUrl: string;
  dataDir: string;
  bundledAvailable: boolean;
  deviceName?: string;
  hasToken: boolean;
  lastError?: string;
}

export interface DesktopState {
  mode: DesktopMode;
  activeId: string;
  hubs: DesktopHub[];
  standalone: StandaloneStatus;
  devicePublicKeyB64: string;
  hostname: string;
  deviceTitle: string;
}

declare global {
  interface Window {
    __TRIZANO_DESKTOP_INFO__?: DesktopInfo;
  }
}

export function isDesktop(): boolean {
  return typeof window !== "undefined" && window.__TRIZANO_DESKTOP_INFO__ !== undefined;
}

export function desktopPlatform(): DesktopPlatform | null {
  return typeof window !== "undefined" ? (window.__TRIZANO_DESKTOP_INFO__?.platform ?? null) : null;
}

export function hasCustomTitleBar(): boolean {
  const info = typeof window !== "undefined" ? window.__TRIZANO_DESKTOP_INFO__ : undefined;
  return Boolean(info && (info.customTitleBar || info.platform === "macos"));
}

export function supportsWindowButtonsTheme(): boolean {
  return typeof window !== "undefined" && Boolean(window.__TRIZANO_DESKTOP_INFO__?.customTitleBar);
}

export function desktopVersion(): string | null {
  return typeof window !== "undefined" ? (window.__TRIZANO_DESKTOP_INFO__?.version ?? null) : null;
}

export function desktopDeviceTitle(): string {
  const info = typeof window !== "undefined" ? window.__TRIZANO_DESKTOP_INFO__ : undefined;
  if (info?.deviceTitle) return info.deviceTitle;
  if (info?.hostname) return tr("{0} · desktop", info.hostname);
  return tr("This desktop device");
}

function secretHeader(): Record<string, string> {
  const secret = typeof window !== "undefined" ? window.__TRIZANO_DESKTOP_INFO__?.secret : undefined;
  return secret ? { "X-Trizano-Desktop-Secret": secret } : {};
}

async function desktopRequest<T>(path: string, init?: { method?: "GET" | "POST"; body?: unknown }): Promise<T> {
  if (!isDesktop()) throw new Error(tr("Not running in the desktop client"));
  const method = init?.method ?? (init?.body !== undefined ? "POST" : "GET");
  const res = await fetch(path, {
    method,
    headers: {
      ...secretHeader(),
      ...(init?.body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    body: init?.body !== undefined ? JSON.stringify(init.body) : undefined,
  });
  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }
  if (!res.ok) {
    const msg =
      parsed && typeof parsed === "object" && "error" in parsed && typeof (parsed as { error?: unknown }).error === "string"
        ? (parsed as { error: string }).error
        : text.trim() || tr("Desktop request failed ({0})", res.status);
    throw new Error(msg);
  }
  return parsed as T;
}

/** Standard base64url without padding (matches Go base64.RawURLEncoding). */
export function bytesToBase64Url(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]!);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function bytesToBase64(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]!);
  return btoa(bin);
}

export function base64ToBytes(b64: string): Uint8Array {
  const normalized = b64.replace(/-/g, "+").replace(/_/g, "/");
  const pad = normalized.length % 4 === 0 ? "" : "=".repeat(4 - (normalized.length % 4));
  const bin = atob(normalized + pad);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/**
 * Whether text is a hub address the desktop can save: an http(s) URL with a
 * host, the scheme optional as the desktop store reads it. A bare "https://"
 * is not one.
 */
export function isHubUrl(text: string): boolean {
  const t = text.trim();
  // new URL, not URL.parse: the macOS WebView before Safari 18 lacks the latter.
  let url: URL;
  try {
    url = new URL(t.includes("://") ? t : `http://${t}`);
  } catch {
    return false;
  }
  return (url.protocol === "http:" || url.protocol === "https:") && url.hostname !== "";
}

export function getDesktopState(): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/state");
}

export function setDesktopMode(mode: DesktopMode): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/mode", { body: { mode } });
}

export function startDesktopStandalone(opts: { port?: number; listenAll?: boolean } = {}): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/standalone/start", {
    body: {
      port: opts.port ?? null,
      listenAll: opts.listenAll ?? null,
    },
  });
}

export function stopDesktopStandalone(): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/standalone/stop", { method: "POST" });
}

export async function autoApproveStandalonePairing(code: string): Promise<void> {
  await desktopRequest("/_desktop/standalone/auto-approve", { body: { code } });
}

export function saveDesktopHub(hub: { id?: string; title: string; url: string }): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/save", {
    body: {
      id: hub.id ?? null,
      title: hub.title,
      url: hub.url,
    },
  });
}

export function selectDesktopHub(id: string): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/select", { body: { id } });
}

export function removeDesktopHub(id: string): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/remove", { body: { id } });
}

export function setDesktopHubAuth(hubId: string, token: string, deviceName?: string): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/auth", {
    body: {
      hubId,
      token,
      deviceName: deviceName ?? null,
    },
  });
}

/**
 * Pins the identity key of the entry the hub's pairing goes to: the desktop
 * checks that entry's Hello and from then on sends the ticket only where
 * that key answers (decentralization-spec S11.2).
 */
export function pinDesktopHub(hubId: string): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/pin", { body: { hubId } });
}

export function clearDesktopHubToken(hubId?: string): Promise<DesktopState> {
  return desktopRequest<DesktopState>("/_desktop/hubs/clear-token", {
    body: {
      hubId: hubId ?? null,
    },
  });
}

export async function desktopPublicKeyBytes(): Promise<Uint8Array> {
  const res = await desktopRequest<{ publicKeyB64: string }>("/_desktop/device-key/public");
  return base64ToBytes(res.publicKeyB64);
}

export async function desktopSignBytes(message: Uint8Array): Promise<Uint8Array> {
  const res = await desktopRequest<{ signatureB64: string }>("/_desktop/device-key/sign", {
    body: { messageB64: bytesToBase64(message) },
  });
  return base64ToBytes(res.signatureB64);
}

export interface DesktopForward {
  node: string;
  port: number;
}

export async function desktopOpenExternal(url: string): Promise<void> {
  await desktopRequest("/_desktop/open-external", { body: { url } });
}

export function desktopStartForward(node: string, port: number): Promise<DesktopForward> {
  return desktopRequest<DesktopForward>("/_desktop/forwards/start", { body: { node, port } });
}

export async function desktopStopForward(port: number): Promise<void> {
  await desktopRequest("/_desktop/forwards/stop", { body: { port } });
}

export async function desktopListForwards(): Promise<DesktopForward[]> {
  const res = await desktopRequest<{ forwards: DesktopForward[] }>("/_desktop/forwards");
  return res.forwards;
}

export async function desktopSetBadge(waiting: number, running: number): Promise<void> {
  await desktopRequest("/_desktop/badge", { body: { waiting, running } });
}

export async function desktopNotify(title: string, body: string, tag?: string): Promise<void> {
  await desktopRequest("/_desktop/notify", { body: { title, body, tag: tag ?? null } });
}

export async function desktopNotificationPermission(): Promise<NotificationPermission> {
  const res = await desktopRequest<{ permission: NotificationPermission }>("/_desktop/notify/permission");
  return res.permission;
}

export async function desktopRequestNotificationPermission(): Promise<NotificationPermission> {
  const res = await desktopRequest<{ permission: NotificationPermission }>("/_desktop/notify/request-permission", {
    method: "POST",
  });
  return res.permission;
}

export async function desktopFocusWindow(): Promise<void> {
  await desktopRequest("/_desktop/focus", { method: "POST" });
}

export async function desktopSetWindowTheme(theme: "light" | "dark" | "system"): Promise<void> {
  await desktopRequest("/_desktop/window-theme", { body: { theme } });
}

export type DesktopUpdateStatus = "idle" | "available" | "ready" | "unsupported";

export interface DesktopUpdateState {
  currentVersion: string;
  availableVersion?: string;
  status: DesktopUpdateStatus;
  automaticChecks: boolean;
  automaticDownloads: boolean;
  lastCheck?: string;
  pendingRestart?: boolean;
  runningTasks?: number;
}

export type DesktopRelaunchAction = "now" | "wait" | "cancel";

export function getDesktopUpdate(): Promise<DesktopUpdateState> {
  return desktopRequest<DesktopUpdateState>("/_desktop/update");
}

export function checkDesktopUpdate(): Promise<DesktopUpdateState> {
  return desktopRequest<DesktopUpdateState>("/_desktop/update/check", { method: "POST" });
}

export function setDesktopUpdateSettings(opts: {
  automaticChecks?: boolean;
  automaticDownloads?: boolean;
}): Promise<DesktopUpdateState> {
  return desktopRequest<DesktopUpdateState>("/_desktop/update/settings", { body: opts });
}

export function relaunchDesktopUpdate(action: DesktopRelaunchAction = "now"): Promise<DesktopUpdateState> {
  return desktopRequest<DesktopUpdateState>("/_desktop/update/relaunch", { body: { action } });
}

export function onDesktopDragMouseDown(e: MouseEvent<HTMLElement>) {
  if (!isDesktop() || e.button !== 0 || e.detail >= 2) return;
  const target = e.target as HTMLElement | null;
  if (target?.closest("button, a, input, textarea, select, [role='button'], [role='menuitem']")) return;
  void desktopRequest("/_desktop/drag", { method: "POST" }).catch(() => {});
}
