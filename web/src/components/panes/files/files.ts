// What the files pane shows of a workspace: directory listings, which
// folders are open in the tree, the row the keyboard is on, and a counter
// that refreshes the tree and the preview. Listings live here for the page's
// lifetime, so reopening the pane draws at once and then catches up.

import { Code, ConnectError } from "@connectrpc/connect";
import { create } from "zustand";

import type { FileInfo, ReadExternalFileResponse } from "@trizano/proto/node/v1/file";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { isExternalPath, slashPath } from "~/lib/paths";
import { uploadWorkspaceFile } from "~/lib/uploads";
import { nodeApi } from "~/rpc/client";
import { toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

export interface Listing {
  entries: FileInfo[];
  truncated: boolean;
  /** The refresh it was loaded at. */
  version: number;
}

interface FilesView {
  /** By listingKey. */
  listings: Record<string, Listing>;
  /** By wsKey: open directories. */
  expanded: Record<string, string[]>;
  /** By wsKey: the tree row the keyboard is on. */
  cursor: Record<string, string>;
  /** By wsKey: bumped by every refresh. */
  version: Record<string, number>;
}

export const useFilesView = create<FilesView>(() => ({ listings: {}, expanded: {}, cursor: {}, version: {} }));

const NONE: string[] = [];

export function listingKey(wsKey: string, dir: string): string {
  return `${wsKey}:${dir}`;
}

export function useExpanded(wsKey: string): string[] {
  return useFilesView((s) => s.expanded[wsKey] ?? NONE);
}

export function useVersion(wsKey: string): number {
  return useFilesView((s) => s.version[wsKey] ?? 0);
}

export function baseName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

/** Returns the next file awaiting review after currentPath in list order, or undefined when none other exists. */
export function nextReviewFile(paths: readonly string[], currentPath: string): string | undefined {
  if (paths.length === 0) return undefined;
  const idx = paths.indexOf(currentPath);
  if (idx === -1) return paths[0];
  if (paths.length === 1) return undefined;
  return paths[(idx + 1) % paths.length];
}

/** "" for a top-level entry. */
export function dirName(path: string): string {
  return path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

/** The directories holding path, outermost first: "a/b/c" → ["a", "a/b"]. */
export function ancestors(path: string): string[] {
  const parts = path.split("/").slice(0, -1);
  return parts.map((_, i) => parts.slice(0, i + 1).join("/"));
}

export function absolutePath(workspace: Workspace, path: string): string {
  return path === "" ? workspace.path : `${workspace.path}/${path}`;
}

/** path relative to the workspace, as an agent may give it either way; null when it lies outside. */
export function relativePath(workspace: Workspace, path: string): string | null {
  return relativeTo(workspace.path, path);
}

/** path relative to the directory root, as an agent may give it either way; null when it lies outside, "../" climbing out too. */
export function relativeTo(root: string, path: string): string | null {
  path = slashPath(path);
  if (!isExternalPath(path)) return within(path);
  if (path === root) return "";
  return path.startsWith(`${root}/`) ? within(path.slice(root.length + 1)) : null;
}

/** A relative path with its "." and ".." taken out; null when a ".." climbs above where it starts. */
function within(rel: string): string | null {
  const parts: string[] = [];
  for (const part of rel.split("/")) {
    if (part === "..") {
      if (parts.pop() === undefined) return null;
    } else if (part !== "." && part !== "") parts.push(part);
  }
  return parts.join("/");
}

/** Where a path an agent gave opens: in the workspace's tree, or read-only as a file outside it. */
export type FileTarget = { kind: "workspace"; path: string } | { kind: "external"; path: string };

/**
 * Resolves a path an agent gave. A session in a worktree works there: its
 * relative paths are the worktree's, and the worktree's files, outside the
 * workspace's directory, open read-only. Anything else outside the
 * workspace opens read-only too, where the node allows it.
 */
export function fileTarget(workspace: Workspace, worktreePath: string, path: string): FileTarget {
  path = slashPath(path);
  if (worktreePath) {
    const inTree = relativeTo(worktreePath, path);
    if (inTree !== null) return { kind: "external", path: inTree === "" ? worktreePath : `${worktreePath}/${inTree}` };
  }
  const rel = relativePath(workspace, path);
  if (rel !== null) return { kind: "workspace", path: rel };
  // A relative path climbing out of the directory it is relative to.
  return { kind: "external", path: isExternalPath(path) ? path : joinPath(worktreePath || workspace.path, path) };
}

const prefetched = new Map<string, ReadExternalFileResponse>();

/** Keeps a file read before its tab opened, for the preview to show instead of reading it again. */
export function holdExternal(nodeId: string, path: string, file: ReadExternalFileResponse) {
  prefetched.set(`${nodeId}:${path}`, file);
}

/** The file held for the tab, once. */
export function takeExternal(nodeId: string, path: string): ReadExternalFileResponse | undefined {
  const key = `${nodeId}:${path}`;
  const file = prefetched.get(key);
  prefetched.delete(key);
  return file;
}

/** The node gives matches as byte offsets into the UTF-8 path; these are its characters' indexes. */
export function charPositions(path: string, bytes: number[]): number[] {
  const wanted = new Set(bytes);
  const encoder = new TextEncoder();
  const out: number[] = [];
  let offset = 0;
  [...path].forEach((char, i) => {
    if (wanted.has(offset)) out.push(i);
    offset += encoder.encode(char).length;
  });
  return out;
}

/** rel, relative to the directory dir ("" for the root), as a path: "docs" + "../a.png" → "a.png". */
export function joinPath(dir: string, rel: string): string {
  const parts = dir.split("/").filter(Boolean);
  for (const part of rel.split("/")) {
    if (part === "..") parts.pop();
    else if (part !== "." && part !== "") parts.push(part);
  }
  return `${dir.startsWith("/") ? "/" : ""}${parts.join("/")}`;
}

/** A path a Markdown file gives relative to itself: not a URL, not absolute. */
export function isRelativeRef(ref: string): boolean {
  return !/^[a-z][a-z0-9+.-]*:/i.test(ref) && !isExternalPath(ref) && !ref.startsWith("/nodes/");
}

/** A URL of the node's that reads the file again after refresh number version, past the browser's cache. */
export function versioned(url: string, version: number): string {
  return version > 0 && url.startsWith("/nodes/") ? `${url}${url.includes("?") ? "&" : "?"}v=${version}` : url;
}

export function rawUrl(nodeId: string, workspace: string, path: string, opts: { download?: boolean } = {}): string {
  const query = `workspace=${encodeURIComponent(workspace)}&path=${encodeURIComponent(path)}`;
  return `/nodes/${nodeId}/raw?${query}${opts.download ? "&download=1" : ""}`;
}

export function mediaUrl(nodeId: string, absPath: string, opts: { download?: boolean } = {}): string {
  const query = `path=${encodeURIComponent(absPath)}`;
  return `/nodes/${nodeId}/media?${query}${opts.download ? "&download=1" : ""}`;
}

/**
 * Resolves any image/media reference (remote URL, workspace-relative path, or
 * absolute node path outside the workspace such as ~/.gemini/... or /tmp/...)
 * into an authenticated browser-loadable URL on the target node.
 */
export function resolveNodeMediaUrl(
  nodeId: string,
  workspace: Workspace | undefined,
  filePath: string,
  opts: { download?: boolean } = {},
): string | null {
  const trimmed = filePath.trim();
  if (!trimmed) return null;
  if (/^(https?:|data:image\/|blob:)/i.test(trimmed) || trimmed.startsWith("/nodes/")) {
    return trimmed;
  }
  const isAbs = trimmed.startsWith("/") || trimmed.startsWith("~/") || /^[A-Za-z]:[\\/]/.test(trimmed);
  if (workspace) {
    const rel = relativePath(workspace, trimmed);
    if (rel !== null && rel !== "") {
      return rawUrl(nodeId, workspace.name, rel, opts);
    }
  }
  if (isAbs) {
    return mediaUrl(nodeId, trimmed, opts);
  }
  return workspace ? rawUrl(nodeId, workspace.name, trimmed.replace(/^\.\//, ""), opts) : null;
}

export function download(url: string) {
  const a = document.createElement("a");
  a.href = url;
  a.download = "";
  a.click();
}

function setOf<K extends "expanded" | "cursor">(key: K, wsKey: string, value: FilesView[K][string]) {
  useFilesView.setState((s) => ({ [key]: { ...s[key], [wsKey]: value } }));
}

const loading = new Set<string>();

export const filesView = {
  /** Lists dir unless this refresh already did; a directory gone meanwhile just closes. */
  async load(nodeId: string, wsKey: string, workspace: string, dir: string) {
    const key = listingKey(wsKey, dir);
    const version = useFilesView.getState().version[wsKey] ?? 0;
    const flight = `${key}@${version}`;
    if (useFilesView.getState().listings[key]?.version === version || loading.has(flight)) return;
    loading.add(flight);
    try {
      const res = await nodeApi(nodeId).files.listDirectory({ workspace, path: dir });
      // A listing of a later refresh that came back first stays.
      useFilesView.setState((s) =>
        (s.listings[key]?.version ?? -1) > version
          ? s
          : { listings: { ...s.listings, [key]: { entries: res.entries, truncated: res.truncated, version } } },
      );
    } catch (err) {
      const e = ConnectError.from(err);
      if (e.code === Code.NotFound) filesView.collapse(wsKey, dir);
      else toast(tr("Couldn't list the directory"), e.rawMessage, { tone: "error" });
    } finally {
      loading.delete(flight);
    }
  },
  toggle(wsKey: string, dir: string) {
    const expanded = useFilesView.getState().expanded[wsKey] ?? NONE;
    if (expanded.includes(dir)) filesView.collapse(wsKey, dir);
    else setOf("expanded", wsKey, [...expanded, dir]);
  },
  /** Closes dir and everything under it. */
  collapse(wsKey: string, dir: string) {
    const expanded = useFilesView.getState().expanded[wsKey] ?? NONE;
    setOf("expanded", wsKey, expanded.filter((d) => d !== dir && !d.startsWith(`${dir}/`)));
  },
  collapseAll(wsKey: string) {
    setOf("expanded", wsKey, NONE);
  },
  setCursor(wsKey: string, path: string) {
    setOf("cursor", wsKey, path);
  },
  /** Opens the directories above path, and with open path itself, and puts the cursor on it. */
  reveal(wsKey: string, path: string, open = false) {
    const expanded = useFilesView.getState().expanded[wsKey] ?? NONE;
    setOf("expanded", wsKey, [...new Set([...expanded, ...ancestors(path), ...(open ? [path] : [])])]);
    setOf("cursor", wsKey, path);
  },
  /** Marks the workspace's listings outdated: they stay on screen until listed again. */
  expire(wsKey: string) {
    useFilesView.setState((s) => ({
      listings: Object.fromEntries(
        Object.entries(s.listings).map(([k, listing]) => [k, k.startsWith(`${wsKey}:`) ? { ...listing, version: -1 } : listing]),
      ),
    }));
  },
  /** Lists the open directories and reads the open file again. */
  refresh(wsKey: string) {
    useFilesView.setState((s) => ({ version: { ...s.version, [wsKey]: (s.version[wsKey] ?? 0) + 1 } }));
  },
  /** Uploads local files into dir of the workspace, then reveals and refreshes it. */
  async upload(nodeId: string, wsKey: string, workspace: string, dir: string, files: File[]) {
    if (files.length === 0) return;
    let uploaded = 0;
    let lastPath = "";
    for (const file of files) {
      try {
        const res = await uploadWorkspaceFile(nodeId, workspace, dir, file);
        uploaded++;
        lastPath = res.path;
      } catch (err) {
        toast(tr("Couldn't upload {0}", file.name), err instanceof Error ? err.message : String(err), { tone: "error" });
      }
    }
    if (uploaded > 0) {
      if (dir !== "") filesView.reveal(wsKey, dir, true);
      if (lastPath) filesView.setCursor(wsKey, lastPath);
      filesView.refresh(wsKey);
      toast(uploaded === 1 ? tr("Uploaded {0}", baseName(lastPath)) : tr("Uploaded {0} files", uploaded), dir ? tr("Directory: {0}", dir) : undefined);
    }
  },
};
