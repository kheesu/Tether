// The desktop client's way off its own local endpoint: the person picks a
// hub saved before or types the URL of one, and the settings switch to it.

import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { useState } from "react";

import { Button } from "~/components/ui/button";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogPopup, DialogTitle } from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { isHubUrl, type DesktopHub } from "~/lib/desktop";
import { tr } from "~/lib/i18n";

/** A saved hub by id, or a new one to save. */
export type HubTarget = { id: string } | { title: string; url: string };

export const NEW_HUB = "new";

/**
 * The choice the dialog shows: what the person picked while it still exists,
 * else the first saved hub, so the default follows the hubs as they load or go.
 */
export function hubChoice(picked: string | null, hubs: DesktopHub[]): string {
  if (picked === NEW_HUB || hubs.some((h) => h.id === picked)) return picked!;
  return hubs[0]?.id ?? NEW_HUB;
}

export function SwitchToHubDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  hubs: DesktopHub[];
  busy: boolean;
  onSwitch: (target: HubTarget) => void;
}) {
  const [picked, setPicked] = useState<string | null>(null);
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("https://");
  const choice = hubChoice(picked, props.hubs);

  const target = (): HubTarget =>
    choice === NEW_HUB ? { title: title.trim() || url.trim().replace(/^https?:\/\//, ""), url: url.trim() } : { id: choice };

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogPopup className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{tr("Switch to address")}</DialogTitle>
          <DialogDescription>{tr("Connect to an already published hub instead, such as a Mac mini's Tailscale address. It checks the hub can be reached first, then stops the standalone local endpoint and its node; sessions running there are interrupted. You can switch back to local here later.")}</DialogDescription>
        </DialogHeader>
        <DialogPanel>
          <RadioGroup value={choice} onValueChange={(v) => setPicked(v as string)} aria-label={tr("Hub to switch to")} className="flex flex-col gap-2">
            {props.hubs.map((h) => (
              <Radio.Root
                key={h.id}
                value={h.id}
                className="flex min-w-0 cursor-pointer flex-col gap-0.5 rounded-lg border border-border px-3 py-2 text-left outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring data-[checked]:border-ring data-[checked]:ring-1 data-[checked]:ring-ring"
              >
                <span className="truncate text-sm">{h.title}</span>
                <span className="truncate font-mono text-muted-foreground text-xs">{h.url}</span>
              </Radio.Root>
            ))}
            <Radio.Root
              value={NEW_HUB}
              className="flex min-w-0 cursor-pointer rounded-lg border border-border px-3 py-2 text-left text-sm outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring data-[checked]:border-ring data-[checked]:ring-1 data-[checked]:ring-ring"
            >{tr("New address")}</Radio.Root>
          </RadioGroup>
          {choice === NEW_HUB && (
            <div className="mt-2 flex flex-col gap-2">
              <Input
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://code.example.com"
                aria-label={tr("Hub address")}
                className="h-8 font-mono text-xs"
              />
              <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder={tr("Name (optional, e.g. Mac mini)")} aria-label={tr("Hub name")} className="h-8 text-xs" />
            </div>
          )}
        </DialogPanel>
        <DialogFooter>
          <Button variant="ghost" onClick={() => props.onOpenChange(false)}>{tr("Cancel")}</Button>
          <Button disabled={props.busy || (choice === NEW_HUB && !isHubUrl(url))} onClick={() => props.onSwitch(target())}>{tr("Switch and stop local endpoint")}</Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
