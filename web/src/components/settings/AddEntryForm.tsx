import { CheckIcon, CopyIcon } from "lucide-react";
import { useState } from "react";

import type { Entry } from "@trizano/proto/hub/v1/auth";

import { Button } from "~/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

function initialExistingOrigin(entries: Entry[], currentOrigin: string): string {
  const matched = entries.find((e) => e.origin === currentOrigin);
  if (matched) return matched.origin;
  if (entries.length === 1) return entries[0]!.origin;
  const host = new URL(currentOrigin).hostname;
  return host === "localhost" || host === "127.0.0.1" || host === "[::1]" ? "" : currentOrigin;
}

/** Guided instructions to deploy and join another entry into the roster. */
export function AddEntryForm({
  entries,
  currentOrigin,
  onDone,
}: {
  entries: Entry[];
  currentOrigin: string;
  onDone: () => void;
}) {
  const [existingOrigin, setExistingOrigin] = useState(() => initialExistingOrigin(entries, currentOrigin));
  const [newOrigin, setNewOrigin] = useState("");
  const [copied, setCopied] = useState(false);

  const existing = existingOrigin.trim().replace(/\/+$/, "") || tr("<existing entry address>");
  const next = newOrigin.trim().replace(/\/+$/, "") || tr("<new entry address>");
  const joinCommand = `trizano-carbon entry join ${existing} --origin ${next}`;

  const copyJoin = async () => {
    try {
      await navigator.clipboard.writeText(joinCommand);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      toast(tr("Copy failed"), tr("Copy the command below by hand"), { tone: "error" });
    }
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>{tr("Add entry")}</DialogTitle>
        <DialogDescription>{tr("Deploy another entry on another machine (a VPS, for example) as a backup.")}</DialogDescription>
      </DialogHeader>
      <DialogPanel className="flex flex-col gap-3 text-sm">
        <label className="flex flex-col gap-1.5">
          <span className="text-muted-foreground text-xs">{tr("Existing entry address")}</span>
          <Input
            value={existingOrigin}
            onChange={(e) => setExistingOrigin(e.target.value)}
            placeholder="https://hub.example.com"
            className="font-mono"
          />
        </label>
        <label className="flex flex-col gap-1.5">
          <span className="text-muted-foreground text-xs">{tr("New entry's public address (optional)")}</span>
          <Input
            value={newOrigin}
            onChange={(e) => setNewOrigin(e.target.value)}
            placeholder="https://hub2.example.com"
            className="font-mono"
          />
        </label>
        <div className="flex flex-col gap-1.5">
          <span className="text-muted-foreground text-xs">{tr("1. Give the new machine an HTTPS address first (Tailscale Serve, Cloudflare Tunnel or Caddy; see deploy/README.md), then run on it:")}</span>
          <div className="flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2">
            <code className="min-w-0 flex-1 overflow-x-auto font-mono text-xs">{joinCommand}</code>
            <Button size="icon-xs" variant="ghost" onClick={() => void copyJoin()} aria-label={tr("Copy join command")}>
              {copied ? <CheckIcon className="size-3.5 text-success" /> : <CopyIcon className="size-3.5" />}
            </Button>
          </div>
        </div>
        <div className="flex flex-col gap-1 text-muted-foreground text-xs">
          <span>{tr("2. The new machine shows a 6-digit code. Approve it on a signed-in device, or run this on an existing entry's machine:")}{" "}<code className="font-mono text-foreground">{tr("trizano-carbon approve <code>")}</code>{tr(".")}</span>
          <span>{tr("3. Once approved, start the entry on the new machine:")}<code className="font-mono text-foreground">trizano-carbon --origin {next} --no-local-node</code>{tr("(If this machine should run agents too, drop")}{" "}<code className="font-mono text-foreground">--no-local-node</code>{tr(".)")}</span>
          <span className="mt-1 text-[11px] text-muted-foreground/80">{tr("Phones and desktops discover the new entry automatically, with no re-pairing. The first entry's key is the roster's final authority; back it up with ")}{" "}<code className="font-mono">trizano-carbon backup</code>{" "}{tr(" regularly.")}</span>
        </div>
      </DialogPanel>
      <DialogFooter>
        <Button onClick={onDone}>{tr("Close")}</Button>
      </DialogFooter>
    </>
  );
}
