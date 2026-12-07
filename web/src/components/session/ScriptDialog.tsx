// Edits a workspace's project scripts, after t3code's ProjectScriptsControl
// (MIT License, see web/LICENSE-t3code).

import { PlusIcon, Trash2Icon } from "lucide-react";
import { useRef, useState } from "react";

import { ScriptIcon, ScriptSource, type ProjectScript, type Workspace } from "@trizano/proto/node/v1/workspace";

import { Button } from "~/components/ui/button";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogPopup, DialogTitle } from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { Select, SelectItem, SelectPopup, SelectTrigger } from "~/components/ui/select";
import { SCRIPT_ICON_TITLES, SCRIPT_ICONS, useScripts } from "~/lib/scripts";
import { nodeApi } from "~/rpc/client";
import { attempt } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

interface Row {
  key: number;
  id: string;
  name: string;
  command: string;
  icon: ScriptIcon;
}

const ICONS = (Object.keys(SCRIPT_ICONS).map(Number) as ScriptIcon[]).map((icon) => ({ value: icon, label: SCRIPT_ICON_TITLES[icon] }));

let nextKey = 0;
const blank = (): Row => ({ key: nextKey++, id: "", name: "", command: "", icon: ScriptIcon.UNSPECIFIED });

/** initialAdd opens it with an empty row to fill in. */
export function ScriptDialog(props: {
  nodeId: string;
  workspace: Workspace;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialAdd?: boolean;
}) {
  const added = useRef<HTMLInputElement>(null);
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogPopup className="sm:max-w-2xl" initialFocus={props.initialAdd ? added : undefined}>
        <ScriptForm {...props} added={added} />
      </DialogPopup>
    </Dialog>
  );
}

