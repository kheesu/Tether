// "运行": the project scripts that take the open file (docs/ide.md §15), one
// button for one script and a menu for several, with mod+r.

import { ChevronDownIcon, PlayIcon } from "lucide-react";
import { useMemo, useState } from "react";

import type { ProjectScript, Workspace } from "@trizano/proto/node/v1/workspace";

import { editorModels } from "~/components/editor";
import { Hint } from "~/components/ui/hint";
import { Kbd } from "~/components/ui/kbd";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { keysLabel, keysOf, useCommand } from "~/lib/keybindings";
import { runScript, SCRIPT_ICONS, SCRIPT_SOURCE_LABELS, scriptsForFile, useScripts } from "~/lib/scripts";
import { wsKey } from "~/state/panes";
import { tr, trx } from "~/lib/i18n";

const look =
  "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-muted-foreground text-xs transition-colors outline-none hover:bg-accent/70 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

/** Nothing when no script takes path; active says whether mod+r is this button's. */
export function RunButton({ nodeId, scope, workspace, path, active }: { nodeId: string; scope: string; workspace: Workspace; path: string; active: boolean }) {
  const { scripts } = useScripts(nodeId, workspace.name);
  const fileScripts = useMemo(() => scriptsForFile(scripts, path), [scripts, path]);
  const [menuOpen, setMenuOpen] = useState(false);
  const run = (script: ProjectScript) =>
    void runScript(nodeId, scope, workspace, script, { file: path, line: editorModels.cursorLine(wsKey(nodeId, workspace.name), path) });
  useCommand("file.run", () => (fileScripts.length === 1 ? run(fileScripts[0]!) : setMenuOpen(true)), active && fileScripts.length > 0);

  if (fileScripts.length === 0) return null;
  if (fileScripts.length === 1) {
    const only = fileScripts[0]!;
    const Icon = SCRIPT_ICONS[only.icon];
    return (
      <Hint
        label={
          <span className="flex items-center gap-2">{trx("Run {0}", only.name)}{" "}<Kbd keys={keysOf("file.run")} />
          </span>
        }
        side="bottom"
      >
        <button type="button" aria-label={tr("Run {0}", only.name)} onClick={() => run(only)} className={look}>
          <Icon className="size-3.5" />
          <span>{tr("Run")}</span>
        </button>
      </Hint>
    );
  }
  return (
    <Menu open={menuOpen} onOpenChange={setMenuOpen}>
      <MenuTrigger
        aria-label={tr("Run current file script")}
        title={tr("Run current file script ({0})", keysLabel(keysOf("file.run")))}
        className={`${look} data-popup-open:bg-accent data-popup-open:text-foreground`}
      >
        <PlayIcon className="size-3.5" />
        <span>{tr("Run")}</span>
        <ChevronDownIcon className="size-3 opacity-70" />
      </MenuTrigger>
      <MenuPopup align="end" className="w-60">
        {fileScripts.map((script) => {
          const Icon = SCRIPT_ICONS[script.icon];
          const source = SCRIPT_SOURCE_LABELS[script.source];
          return (
            <MenuItem key={script.id} title={script.command} onClick={() => run(script)}>
              <Icon />
              <span className="min-w-0 flex-1 truncate">{script.name}</span>
              {source && <span className="ms-auto shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">{source}</span>}
            </MenuItem>
          );
        })}
      </MenuPopup>
    </Menu>
  );
}
