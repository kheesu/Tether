import { CheckIcon, CopyIcon, ServerIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { ConnectError } from "@connectrpc/connect";
import { EnrollmentRole } from "@trizano/proto/hub/v1/enrollment";
import { NodeState, type NodeEnrollment, type SshHost } from "@trizano/proto/hub/v1/node";

import { suppressNodeEnrollment, unsuppressNodeEnrollment } from "~/components/PairingRequests";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { ScrollArea } from "~/components/ui/scroll-area";
import { Spinner } from "~/components/ui/spinner";
import { useAction } from "~/hooks/useAction";
import { getDesktopState, isDesktop } from "~/lib/desktop";
import { cn } from "~/lib/utils";
import { hub } from "~/rpc/client";
import { nodeIdOf, useAppStore } from "~/state/store";
import { toast } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

const SETUP_SH_URL = "https://github.com/1molchuan/Trizano/releases/latest/download/setup.sh";
const SETUP_PS1_URL = "https://github.com/1molchuan/Trizano/releases/latest/download/setup.ps1";
const ONLINE_TIMEOUT_MS = 30_000;

/** The title the hub gives a node when none is set. */
function defaultTitle(destination: string, distro: string): string {
  if (!distro) return destination;
  return destination ? `${destination} · WSL ${distro}` : `WSL ${distro}`;
}

type AddMode = "reverse" | "ssh";
type TargetOS = "unix" | "win";

function buildSetupCommand(os: TargetOS, rawOrigin: string): string {
  const origin = rawOrigin.trim().replace(/\/+$/, "");
  if (os === "win") {
    return `$env:TRIZANO_HUB="${origin}"; irm ${SETUP_PS1_URL} | iex`;
  }
  return `curl -fsSL ${SETUP_SH_URL} | sh -s -- --role node --hub ${origin}`;
}

/**
 * Adds a machine either by reverse enrollment (setup script + inline approval)
 * or over ssh / WSL, inside a dialog.
 */
export function AddNodeForm({ onDone }: { onDone: () => void }) {
  const [mode, setMode] = useState<AddMode>("reverse");
  const [osTab, setOsTab] = useState<TargetOS>("unix");
  const [hosts, setHosts] = useState<SshHost[]>([]);
  const [destination, setDestination] = useState("");
  const [distro, setDistro] = useState("");
  const [title, setTitle] = useState("");
  const [hubUrl, setHubUrl] = useState(() => window.location.origin);
  const [copied, setCopied] = useState(false);
  const [waiting, setWaiting] = useState(false);
  const [code, setCode] = useState("");
  const [approved, setApproved] = useState<{ id: string; title: string } | null>(null);
  const [timedOut, setTimedOut] = useState(false);
  const [busy, run] = useAction();

  // Only a hub on Windows has WSL distributions of its own.
  const hubOnWindows = useAppStore((s) => Object.values(s.nodes).some((n) => n.node.entryHost && n.node.info?.os === "windows"));
  const nodeEnrollments = useAppStore((s) => s.nodeEnrollments);
  const liveNode = useAppStore((s) => (approved ? s.nodes[approved.id]?.node : undefined));
  const target = destination.trim();
  const wsl = distro.trim();

  const activeEnrollment =
    mode === "reverse" && !approved ? nodeEnrollments.findLast((e) => e.role === EnrollmentRole.NODE) : undefined;
  const isOnline = liveNode?.state === NodeState.ONLINE;

  // Hide the matching top-right floating card while this dialog renders it inline.
  useEffect(() => {
    const id = activeEnrollment?.enrollment;
    if (!id) return;
    suppressNodeEnrollment(id);
    return () => unsuppressNodeEnrollment(id);
  }, [activeEnrollment?.enrollment]);

  // Reset the 6-digit input when a different enrollment request arrives.
  useEffect(() => {
    setCode("");
  }, [activeEnrollment?.enrollment]);

  // Show troubleshooting hints if an approved node hasn't connected back within 30s.
  useEffect(() => {
    if (!approved || isOnline) {
      setTimedOut(false);
      return;
    }
    setTimedOut(false);
    const timer = setTimeout(() => setTimedOut(true), ONLINE_TIMEOUT_MS);
    return () => clearTimeout(timer);
  }, [approved, isOnline]);

  useEffect(() => {
    if (!isDesktop()) return;
    getDesktopState().then(
      (state) => {
        if (state.mode === "remote") {
          const active = state.hubs.find((h) => h.id === state.activeId);
          if (active?.currentOrigin) setHubUrl(active.currentOrigin.replace(/\/+$/, ""));
        }
      },
      () => {},
    );
  }, []);

  useEffect(() => {
    if (mode !== "ssh") return;
    const abort = new AbortController();
    hub.nodes.listSshHosts({}, { signal: abort.signal }).then(
      (res) => setHosts(res.hosts),
      (err) => {
        if (!abort.signal.aborted) toast(tr("Couldn't read the ssh config"), ConnectError.from(err).rawMessage, { tone: "error" });
      },
    );
    return () => abort.abort();
  }, [mode]);

  const add = async () => {
    const res = await run(tr("Couldn't add the machine"), (signal) =>
      hub.nodes.addNode({ sshHost: target, wslDistro: wsl, title: title.trim() }, { signal }),
    );
    if (res) onDone();
  };

  const setupCommand = buildSetupCommand(osTab, hubUrl);
  const copyCommand = async () => {
    try {
      await navigator.clipboard.writeText(setupCommand);
      setCopied(true);
      setWaiting(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      toast(tr("Copy failed"), tr("Copy the command below by hand"), { tone: "error" });
    }
  };

  const decideEnrollment = async (e: NodeEnrollment, approve: boolean) => {
    const res = await run(approve ? tr("Couldn't approve the node") : tr("Couldn't deny the node"), (signal) =>
      hub.nodes.decideNodeEnrollment({ enrollment: e.enrollment, approve, code: approve ? code : "" }, { signal }),
    );
    if (approve && res?.node) {
      setApproved({ id: nodeIdOf(res.node.name), title: res.node.title || e.title });
      setCode("");
    }
  };

  const resetReverse = () => {
    setApproved(null);
    setTimedOut(false);
    setWaiting(false);
    setCode("");
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>{tr("Add machine")}</DialogTitle>
        <DialogDescription>
          {mode === "reverse"
            ? approved
              ? isOnline
                ? tr("The machine is registered and its background service started; you can create sessions on it now.")
                : tr("The node is approved; waiting for the machine to connect back.")
              : tr("Run a one-line command on the machine to connect it to the hub. The machine needs no SSH or public ports.")
            : tr("The hub connects with the ssh on its own machine and installs the node program on first connect. It needs passwordless login (a key or ssh-agent). On Windows machines the node runs directly on Windows or in one of its WSL distributions; running directly needs sshd's SFTP for uploads.")}
        </DialogDescription>
      </DialogHeader>
      <DialogPanel className="flex flex-col gap-3">
        {!approved && (
          <div className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-muted/40 p-1 text-xs">
            <button
              type="button"
              className={cn(
                "cursor-pointer rounded-md px-2.5 py-1.5 font-medium transition-colors",
                mode === "reverse" ? "bg-background text-foreground shadow-xs" : "text-muted-foreground hover:text-foreground",
              )}
              onClick={() => setMode("reverse")}
            >{tr("Node connects in")}</button>
            <button
              type="button"
              className={cn(
                "cursor-pointer rounded-md px-2.5 py-1.5 font-medium transition-colors",
                mode === "ssh" ? "bg-background text-foreground shadow-xs" : "text-muted-foreground hover:text-foreground",
              )}
              onClick={() => setMode("ssh")}
            >{tr("Connect over SSH")}</button>
          </div>
        )}

        {mode === "reverse" ? (
          approved ? (
            <div className="flex flex-col gap-3 text-sm">
              <div className="flex items-center gap-1.5 text-muted-foreground text-xs">
                <span className="font-medium text-success-foreground">{tr("1. Run command ✓")}</span>
                <span className="opacity-45">›</span>
                <span className="font-medium text-success-foreground">{tr("2. Check and approve ✓")}</span>
                <span className="opacity-45">›</span>
                <span className={cn("font-medium", isOnline ? "text-success-foreground" : "text-warning-foreground")}>
                  {isOnline ? tr("3. Node connected back ✓") : timedOut ? tr("3. Waiting to connect back (30s+)") : tr("3. Waiting to connect back…")}
                </span>
              </div>

              {isOnline ? (
                <div className="flex flex-col gap-2 rounded-xl border border-success/50 bg-success/10 p-3.5">
                  <div className="font-semibold text-sm text-success-foreground">{tr("Online ✓")}</div>
                  <p className="text-muted-foreground text-xs">{trx("\"{0}\" registered its background service and connected back to the hub; it stays online after reboots.", liveNode?.title || approved.title)}</p>
                  <div className="flex items-center gap-2 rounded-lg border border-border bg-card px-2.5 py-2 text-xs">
                    <span className="size-2 shrink-0 rounded-full bg-success" />
                    <span className="font-medium">{liveNode?.title || approved.title}</span>
                    {liveNode?.info && (
                      <span className="font-mono text-muted-foreground">
                        {liveNode.info.os}/{liveNode.info.arch} · {liveNode.info.version}
                      </span>
                    )}
                    <span className="ms-auto text-success-foreground">{tr("Online")}</span>
                  </div>
                </div>
              ) : timedOut ? (
                <>
                  <div className="flex flex-col gap-2 rounded-xl border border-warning/50 bg-warning/10 p-3.5">
                    <div className="font-semibold text-xs text-warning-foreground">{trx("Approved \"{0}\", but it hasn't come online within 30 seconds", approved.title)}</div>
                    <ol className="list-decimal space-y-1.5 pl-4 text-muted-foreground text-xs leading-relaxed">
                      <li>{tr("Check that the node service is running on the machine. On Linux run")}{" "}<code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px] text-foreground">
                          systemctl --user status trizano-h3
                        </code>{tr("; on Windows check the scheduled task")}{" "}<code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px] text-foreground">\Trizano\trizano-h3</code>{tr(".")}</li>
                      <li>{tr("Make sure the machine can reach")}{" "}<code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px] text-foreground">
                          {hubUrl.trim().replace(/\/+$/, "")}
                        </code>{tr(" directly, without a proxy blocking it or TLS certificate errors.")}</li>
                      <li>{tr("Check the machine's recent logs for the cause:")}{" "}<code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px] text-foreground">trizano-h3 logs</code>{tr(".")}</li>
                    </ol>
                  </div>
                  <div className="flex items-center gap-2 text-muted-foreground text-xs">
                    <Spinner className="size-3" />
                    <span>{trx("Still waiting for \"{0}\" in the background; it appears in the sidebar's machine list once it connects back", approved.title)}</span>
                  </div>
                </>
              ) : (
                <div className="flex items-center gap-2 rounded-lg bg-info/10 px-3 py-2.5 text-info-foreground text-xs">
                  <Spinner className="size-3.5" />
                  <span>{trx("Approved \"{0}\"; waiting for the machine to connect back to the hub…", approved.title)}</span>
                </div>
              )}
            </div>
          ) : (
            <div className="flex flex-col gap-3 text-sm">
              {!activeEnrollment && (
                <label className="flex flex-col gap-1.5">
                  <span className="text-muted-foreground text-xs">{tr("Entry's public address (an HTTPS address the machine can reach)")}</span>
                  <Input
                    value={hubUrl}
                    onChange={(e) => setHubUrl(e.target.value)}
                    placeholder="https://hub.example.com"
                    className="font-mono"
                  />
                </label>
              )}

              <div className="flex flex-col gap-1.5">
                {!activeEnrollment && <span className="text-muted-foreground text-xs">{tr("1. Run this command in a terminal on the machine:")}</span>}
                <div className="overflow-hidden rounded-lg border border-border bg-muted/40">
                  <div className="flex items-center justify-between gap-2 border-border border-b bg-muted/60 px-2 py-1.5">
                    <div className="inline-flex gap-1">
                      <button
                        type="button"
                        onClick={() => setOsTab("unix")}
                        className={cn(
                          "cursor-pointer rounded px-2 py-0.5 text-[11px] transition-colors",
                          osTab === "unix"
                            ? "bg-background font-medium text-foreground shadow-2xs"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        Linux / macOS
                      </button>
                      <button
                        type="button"
                        onClick={() => setOsTab("win")}
                        className={cn(
                          "cursor-pointer rounded px-2 py-0.5 text-[11px] transition-colors",
                          osTab === "win"
                            ? "bg-background font-medium text-foreground shadow-2xs"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        Windows
                      </button>
                    </div>
                    <Button size="xs" variant="ghost" onClick={() => void copyCommand()}>
                      {copied ? <CheckIcon className="size-3 text-success" /> : <CopyIcon className="size-3" />}
                      {copied ? tr("Copied") : tr("Copy command")}
                    </Button>
                  </div>
                  <code className="block break-all px-3 py-2 font-mono text-xs leading-relaxed">{setupCommand}</code>
                </div>
              </div>

              {activeEnrollment ? (
                <InlineEnrollmentCard
                  enrollment={activeEnrollment}
                  code={code}
                  onCodeChange={setCode}
                  busy={busy}
                  onDecide={(approve) => void decideEnrollment(activeEnrollment, approve)}
                />
              ) : waiting ? (
                <div className="flex items-center gap-2 rounded-lg bg-info/10 px-3 py-2 text-info-foreground text-xs">
                  <Spinner className="size-3" />
                  <span>{tr("Waiting for the machine to connect…")}</span>
                  <span className="ms-auto text-[11px] opacity-80">{tr("Requests will open here for approval")}</span>
                </div>
              ) : null}

              {!activeEnrollment && (
                <span className="text-[11px] text-muted-foreground/80">{tr("Security note: approving a node means trusting it to orchestrate other nodes through cross-node delegation.")}</span>
              )}
            </div>
          )
        ) : (
          <>
            {hosts.length > 0 && (
              <ScrollArea className="max-h-56 rounded-lg border border-border">
                <ul className="p-1">
                  {hosts.map((h) => (
                    <li key={h.alias}>
                      <button
                        type="button"
                        className={cn(
                          "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent",
                          destination === h.alias && "bg-accent",
                        )}
                        onClick={() => setDestination(h.alias)}
                      >
                        <ServerIcon className="size-4 shrink-0 text-muted-foreground" />
                        <span className="font-medium">{h.alias}</span>
                        <span className="truncate text-muted-foreground text-xs">
                          {[h.user && `${h.user}@`, h.hostname, h.port && `:${h.port}`].filter(Boolean).join("")}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              </ScrollArea>
            )}
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="text-muted-foreground text-xs">
                {hubOnWindows
                  ? tr("ssh target (an alias from your config, or user@host; leave empty to add a WSL distribution on the hub's machine)")
                  : tr("ssh target (an alias from your config, or user@host)")}
              </span>
              <Input value={destination} onChange={(e) => setDestination(e.target.value)} placeholder="vps-hk" className="font-mono" />
            </label>
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="text-muted-foreground text-xs">{tr("WSL distribution (optional)")}</span>
              <Input value={distro} onChange={(e) => setDistro(e.target.value)} placeholder="Ubuntu-24.04" className="font-mono" />
              <span className="text-muted-foreground text-xs">
                {hubOnWindows
                  ? tr("Distribution only, no ssh target: adds a distribution on the hub's Windows machine. Both: adds the distribution on that Windows machine.")
                  : tr("When the ssh target is a Windows machine: leave empty to run the node directly on Windows; fill in to run it in that WSL distribution (list them with wsl -l).")}
              </span>
            </label>
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="text-muted-foreground text-xs">{tr("Display name (optional)")}</span>
              <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder={defaultTitle(target, wsl) || tr("Hong Kong VPS")} />
            </label>
          </>
        )}
      </DialogPanel>
      <DialogFooter>
        {mode === "reverse" ? (
          approved && isOnline ? (
            <>
              <Button variant="ghost" onClick={resetReverse}>{tr("Add another")}</Button>
              <Button onClick={onDone}>{tr("Finish")}</Button>
            </>
          ) : (
            <Button onClick={onDone}>{tr("Close")}</Button>
          )
        ) : (
          <>
            <Button variant="ghost" onClick={onDone}>{tr("Cancel")}</Button>
            <Button onClick={() => void add()} disabled={busy || (target === "" && !(hubOnWindows && wsl !== ""))}>
              {busy && <Spinner />}{tr("Add")}</Button>
          </>
        )}
      </DialogFooter>
    </>
  );
}

function InlineEnrollmentCard({
  enrollment: e,
  code,
  onCodeChange,
  busy,
  onDecide,
}: {
  enrollment: NodeEnrollment;
  code: string;
  onCodeChange: (v: string) => void;
  busy: boolean;
  onDecide: (approve: boolean) => void;
}) {
  const canApprove = e.proven && code.length === 6;
  const meta = e.metadata;
  const hostLine = [
    meta?.user && meta?.hostname ? `${meta.user}@${meta.hostname}` : meta?.hostname || meta?.user,
    meta?.os && meta?.arch ? `${meta.os}/${meta.arch}` : meta?.os || meta?.arch,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="flex flex-col gap-2 rounded-xl border border-primary/40 bg-card p-3">
      <div className="flex items-center gap-1.5">
        <Badge variant="secondary">{tr("Node")}</Badge>
        <span className="truncate font-medium text-sm">{trx("\"{0}\" wants to connect", e.title)}</span>
        <span className="ms-auto text-warning-foreground text-xs">{e.proven ? tr("Awaiting approval") : tr("Waiting for verification…")}</span>
      </div>
      {hostLine && <p className="font-mono text-muted-foreground text-xs">{hostLine}</p>}
      <p className="break-words text-muted-foreground text-xs">{trx("From {0}{1}", e.remoteAddr || tr("unknown address"), e.keyFingerprint ? ` · ${e.keyFingerprint}` : "")}</p>
      <Input
        value={code}
        onChange={(ev) => onCodeChange(ev.target.value.replace(/\D/g, "").slice(0, 6))}
        onKeyDown={(ev) => {
          if (ev.key === "Enter" && canApprove && !busy) onDecide(true);
        }}
        inputMode="numeric"
        autoComplete="one-time-code"
        maxLength={6}
        placeholder={tr("Enter the 6-digit code from the node's terminal")}
        aria-label={tr("Node's 6-digit code")}
        className="h-9 font-mono font-semibold tracking-[0.25em] placeholder:font-normal placeholder:tracking-normal"
        disabled={busy || !e.proven}
      />
      <p className="text-[11px] text-muted-foreground/80">{tr("Once approved, this node can orchestrate other nodes through cross-node delegation.")}</p>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={() => onDecide(false)} disabled={busy}>{tr("Deny")}</Button>
        <Button size="sm" onClick={() => onDecide(true)} disabled={busy || !canApprove}>
          {e.proven ? tr("Allow") : tr("Waiting for the node to verify…")}
        </Button>
      </div>
    </div>
  );
}