/** Mounted with each opening, so it starts from the workspace's scripts as they are then. */
function ScriptForm(props: Parameters<typeof ScriptDialog>[0] & { added: React.RefObject<HTMLInputElement | null> }) {
  const { scripts: allScripts, error: manifestError } = useScripts(props.nodeId, props.workspace.name);
  const repoScripts = allScripts.filter((s) => s.source === ScriptSource.REPOSITORY);
  const nodeScripts = allScripts.filter((s) => s.source === ScriptSource.NODE);
  const [rows, setRows] = useState<Row[]>(() => [
    ...props.workspace.scripts.map((s) => ({ key: nextKey++, id: s.id, name: s.name, command: s.command, icon: s.icon })),
    ...(props.initialAdd ? [blank()] : []),
  ]);
  // A row added here takes the focus; the one initialAdd brings gets it from the dialog.
  const [focused, setFocused] = useState<number>();
  const add = () => {
    const row = blank();
    setRows((rs) => [...rs, row]);
    setFocused(row.key);
  };
  const change = (key: number, patch: Partial<Row>) => setRows((rs) => rs.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  const complete = rows.every((r) => r.name.trim() && r.command.trim());

  const save = async () => {
    const scripts = rows.map(({ id, name, command, icon }) => ({ id, name: name.trim(), command: command.trim(), icon }));
    const res = await attempt(tr("Couldn't save project scripts"), () =>
      nodeApi(props.nodeId).workspaces.updateWorkspace({ name: props.workspace.name, scripts: { scripts } }),
    );
    if (res) props.onOpenChange(false);
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>{tr("Project scripts")}</DialogTitle>
        <DialogDescription>{trx("Common commands for {0}, run in the Terminal pane with one click.", props.workspace.title)}</DialogDescription>
      </DialogHeader>
      <DialogPanel className="flex flex-col gap-2">
        {rows.map((row, i) => {
          const Icon = SCRIPT_ICONS[row.icon];
          const last = i === rows.length - 1;
          return (
            <div key={row.key} className="flex items-center gap-2">
              <Select<ScriptIcon> value={row.icon} onValueChange={(icon) => change(row.key, { icon: icon! })} items={ICONS}>
                <SelectTrigger size="sm" className="w-16 min-w-0" aria-label={tr("Icon")}>
                  <Icon className="size-4" />
                </SelectTrigger>
                <SelectPopup>
                  {ICONS.map(({ value, label }) => {
                    const ItemIcon = SCRIPT_ICONS[value];
                    return (
                      <SelectItem key={value} value={value}>
                        <span className="flex items-center gap-2">
                          <ItemIcon className="size-4" />
                          {label}
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectPopup>
              </Select>
              <Input
                ref={last ? props.added : undefined}
                autoFocus={row.key === focused}
                size="sm"
                className="w-32 shrink-0"
                placeholder={tr("Name")}
                aria-label={tr("Name")}
                value={row.name}
                onChange={(e) => change(row.key, { name: e.target.value })}
              />
              <Input
                size="sm"
                className="flex-1 font-mono"
                placeholder={tr("Command, e.g. pnpm dev")}
                aria-label={tr("Command")}
                value={row.command}
                onChange={(e) => change(row.key, { command: e.target.value })}
              />
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Delete {0}", row.name || tr("Scripts"))}
                onClick={() => setRows((rs) => rs.filter((r) => r.key !== row.key))}
              >
                <Trash2Icon />
              </Button>
            </div>
          );
        })}
        {rows.length === 0 && <p className="py-4 text-center text-muted-foreground text-sm">{tr("No project scripts yet.")}</p>}
        <Button variant="ghost" size="sm" className="self-start" onClick={add}>
          <PlusIcon />{tr("Add script")}</Button>
        {(manifestError || repoScripts.length > 0 || nodeScripts.length > 0) && (
          <div className="mt-2 flex flex-col gap-3 border-divider border-t pt-3">
            {manifestError && (
              <p className="rounded-lg border border-destructive/30 bg-destructive/8 px-3 py-2 text-destructive text-xs">{trx("Couldn't read the script list: {0}", manifestError)}</p>
            )}
            {repoScripts.length > 0 && (
              <ManifestScriptGroup title={tr("Repo scripts (read-only)")} file=".trizano/scripts.json" scripts={repoScripts} />
            )}
            {nodeScripts.length > 0 && (
              <ManifestScriptGroup title={tr("Machine scripts (read-only)")} file={tr("scripts.json in the node root")} scripts={nodeScripts} />
            )}
          </div>
        )}
        {!manifestError && repoScripts.length === 0 && nodeScripts.length === 0 && (
          <p className="mt-1 border-divider border-t pt-2.5 text-muted-foreground text-xs">{tr("Read-only scripts can also go in the workspace's ")}{" "}<code className="font-mono">.trizano/scripts.json</code>{" "}{tr(" or the node root's ")}{" "}<code className="font-mono">scripts.json</code>{" "}{tr(" file.")}</p>
        )}
      </DialogPanel>
      <DialogFooter>
        <Button variant="ghost" onClick={() => props.onOpenChange(false)}>{tr("Cancel")}</Button>
        <Button disabled={!complete} onClick={() => void save()}>{tr("Save")}</Button>
      </DialogFooter>
    </>
  );
}

function ManifestScriptGroup({ title, file, scripts }: { title: string; file: string; scripts: ProjectScript[] }) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2 text-xs">
        <span className="font-medium text-foreground/85">{title}</span>
        <span className="font-mono text-[11px] text-muted-foreground">{file}</span>
      </div>
      <div className="flex flex-col gap-1">
        {scripts.map((s) => {
          const Icon = SCRIPT_ICONS[s.icon];
          return (
            <div key={s.id} className="flex items-center gap-2 rounded-lg border border-border/60 bg-muted/35 px-2.5 py-1.5 text-xs">
              <Icon className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="shrink-0 font-medium text-foreground/90">{s.name}</span>
              {s.extensions.length > 0 && (
                <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                  {s.extensions.join(" ")}
                </span>
              )}
              <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted-foreground" title={s.command}>
                {s.command}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
