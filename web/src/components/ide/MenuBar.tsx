// Cursor-style IDE menu bar backed by the shared commands.ts registry
// (docs/ide.md §17.3). Folds into a single ☰ menu when the title bar is narrow.

import { MenuIcon } from "lucide-react";
import { Fragment, useMemo, useState } from "react";

import {
  Menu,
  MenuCheckboxItem,
  MenuItem,
  MenuPopup,
  MenuSeparator,
  MenuShortcut,
  MenuSub,
  MenuSubPopup,
  MenuSubTrigger,
  MenuTrigger,
} from "~/components/ui/menu";
import { IDE_MENUS, type IdeCommand, type IdeMenuId } from "~/lib/commands";
import { keysLabel } from "~/lib/keybindings";
import { tr } from "~/lib/i18n";

function renderMenuItems(items: IdeCommand[]) {
  return items.map((cmd, idx) => {
    const sep = idx > 0 && items[idx - 1]!.group !== cmd.group;
    const shortcut = cmd.keys ? <MenuShortcut>{keysLabel(cmd.keys)}</MenuShortcut> : null;
    return (
      <Fragment key={cmd.id}>
        {sep && <MenuSeparator />}
        {cmd.checked !== undefined ? (
          <MenuCheckboxItem
            checked={cmd.checked}
            disabled={cmd.disabled}
            closeOnClick
            data-drag-region="false"
            onCheckedChange={() => cmd.run()}
            className="min-h-7 py-1 text-[13px]"
          >
            <span className="flex items-center gap-4">
              <span className="truncate">{cmd.title}</span>
              {shortcut}
            </span>
          </MenuCheckboxItem>
        ) : (
          <MenuItem
            disabled={cmd.disabled}
            data-drag-region="false"
            onClick={() => cmd.run()}
            className="min-h-7 py-1 text-[13px]"
          >
            <span className="min-w-0 flex-1 truncate">{cmd.title}</span>
            {cmd.badge && <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">{cmd.badge}</span>}
            {shortcut}
          </MenuItem>
        )}
      </Fragment>
    );
  });
}

export function MenuBar({ commands, compact }: { commands: IdeCommand[]; compact: boolean }) {
  const [openMenu, setOpenMenu] = useState<IdeMenuId | null>(null);
  const byMenu = useMemo(() => {
    const map = new Map<IdeMenuId, IdeCommand[]>();
    for (const m of IDE_MENUS) map.set(m.id, []);
    for (const c of commands) map.get(c.menu)!.push(c);
    return map;
  }, [commands]);

  if (compact) {
    return (
      <Menu>
        <MenuTrigger
          aria-label={tr("Menu")}
          data-drag-region="false"
          className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent data-popup-open:text-foreground [&_svg]:size-4"
        >
          <MenuIcon />
        </MenuTrigger>
        <MenuPopup align="start" sideOffset={4} className="w-40">
          {IDE_MENUS.map((m) => (
            <MenuSub key={m.id}>
              <MenuSubTrigger data-drag-region="false" className="min-h-7 py-1 text-[13px]">
                {m.label}
              </MenuSubTrigger>
              <MenuSubPopup className="w-60">{renderMenuItems(byMenu.get(m.id)!)}</MenuSubPopup>
            </MenuSub>
          ))}
        </MenuPopup>
      </Menu>
    );
  }

  return (
    <nav aria-label={tr("Menu bar")} className="flex shrink-0 items-center">
      {IDE_MENUS.map((m) => (
        <Menu
          key={m.id}
          open={openMenu === m.id}
          onOpenChange={(open) => setOpenMenu(open ? m.id : openMenu === m.id ? null : openMenu)}
        >
          <MenuTrigger
            data-drag-region="false"
            onMouseEnter={() => {
              if (openMenu !== null && openMenu !== m.id) setOpenMenu(m.id);
            }}
            className="flex h-6 shrink-0 cursor-pointer items-center rounded px-2 text-[12px] text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent data-popup-open:text-foreground"
          >
            {m.label}
          </MenuTrigger>
          <MenuPopup align="start" sideOffset={4} className="w-60">
            {renderMenuItems(byMenu.get(m.id)!)}
          </MenuPopup>
        </Menu>
      ))}
    </nav>
  );
}
