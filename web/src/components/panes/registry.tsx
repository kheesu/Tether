import {
  BookOpenIcon,
  GitBranchIcon,
  FolderIcon,
  GlobeIcon,
  ListIcon,
  MessageCircleIcon,
  ServerIcon,
  SquareTerminalIcon,
  type LucideIcon,
} from "lucide-react";
import type { JSX } from "react";

import type { Agent } from "@trizano/proto/node/v1/agent";
import type { Session } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { BrowserPane } from "~/components/panes/browser/BrowserPane";
import { GitPane } from "~/components/panes/diff/GitPane";
import { FilesPane } from "~/components/panes/files/FilesPane";
import { KnowledgePane } from "~/components/panes/knowledge/KnowledgePane";
import { ServicesPane } from "~/components/panes/services/ServicesPane";
import { SideChatPane } from "~/components/panes/sidechat/SideChatPane";
import { TasksPane } from "~/components/panes/tasks/TasksPane";
import { TerminalsPane } from "~/components/panes/terminal/TerminalsPane";
import type { CommandId } from "~/lib/keybindings";
import type { PaneKind } from "~/state/panes";
import { tr } from "~/lib/i18n";

export interface PaneProps {
  scope: string;
  nodeId: string;
  session: Session;
  workspace: Workspace;
  agent: Agent | undefined;
}

/**
 * Every pane, in the toolbar's order. A pane that retains stays mounted, out
 * of sight, while another tab of its column shows: a terminal keeps its
 * connection, a side chat its scroll, the files their tree. The others
 * (the diff polls git) mount again when shown.
 */
export const PANES: Record<
  PaneKind,
  { title: string; icon: LucideIcon; command: CommandId; retain: boolean; component: (p: PaneProps) => JSX.Element }
> = {
  tasks: { title: tr("Background tasks"), icon: ListIcon, command: "pane.tasks", retain: false, component: TasksPane },
  terminal: { title: tr("Terminal"), icon: SquareTerminalIcon, command: "pane.terminal", retain: true, component: TerminalsPane },
  diff: { title: "Git", icon: GitBranchIcon, command: "pane.diff", retain: false, component: GitPane },
  files: { title: tr("Files"), icon: FolderIcon, command: "pane.files", retain: true, component: FilesPane },
  knowledge: { title: tr("Project knowledge"), icon: BookOpenIcon, command: "pane.knowledge", retain: true, component: KnowledgePane },
  sidechat: { title: tr("Side chat"), icon: MessageCircleIcon, command: "pane.sidechat", retain: true, component: SideChatPane },
  services: { title: tr("Services"), icon: ServerIcon, command: "pane.services", retain: false, component: ServicesPane },
  browser: { title: tr("Browser"), icon: GlobeIcon, command: "pane.browser", retain: true, component: BrowserPane },
};

export const PANE_KINDS = Object.keys(PANES) as PaneKind[];
