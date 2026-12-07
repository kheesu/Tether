import { useNavigate } from "@tanstack/react-router";
import { ArrowRightLeftIcon, CheckIcon, ChevronRightIcon, ServerIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";
import type { Session } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "~/components/ui/collapsible";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPanel, DialogPopup, DialogTitle } from "~/components/ui/dialog";
import { shortModelTitle } from "~/lib/agentOptions";
import { cn } from "~/lib/utils";
import { hub } from "~/rpc/client";
import { sessionIdOf, useAppStore } from "~/state/store";
import { putSession } from "~/state/sync";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

export function HandoffDialog({
  open,
  onOpenChange,
  sourceNodeId,
  session,
  cutoffTurn = 0,
  initialAgentId,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sourceNodeId: string;
  session: Session;
  cutoffTurn?: number;
  initialAgentId?: string;
  /** Shows the session handed to; the main view navigates to it unless told otherwise, as a split's side does. */
  onCreated?: (nodeId: string, sessionName: string) => void;
}) {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const navigate = useNavigate();

  const onlineNodeIds = nodeOrder.filter((id) => nodes[id]?.node.state === NodeState.ONLINE);
  const [targetNodeId, setTargetNodeId] = useState(sourceNodeId);
  const [targetWorkspace, setTargetWorkspace] = useState(session.workspace);
  const [targetAgentId, setTargetAgentId] = useState(initialAgentId ?? "");
  const [targetModel, setTargetModel] = useState("");
  const [submitting, setSubmitting] = useState(false);

  // Reset defaults whenever the dialog opens.
  useEffect(() => {
    if (!open) return;
    setTargetNodeId(sourceNodeId);
    setTargetWorkspace(session.workspace);
    const srcAgents = (nodes[sourceNodeId]?.agents ?? []).filter((a) => a.unavailableReason === "");
    const picked =
      (initialAgentId && srcAgents.find((a) => a.id === initialAgentId)) ||
      srcAgents.find((a) => a.id !== session.agent) ||
      srcAgents[0];
    setTargetAgentId(picked?.id ?? session.agent);
    setTargetModel(picked?.defaultModel ?? "");
  }, [open, sourceNodeId, session.workspace, session.agent, initialAgentId]);

  const targetNode = nodes[targetNodeId];
  const targetAgents = (targetNode?.agents ?? []).filter((a) => a.unavailableReason === "");
  const targetWorkspaces = Object.values(targetNode?.workspaces ?? {});
  const chosenAgent = targetAgents.find((a) => a.id === targetAgentId) ?? targetAgents[0];
  const models = (chosenAgent?.models ?? []).filter((m) => !m.hidden);

  const selectNode = (nid: string) => {
    setTargetNodeId(nid);
    const nextNode = nodes[nid];
    const wsList = Object.values(nextNode?.workspaces ?? {});
    setTargetWorkspace(nid === sourceNodeId ? session.workspace : (wsList[0]?.name ?? ""));
    const nextAgents = (nextNode?.agents ?? []).filter((a) => a.unavailableReason === "");
    const nextAgent = nextAgents.find((a) => a.id === targetAgentId) ?? nextAgents[0];
    setTargetAgentId(nextAgent?.id ?? "");
    setTargetModel(nextAgent?.defaultModel ?? "");
  };

  const selectAgent = (id: string) => {
    setTargetAgentId(id);
    const a = targetAgents.find((x) => x.id === id);
    setTargetModel(a?.defaultModel ?? "");
  };

  const submit = async () => {
    if (!chosenAgent || !targetWorkspace) return;
    setSubmitting(true);
    const res = await attempt(tr("Couldn't hand off the context"), () =>
      hub.orchestration.handoffSession({
        sourceNode: sourceNodeId,
        sourceSession: session.name,
        cutoffTurn,
        targetNode: targetNodeId,
        targetWorkspace,
        targetAgent: chosenAgent.id,
        targetModel,
      }),
    );
    setSubmitting(false);
    if (!res?.session) return;
    putSession(res.targetNode, res.session);
    onOpenChange(false);
    if (onCreated) onCreated(res.targetNode, res.session.name);
    else void navigate({ to: "/s/$node/$session", params: { node: res.targetNode, session: sessionIdOf(res.session.name) } });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup className="max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ArrowRightLeftIcon className="size-4 text-primary" />{tr("Context handoff")}</DialogTitle>
          <DialogDescription>
            {cutoffTurn > 0
              ? tr("Packs the context up to turn {0} losslessly by fixed rules (0 extra tokens) and continues in a new session; the original session stays unchanged.", cutoffTurn)
              : tr("Packs the current session's context losslessly by fixed rules (0 extra tokens) and continues in a new session; the original session stays unchanged.")}
          </DialogDescription>
        </DialogHeader>
        <DialogPanel className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <span className="font-medium text-muted-foreground text-xs">{tr("Target agent")}</span>
            {targetAgents.length === 0 ? (
              <p className="rounded-lg border border-border bg-muted/40 px-3 py-2 text-muted-foreground text-xs">{tr("No agents available on this node")}</p>
            ) : (
              <div className="grid grid-cols-2 gap-2">
                {targetAgents.map((a) => {
                  const selected = a.id === chosenAgent?.id;
                  return (
                    <button
                      key={a.id}
                      type="button"
                      onClick={() => selectAgent(a.id)}
                      className={cn(
                        "flex cursor-pointer items-center gap-2.5 rounded-lg border px-3 py-2 text-left text-sm transition-colors",
                        selected
                          ? "border-primary bg-primary/10 text-foreground"
                          : "border-border bg-card text-foreground/90 hover:bg-accent",
                      )}
                    >
                      <AgentIcon agent={a.id} className="size-4 shrink-0" />
                      <span className="min-w-0 flex-1 truncate font-medium">{a.title}</span>
                      {selected && <CheckIcon className="size-3.5 shrink-0 text-primary" />}
                    </button>
                  );
                })}
              </div>
            )}
          </div>

          {models.length > 0 && (
            <div className="flex flex-col gap-2">
              <span className="font-medium text-muted-foreground text-xs">{tr("Model")}</span>
              <div className="pane-scroll max-h-44 overflow-y-auto rounded-lg border border-border bg-card p-1">
                {models.map((m) => {
                  const active = (targetModel || chosenAgent?.defaultModel) === m.id;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      onClick={() => setTargetModel(m.id)}
                      className={cn(
                        "flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm transition-colors",
                        active ? "bg-accent font-medium text-foreground" : "text-foreground/85 hover:bg-accent/60",
                      )}
                    >
                      <span className="min-w-0 flex-1 truncate">{shortModelTitle(m)}</span>
                      {m.id === chosenAgent?.defaultModel && (
                        <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">{tr("Default")}</span>
                      )}
                      {active && <CheckIcon className="size-3.5 shrink-0 text-primary" />}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {(onlineNodeIds.length > 1 || targetWorkspaces.length > 1) && (
            <Collapsible>
              <CollapsibleTrigger className="flex cursor-pointer items-center gap-1 text-muted-foreground text-xs hover:text-foreground [&[data-panel-open]>svg]:rotate-90">
                <ChevronRightIcon className="size-3.5 transition-transform" />
                {onlineNodeIds.length > 1
                  ? tr("Advanced: change the target machine and workspace (current: {0})", targetNode?.node.title ?? targetNodeId)
                  : tr("Advanced: change the target workspace")}
              </CollapsibleTrigger>
              <CollapsiblePanel>
                <div className="mt-2.5 flex flex-col gap-2.5 rounded-lg border border-border bg-muted/25 p-3">
                  {onlineNodeIds.length > 1 && (
                    <div className="flex flex-wrap gap-1.5">
                      {onlineNodeIds.map((nid) => {
                        const n = nodes[nid]!;
                        const selected = nid === targetNodeId;
                        return (
                          <button
                            key={nid}
                            type="button"
                            onClick={() => selectNode(nid)}
                            className={cn(
                              "inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs transition-colors",
                              selected ? "border-primary bg-primary/10 text-foreground" : "border-border bg-card text-muted-foreground hover:text-foreground",
                            )}
                          >
                            <ServerIcon className="size-3" />
                            {n.node.title}
                          </button>
                        );
                      })}
                    </div>
                  )}
                  <label className="flex flex-col gap-1">
                    <span className="text-muted-foreground text-xs">{tr("Target workspace")}</span>
                    <select
                      value={targetWorkspace}
                      onChange={(e) => setTargetWorkspace(e.target.value)}
                      className="h-8 rounded-md border border-input bg-background px-2 text-foreground text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      {targetWorkspaces.map((ws) => (
                        <option key={ws.name} value={ws.name}>
                          {ws.title} ({ws.path})
                        </option>
                      ))}
                    </select>
                  </label>
                </div>
              </CollapsiblePanel>
            </Collapsible>
          )}
        </DialogPanel>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{tr("Cancel")}</Button>
          <Button disabled={!chosenAgent || !targetWorkspace || submitting} onClick={() => void submit()}>
            {submitting ? tr("Handing off…") : tr("Start handoff")}
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
