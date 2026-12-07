// Paths as the node gives them: absolute ones start with "/", a Windows
// drive ("C:/") or "~/" for the home directory, and use forward slashes.

import { tr } from "~/lib/i18n";

/**
 * A file tab's path names a file outside the workspace when it is absolute
 * or under the home directory as "~/…"; the files pane shows it read-only,
 * apart from the tree. Paths inside the workspace are relative.
 */
export function isExternalPath(path: string): boolean {
  return path.startsWith("/") || path.startsWith("~/") || DRIVE_ROOT.test(path);
}

/** A Windows drive's root as the node writes it, "C:/". */
const DRIVE_ROOT = /^[A-Za-z]:\//;

/**
 * A path as the node gives paths: an agent on Windows writes C:\Users\me\a.go, or
 * c:/Users/me/a.go, which the node calls C:/Users/me/a.go. Other paths stay as they are.
 */
export function slashPath(path: string): string {
  if (!/^[A-Za-z]:[\\/]/.test(path)) return path;
  return path[0]!.toUpperCase() + path.slice(1).replace(/\\/g, "/");
}

/** The directory holding an absolute path: "/" for "/srv", "C:/" for "C:/Users". */
export function parentDir(path: string): string {
  const parent = path.slice(0, path.lastIndexOf("/"));
  if (parent === "") return "/";
  return /^[A-Za-z]:$/.test(parent) ? `${parent}/` : parent;
}

/** True when path is dir or lies inside it. */
export function isWithin(path: string, dir: string): boolean {
  return path === dir || path.startsWith(dir.endsWith("/") ? dir : `${dir}/`);
}

export interface Crumb {
  /** A folder's name, the root "/", a drive "C:" or a share "//server/share". */
  label: string;
  /** The absolute path to browse it by. */
  path: string;
}

/** A drive or a network share, as the node writes the root of either: "C:/", "//server/share/". */
const VOLUME = /^([A-Za-z]:|\/\/[^/]+\/[^/]+)(?:\/|$)/;

/**
 * The folders leading down to an absolute path as the node gives it, from the
 * top: the root "/" on Unix; on a Windows node, "/" above the drives, then the
 * drive's or share's root.
 */
export function pathCrumbs(path: string, windows: boolean): Crumb[] {
  const crumbs: Crumb[] = [{ label: windows ? tr("This computer") : "/", path: "/" }];
  const volume = VOLUME.exec(path);
  if (volume) crumbs.push({ label: volume[1]!, path: `${volume[1]}/` });
  for (const name of path.slice(volume ? volume[0].length : 1).split("/")) {
    if (name === "") continue;
    const dir = crumbs.at(-1)!.path;
    crumbs.push({ label: name, path: dir.endsWith("/") ? dir + name : `${dir}/${name}` });
  }
  return crumbs;
}
