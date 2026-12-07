// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ProviderModelPicker.tsx.

import { SquareTerminalIcon, WorkflowIcon, ZapIcon } from "lucide-react";
import { useRef, useState, type KeyboardEvent, type RefObject } from "react";

import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { Agent } from "@trizano/proto/node/v1/agent";

import { AgentIcon } from "~/components/AgentIcon";
import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { Spinner } from "~/components/ui/spinner";
import { useMediaQuery } from "~/hooks/useMediaQuery";
import {
  choiceTitle,
  isBoolean,
  isFast,
  layoutOf,
  modelOf,
  optionsOf,
  pruneOptions,
  shortModelTitle,
  valueOf,
  type OptionValues,
} from "~/lib/agentOptions";
import { useCommand } from "~/lib/keybindings";
import { isComposing } from "~/lib/utils";
import { usePaneFocused } from "~/state/split";
import { refreshAgents } from "~/state/sync";
import { attempt } from "~/state/toast";

import { EffortColumn, focusColumn } from "./EffortColumn";
import { PickerFooter } from "./PickerFooter";
import { listRows, ModelPickerList, rowKey, type Row } from "./ModelPickerList";
import { blockedReason, ModelPickerSidebar } from "./ModelPickerSidebar";
import { tr } from "~/lib/i18n";

export interface ModelChoice {
  agent: string;
  model: string;
  options: OptionValues;
}

const STALE_CATALOG_MS = 10 * 60_000;

/** Whether the node should probe its agents again before the picker can be trusted. */
function stale(agents: Agent[]): boolean {
  const usable = agents.filter((a) => a.unavailableReason === "");
  return usable.some((a) => !a.catalogTime || Date.now() - timestampMs(a.catalogTime) > STALE_CATALOG_MS);
}

/** Picking a model keeps the options it still offers; another agent starts from its defaults. */
function choose(value: ModelChoice, agent: Agent, model: string): ModelChoice {
  if (agent.id !== value.agent) return { agent: agent.id, model, options: {} };
  return { agent: agent.id, model, options: pruneOptions(agent, model, value.options) };
}

/**
 * One control for agent, model and the model's options: a chip that opens a
 * three-pane popover above it. In a narrow composer footer the chip gives up
 * its effort and then its model name, keeping the agent's icon.
 */
export function ModelPicker({
  nodeId,
  agents,
  lockedAgent,
  onHandoffAgent,
  onOpenNativeCli,
  value,
  onChange,
  busy,
  paneId,
}: {
  nodeId: string;
  agents: Agent[]; // every agent of the node, unavailable ones too
  lockedAgent?: string; // a session switches agent via Context Handoff when onHandoffAgent is passed
  onHandoffAgent?: (agentId: string) => void;
  onOpenNativeCli?: (agent: Agent) => void;
  value: ModelChoice;
  onChange: (next: ModelChoice) => void;
  busy?: boolean;
  /** Of a split, the focused pane's picker opens on the shortcut. */
  paneId?: string;
}) {
  const [open, setOpen] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  // A finger opening the picker would bring up the keyboard over its lower levels: the search waits to be tapped.
  const touch = useMediaQuery({ pointer: "coarse" });
  const agent = agents.find((a) => a.id === value.agent);
  const onOpenChange = (next: boolean) => {
    setOpen(next);
    if (next && stale(agents)) void attempt(tr("Couldn't refresh the agent list"), () => refreshAgents(nodeId));
  };
  useCommand("composer.model", () => onOpenChange(!open), usePaneFocused(paneId));
  const model = agent && modelOf(agent, value.model);
  const title = `${agent?.title ?? value.agent} · ${model ? shortModelTitle(model) : value.model || tr("Default model")}`;

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <Hint label={title}>
        <PopoverTrigger
          aria-label={tr("Model: {0}", title)}
          render={<Button variant="ghost" size="chip" className="min-w-0 max-w-64 shrink sm:max-w-80" />}
        >
          <AgentIcon agent={value.agent} className="size-4" />
          {agent ? (
            <TriggerLabel agent={agent} value={value} />
          ) : (
            <span className="truncate @max-[20rem]/composer-footer:hidden">{value.model || tr("Default model")}</span>
          )}
          {busy && <Spinner className="size-3" />}
        </PopoverTrigger>
      </Hint>
      <PopoverPopup
        side="top"
        align="start"
        sideOffset={8}
        collisionPadding={8}
        initialFocus={touch ? false : searchRef}
        className="overflow-hidden rounded-menu bg-popover p-0 shadow-panel before:hidden *:data-[slot=popover-viewport]:p-0"
      >
        <PickerBody
          agents={agents}
          lockedAgent={lockedAgent}
          onHandoffAgent={onHandoffAgent}
          onOpenNativeCli={onOpenNativeCli}
          value={value}
          onChange={onChange}
          onClose={() => setOpen(false)}
          searchRef={searchRef}
          touch={touch}
        />
      </PopoverPopup>
    </Popover>
  );
}

