import { timestampDate } from "@bufbuild/protobuf/wkt";
import { PlusIcon } from "lucide-react";
import { useState } from "react";

import { NodeKind, NodeState } from "@trizano/proto/hub/v1/node";

import { pendingUpdate } from "~/components/NodeUpdate";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Dialog, DialogPopup } from "~/components/ui/dialog";
import { Spinner } from "~/components/ui/spinner";
import { formatClock } from "~/lib/format";
import { getSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { hub } from "~/rpc/client";
import { useAppStore, type NodeData } from "~/state/store";
import { attempt } from "~/state/toast";

import { AddNodeForm } from "./AddNodeForm";
import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function MachineSettings() {
  const order = useAppStore((s) => s.nodeOrder);
  const [adding, setAdding] = useState(false);
  return (
    <SettingsSection
      id="machines"
      title={tr("Machine")}
      action={
        <Button size="xs" variant="outline" onClick={() => setAdding(true)}>
          <PlusIcon />{tr("Add machine")}</Button>
      }
    >
      {order.map((id) => (
        <MachineRow key={id} nodeId={id} />
      ))}
      <Dialog open={adding} onOpenChange={setAdding}>
        <DialogPopup className="sm:max-w-lg">
          <AddNodeForm onDone={() => setAdding(false)} />
        </DialogPopup>
      </Dialog>
    </SettingsSection>
  );
}

function nodeKindLabel(node: NodeData["node"]): string {
  switch (node.kind) {
    case NodeKind.LOCAL:
      return tr("This machine");
    case NodeKind.REVERSE:
      return tr("Connects in");
    case NodeKind.SSH:
      return "SSH";
    default:
      if (node.entryHost) return tr("This machine");
      return node.transport === "reverse" ? tr("Connects in") : "SSH";
  }
}

function MachineRow({ nodeId }: { nodeId: string }) {
  const { node } = useAppStore((s) => s.nodes[nodeId]!);
  const isReverse = node.kind === NodeKind.REVERSE;

  const remove = async () => {
    const yes =
      !getSetting("confirmDelete") ||
      (await confirm({
        title: tr("Remove \"{0}\"?", node.title),
        description: isReverse
          ? tr("Revokes the node's connection key and disconnects it now; the node program and sessions on the machine are kept, and it can join again later.")
          : tr("The node program and sessions on the machine are kept; you can add it again later."),
        action: tr("Remove"),
        destructive: true,
      }));
    if (yes) void attempt(tr("Couldn't remove the machine"), () => hub.nodes.removeNode({ name: node.name }));
  };

  return (
    <SettingsRow
      id={`machine-${nodeId}`}
      title={
        <>
          {node.state === NodeState.CONNECTING ? (
            <Spinner className="size-3" />
          ) : (
            <span className={cn("size-1.5 rounded-full", node.state === NodeState.ONLINE ? "bg-success" : "bg-muted-foreground/40")} />
          )}
          {node.title}
          <Badge variant="outline">{nodeKindLabel(node)}</Badge>
        </>
      }
      description={<MachineState node={node} />}
      control={
        !node.entryHost && (
          <Button size="xs" variant="ghost" className="text-destructive-foreground" onClick={() => void remove()}>{tr("Remove")}</Button>
        )
      }
    />
  );
}

function MachineState({ node }: { node: NodeData["node"] }) {
  switch (node.state) {
    case NodeState.ONLINE: {
      const i = node.info!;
      const parts = [`${i.os}/${i.arch}`, tr("Node {0}", i.version), `${i.user}@${i.hostname}`];
      if (node.keyFingerprint) parts.push(node.keyFingerprint);
      else if (node.transport) parts.push(node.transport);
      const update = pendingUpdate(node);
      return (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
          <span>{parts.join(" · ")}</span>
          {update && <span className="text-warning-foreground">{update}</span>}
        </span>
      );
    }
    case NodeState.CONNECTING:
      return `${node.phase}…`;
    default: {
      const meta: string[] = [];
      if (node.lastSeenTime) meta.push(tr("Last online {0}", formatClock(timestampDate(node.lastSeenTime))));
      if (node.keyFingerprint) meta.push(node.keyFingerprint);
      return (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
          {node.error ? (
            <span className="text-destructive-foreground">{node.error}</span>
          ) : (
            <span>{tr("Offline")}</span>
          )}
          {meta.length > 0 && <span className="font-mono text-muted-foreground text-xs">{meta.join(" · ")}</span>}
        </span>
      );
    }
  }
}
