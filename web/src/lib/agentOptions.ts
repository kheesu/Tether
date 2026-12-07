// What an agent offers a session besides model and mode, read only by
// AgentOption.role and whether an option has choices (no agent-specific code).

import { OptionRole, type Agent, type AgentModel, type AgentOption } from "@tether/proto/node/v1/agent";

export type OptionValues = Record<string, string>;

export function modelOf(agent: Agent, id: string): AgentModel | undefined {
  return agent.models.find((m) => m.id === id);
}

/** The model's options, then the agent's own. */
export function optionsOf(agent: Agent, modelId: string): AgentOption[] {
  return [...(modelOf(agent, modelId)?.options ?? []), ...agent.options];
}

export function valueOf(opt: AgentOption, values: OptionValues): string {
  return values[opt.id] ?? opt.defaultValue;
}

export function isBoolean(opt: AgentOption): boolean {
  return opt.choices.length === 0;
}

export function accepts(opt: AgentOption, value: string): boolean {
  return isBoolean(opt) ? value === "true" || value === "false" : opt.choices.some((c) => c.id === value);
}

/** Keeps the values the model still offers, as the node does when the model changes. */
export function pruneOptions(agent: Agent, modelId: string, values: OptionValues): OptionValues {
  const options = optionsOf(agent, modelId);
  return Object.fromEntries(
    Object.entries(values).filter(([id, value]) => options.some((o) => o.id === id && accepts(o, value))),
  );
}

/** What UpdateSession.options must carry to turn prev into next; a dropped key clears to "". */
export function optionChanges(prev: OptionValues, next: OptionValues): OptionValues {
  const changed = Object.entries(next).filter(([id, value]) => prev[id] !== value);
  const dropped = Object.keys(prev)
    .filter((id) => !(id in next))
    .map((id) => [id, ""]);
  return Object.fromEntries([...changed, ...dropped]);
}

/** "Claude Opus 5.5" → "Opus 5.5"; "Default · Opus 5.5" stays. */
export function shortModelTitle(m: AgentModel): string {
  return (m.title || m.id).replace(/^Claude\s+/, "");
}

export function reasoningOf(agent: Agent, modelId: string): AgentOption | undefined {
  return optionsOf(agent, modelId).find((o) => o.role === OptionRole.REASONING);
}

export function speedOf(agent: Agent, modelId: string): AgentOption | undefined {
  return optionsOf(agent, modelId).find((o) => o.role === OptionRole.SPEED);
}

export function choiceTitle(opt: AgentOption, value: string): string {
  return opt.choices.find((c) => c.id === value)?.title ?? value;
}

/** A speed option is fast when switched on, or set to any tier but "default". */
export function isFast(opt: AgentOption, value: string): boolean {
  return isBoolean(opt) ? value === "true" : value !== "default";
}

/** Where the picker shows each option of a model. */
export interface OptionLayout {
  reasoning: AgentOption | undefined; // the effort column
  speed: AgentOption | undefined; // the footer's segmented control
  menus: AgentOption[]; // other selects, under the effort levels
  toggles: AgentOption[]; // other switches, as footer toggles
  switches: AgentOption[]; // thinking on or off
}

export function layoutOf(options: AgentOption[]): OptionLayout {
  const reasoning = options.find((o) => o.role === OptionRole.REASONING);
  const speed = options.find((o) => o.role === OptionRole.SPEED);
  const rest = options.filter((o) => o !== reasoning && o !== speed);
  return {
    reasoning,
    speed,
    menus: rest.filter((o) => !isBoolean(o)),
    toggles: rest.filter((o) => isBoolean(o) && o.role !== OptionRole.THINKING),
    switches: rest.filter((o) => isBoolean(o) && o.role === OptionRole.THINKING),
  };
}
