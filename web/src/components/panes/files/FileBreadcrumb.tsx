import { Fragment } from "react";

import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { tr } from "~/lib/i18n";

const segmentClass = "shrink-0 cursor-pointer rounded-md px-1 outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

/**
 * "docs / … / v2-picker.png": the open file's path, whose segments show their
 * folder in the tree; past three segments the middle folds into "…", which
 * lists them. Without a file, the workspace's name.
 */
export function FileBreadcrumb(props: { path: string | null; workspaceTitle: string; onPick: (path: string) => void }) {
  if (props.path === null) return <div className="min-w-0 truncate px-1 text-xs text-subtle">{props.workspaceTitle}</div>;
  const parts = props.path.split("/");
  const segments = parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join("/") }));
  const folded = segments.length > 3 ? segments.slice(1, -1) : [];
  const shown = folded.length > 0 ? [segments[0]!, null, segments.at(-1)!] : segments;

  return (
    <nav aria-label={tr("File path")} className="flex min-w-0 items-center text-xs text-subtle">
      {shown.map((segment, i) => (
        <Fragment key={segment?.path ?? "…"}>
          {i > 0 && <span aria-hidden>/</span>}
          {segment === null ? (
            <Menu>
              <MenuTrigger aria-label={tr("Show hidden folders")} className={segmentClass}>
                …
              </MenuTrigger>
              <MenuPopup align="start">
                {folded.map((s) => (
                  <MenuItem key={s.path} onClick={() => props.onPick(s.path)}>
                    {s.name}
                  </MenuItem>
                ))}
              </MenuPopup>
            </Menu>
          ) : (
            <button
              type="button"
              title={segment.path}
              onClick={() => props.onPick(segment.path)}
              className={i === shown.length - 1 ? `${segmentClass} min-w-0 shrink truncate` : segmentClass}
            >
              {segment.name}
            </button>
          )}
        </Fragment>
      ))}
    </nav>
  );
}