function TriggerLabel({ agent, value }: { agent: Agent; value: ModelChoice }) {
  const model = modelOf(agent, value.model);
  const { reasoning, speed, toggles } = layoutOf(optionsOf(agent, value.model));
  return (
    <>
      <span className="truncate @max-[20rem]/composer-footer:hidden">{model ? shortModelTitle(model) : value.model || tr("Default model")}</span>
      {reasoning && !isBoolean(reasoning) && (
        <span className="-ms-0.5 shrink-0 text-muted-foreground @max-[28rem]/composer-footer:hidden">
          {choiceTitle(reasoning, valueOf(reasoning, value.options))}
        </span>
      )}
      {speed && isFast(speed, valueOf(speed, value.options)) && <ZapIcon className="size-3 fill-current" aria-label="Fast" />}
      {toggles.some((o) => valueOf(o, value.options) === "true" && o.defaultValue !== "true") && <WorkflowIcon className="size-3" />}
    </>
  );
}

function PickerBody({
  agents,
  lockedAgent,
  onHandoffAgent,
  onOpenNativeCli,
  value,
  onChange,
  onClose,
  searchRef,
  touch,
}: {
  agents: Agent[];
  lockedAgent: string | undefined;
  onHandoffAgent?: (agentId: string) => void;
  onOpenNativeCli?: (agent: Agent) => void;
  value: ModelChoice;
  onChange: (next: ModelChoice) => void;
  onClose: () => void;
  searchRef: RefObject<HTMLInputElement | null>;
  /** A coarse pointer: nothing focuses the search, which would bring up the keyboard. */
  touch: boolean;
}) {
  const columnRef = useRef<HTMLDivElement>(null);
  const [query, setQuery] = useState("");
  const selectedKey = rowKey(value.agent, value.model);
  const [highlight, setHighlight] = useState<string | undefined>(selectedKey);
  // The agents this session can switch to in place; a handoff goes only through its own button in the rail.
  const usable = agents.filter((a) => !blockedReason(a, lockedAgent));
  const agent = agents.find((a) => a.id === value.agent) ?? usable[0];
  const [showHidden, setShowHidden] = useState(() => agent !== undefined && (modelOf(agent, value.model)?.hidden ?? false));
  if (!agent) return <p className="w-72 p-4 text-muted-foreground text-sm">{tr("No agents available on this machine")}</p>;

  const rows = listRows(agent, usable, query, showHidden);
  // While searching, Enter takes the first match unless the arrows moved on.
  const highlighted = rows.find((r) => r.key === highlight) ?? (query.trim() ? rows[0] : undefined);
  // The column and footer describe the highlighted model; changing an option there picks it.
  const focus = highlighted?.kind === "model" ? highlighted : undefined;
  const target = focus ? choose(value, focus.agent, focus.model.id) : value;
  const targetAgent = focus?.agent ?? agent;
  const layout = layoutOf(optionsOf(targetAgent, target.model));
  const setOption = (id: string, v: string) => onChange({ ...target, options: { ...target.options, [id]: v } });

  const selectAgent = (a: Agent) => {
    if (a.id === value.agent) return;
    if (lockedAgent && a.id !== lockedAgent && onHandoffAgent) {
      onClose();
      onHandoffAgent(a.id);
      return;
    }
    onChange({ agent: a.id, model: a.defaultModel, options: {} });
    setHighlight(rowKey(a.id, a.defaultModel));
    setShowHidden(false);
    if (!touch) searchRef.current?.focus();
  };

  // A click and Enter alike: a model picked closes the picker, the row of hidden models toggles them.
  const pick = (row: Row) => {
    setHighlight(row.key);
    if (row.kind === "more") return setShowHidden(!row.open);
    if (row.key !== selectedKey) onChange(choose(value, row.agent, row.kind === "model" ? row.model.id : row.id));
    onClose();
  };

  const onSearchKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (isComposing(e.nativeEvent)) return;
    const mod = e.metaKey || e.ctrlKey;
    if (mod && e.shiftKey && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
      const i = usable.indexOf(agent);
      const next = usable[(i + (e.key === "ArrowDown" ? 1 : usable.length - 1)) % usable.length];
      e.preventDefault();
      if (next) selectAgent(next);
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const i = rows.findIndex((r) => r === highlighted);
      const next = rows[Math.min(rows.length - 1, Math.max(0, i + (e.key === "ArrowDown" ? 1 : -1)))];
      setHighlight(next?.key);
      return;
    }
    if (e.key === "Enter" && highlighted) {
      e.preventDefault();
      pick(highlighted);
      return;
    }
    if (e.key === "ArrowRight" && e.currentTarget.selectionStart === query.length) {
      e.preventDefault();
      if (focus && focus.key !== selectedKey) onChange(target);
      // The column renders the picked model's rows on the next frame.
      requestAnimationFrame(() => focusColumn(columnRef.current));
    }
  };

  return (
    <div className="flex max-h-(--available-height) w-[min(35rem,calc(100vw-1rem))] flex-col">
      {/* A phone stacks the levels under the list, so model names keep their width; both give up height to fit the screen. */}
      <div className="flex h-86.5 min-h-0 max-sm:h-auto max-sm:flex-col">
        {/* On a phone the rail keeps room for six agents; the levels below give way first. */}
        <div className="flex min-h-24 min-w-0 flex-1 max-sm:min-h-[15.5rem] max-sm:flex-[0_1_18rem]">
          <ModelPickerSidebar
            agents={agents}
            lockedAgent={lockedAgent}
            canHandoff={onHandoffAgent !== undefined}
            selected={agent.id}
            onSelect={selectAgent}
          />
          <ModelPickerList
            rows={rows}
            query={query}
            onQuery={(q) => {
              setQuery(q);
              setHighlight(undefined);
            }}
            highlight={highlighted?.key}
            selected={selectedKey}
            onPick={pick}
            onKeyDown={onSearchKey}
            searchRef={searchRef}
            empty={agent.models.length > 0 ? tr("No matching models") : agent.warning ? tr("Couldn't read the model list; see below for why") : tr("This agent hasn't reported its models yet (probing…)")}
          />
        </div>
        <div
          ref={columnRef}
          className="flex min-h-0 w-48 shrink-0 flex-col border-border border-l bg-foreground/[0.03] max-sm:max-h-60 max-sm:w-full max-sm:shrink max-sm:border-t max-sm:border-l-0"
          onKeyDown={(e) => {
            // Only from the column's own rows: an option's menu is portalled but its keys bubble here.
            if (e.key !== "ArrowLeft" || !e.currentTarget.contains(e.target as Node)) return;
            e.preventDefault();
            searchRef.current?.focus();
          }}
        >
          <EffortColumn model={modelOf(targetAgent, target.model)} layout={layout} values={target.options} onChange={setOption} />
        </div>
      </div>
      <PickerFooter
        layout={layout}
        values={target.options}
        warning={targetAgent.warning}
        action={
          onOpenNativeCli && agent.unavailableReason === "" ? (
            <Hint label={tr("Start the original {0} CLI in a separate terminal", agent.title)}>
              <Button
                variant="ghost"
                size="xs"
                className="text-muted-foreground hover:text-foreground"
                onClick={() => {
                  onClose();
                  onOpenNativeCli(agent);
                }}
              >
                <SquareTerminalIcon />{tr("Original CLI")}</Button>
            </Hint>
          ) : undefined
        }
        onChange={setOption}
      />
    </div>
  );
}
