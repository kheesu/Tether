// Hand-written catalogs shaped like what the node probes from the real CLIs
// (Claude Code 2.1.321, Codex 0.172.0, OpenCode 2.0.20), for tests and development.

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";

import {
  AgentModelSchema,
  AgentOptionSchema,
  AgentSchema,
  ModeLevel,
  OptionRole,
  type Agent,
} from "@tether/proto/node/v1/agent";

type ModelInit = MessageInitShape<typeof AgentModelSchema>;
type OptionInit = MessageInitShape<typeof AgentOptionSchema>;

const CATALOG_TIME = timestampFromMs(Date.UTC(2026, 10, 29, 8));

const effortTitles: Record<string, string> = {
  none: "None",
  minimal: "Minimal",
  low: "Low",
  medium: "Medium",
  high: "High",
  xhigh: "Extra high",
  max: "Max",
  ultra: "Ultra",
};

function effort(id: string, levels: string[], defaultValue: string): OptionInit {
  const choices: NonNullable<OptionInit["choices"]> = levels.map((l) => ({ id: l, title: effortTitles[l] ?? l }));
  if (defaultValue === "default") choices.push({ id: "default", title: "Default", description: "跟随 Claude Code 设置" });
  return { id, title: "思考力度", role: OptionRole.REASONING, choices, defaultValue };
}

const claudeLevels = ["low", "medium", "high", "xhigh", "max"];
const claudeFast: OptionInit = { id: "fast", title: "Fast", role: OptionRole.SPEED, defaultValue: "false" };
const claudeUltracode: OptionInit = {
  id: "ultracode",
  title: "Ultracode",
  description: "xhigh 力度 + 多智能体工作流编排",
  defaultValue: "false",
};
const claudeThinking: OptionInit = {
  id: "thinking",
  title: "Thinking",
  role: OptionRole.THINKING,
  defaultValue: "true",
  restarts: true,
};

function claudeModel(
  id: string,
  title: string,
  description: string,
  traits: { effort?: string; fast?: boolean; thinkingOff?: boolean; resolved?: string },
): ModelInit {
  const options: OptionInit[] = [];
  if (traits.effort) options.push(effort("effort", claudeLevels, traits.effort), claudeUltracode);
  if (traits.fast) options.push(claudeFast);
  if (traits.thinkingOff) options.push(claudeThinking);
  return { id, title, description, resolved: traits.resolved ?? "", options };
}

export const claude: Agent = create(AgentSchema, {
  id: "claude",
  title: "Claude Code",
  version: "2.1.321",
  defaultModel: "default",
  defaultMode: "default",
  supportsPlan: true,
  customModels: true,
  catalogTime: CATALOG_TIME,
  models: [
    claudeModel("default", "Default · Opus 5.5", "Use the default model (currently Opus 5.5) · $4/$20 per Mtok", {
      effort: "xhigh",
      fast: true,
      resolved: "claude-opus-5-5",
    }),
    claudeModel("claude-fable-5-2[1m]", "Fable 5.2", "最新 Fable：最强长周期推理 / Agent", {
      effort: "xhigh",
      fast: true,
      resolved: "claude-fable-5-2",
    }),
    claudeModel("claude-fable-5-1[1m]", "Fable 5.1", "Fable 5.1", { effort: "default", resolved: "claude-fable-5-1" }),
    claudeModel("claude-fable-5[1m]", "Fable 5", "Fable 5", { effort: "default", resolved: "claude-fable-5" }),
    claudeModel("claude-opus-5-5[1m]", "Opus 5.5", "默认主力模型", {
      effort: "xhigh",
      fast: true,
      resolved: "claude-opus-5-5",
    }),
    claudeModel("claude-opus-5[1m]", "Opus 5", "Opus 5", {
      effort: "default",
      fast: true,
      thinkingOff: true,
      resolved: "claude-opus-5",
    }),
    claudeModel("claude-opus-4-8[1m]", "Opus 4.8", "Opus 4.8", {
      effort: "default",
      fast: true,
      thinkingOff: true,
      resolved: "claude-opus-4-8",
    }),
    claudeModel("claude-sonnet-5-5[1m]", "Sonnet 5.5", "快速高性能模型", { effort: "default", resolved: "claude-sonnet-5-5" }),
    claudeModel("claude-haiku-4-5-20251001", "Haiku 4.5", "快速轻量模型", { thinkingOff: true }),
    claudeModel("gemini-4-carbon", "gemini-4-carbon", "Custom model", { effort: "default", thinkingOff: true }),
  ],
  modes: [
    { id: "default", title: "逐项询问", description: "改动文件和运行命令前都先问你", level: ModeLevel.ASK },
    { id: "acceptEdits", title: "自动接受编辑", description: "直接改文件，其它操作先问你", level: ModeLevel.ACCEPT_EDITS },
    { id: "auto", title: "自动审批", description: "由审查模型判断是否放行", level: ModeLevel.AUTO },
    { id: "dontAsk", title: "不询问（未授权即拒绝）", description: "没预先允许的操作一律拒绝", level: ModeLevel.READ_ONLY },
    { id: "bypassPermissions", title: "完全放行", description: "什么都不问", level: ModeLevel.FULL_ACCESS },
  ],
});

const codexLevels = ["low", "medium", "high", "xhigh", "max", "ultra"];

function codexModel(
  id: string,
  title: string,
  traits: { effort: string; levels?: string[]; tier?: string; upgrade?: string; description?: string },
): ModelInit {
  return {
    id,
    title,
    description: traits.description ?? "",
    upgrade: traits.upgrade ?? "",
    options: [
      effort("reasoningEffort", traits.levels ?? codexLevels, traits.effort),
      {
        id: "serviceTier",
        title: "速度",
        role: OptionRole.SPEED,
        choices: [
          { id: "default", title: "Standard" },
          { id: "priority", title: "Fast", description: "2x speed, increased usage" },
        ],
        defaultValue: traits.tier ?? "default",
      },
    ],
  };
}

export const codex: Agent = create(AgentSchema, {
  id: "codex",
  title: "Codex",
  version: "0.172.0",
  defaultModel: "gpt-6.2-sol",
  defaultMode: "default",
  supportsPlan: true,
  warning: "Codex 未登录：在终端运行 codex login",
  catalogTime: CATALOG_TIME,
  models: [
    codexModel("gpt-6.2-sol", "GPT-6.2-Sol", { effort: "low" }),
    codexModel("gpt-6.2-astra", "GPT-6.2-Astra", { effort: "low", description: "Our most capable model" }),
    codexModel("gpt-6.1-terra", "GPT-6.1 Terra", { effort: "low" }),
    codexModel("gpt-6.1-sol", "GPT-6.1-Sol", { effort: "low" }),
    codexModel("gpt-6-astra", "GPT-6-Astra", { effort: "low" }),
    codexModel("gpt-6-sol", "GPT-6-Sol", { effort: "medium", tier: "priority" }),
    codexModel("gpt-6-luna", "GPT-6-Luna", { effort: "medium", levels: codexLevels.slice(0, 5), tier: "priority" }),
    codexModel("gpt-5.6-sol", "GPT-5.6-Sol", { effort: "low", upgrade: "gpt-6-sol" }),
    codexModel("gpt-5.6-terra", "GPT-5.6-Terra", { effort: "medium", upgrade: "gpt-6-sol" }),
    codexModel("gpt-5.6-luna", "GPT-5.6-Luna", { effort: "medium", levels: codexLevels.slice(0, 5), upgrade: "gpt-6-luna" }),
    codexModel("gpt-5.5", "GPT-5.5", { effort: "medium", levels: codexLevels.slice(0, 4), upgrade: "gpt-6-sol" }),
    { id: "gpt-daybreak-blue-latest", title: "Daybreak Blue", hidden: true },
    { id: "gpt-daybreak-red-latest", title: "Daybreak Red", hidden: true },
    { id: "codex-auto-review", title: "Codex Auto Review", hidden: true },
  ],
  modes: [
    { id: "read-only", title: "逐项询问（只读沙箱）", level: ModeLevel.ASK },
    { id: "default", title: "工作区内自动", level: ModeLevel.ACCEPT_EDITS },
    { id: "auto", title: "自动审批", level: ModeLevel.AUTO },
    { id: "full-access", title: "完全放行", level: ModeLevel.FULL_ACCESS },
  ],
});

const opencodeEffort = (): OptionInit => ({
  id: "effort",
  title: "Effort",
  role: OptionRole.REASONING,
  choices: ["none", "low", "high", "max", "default"].map((id) => ({ id, title: id })),
  defaultValue: "default",
});

export const opencode: Agent = create(AgentSchema, {
  id: "opencode",
  title: "OpenCode",
  version: "2.0.20",
  defaultModel: "anthropic/claude-opus-5-5",
  defaultMode: "build",
  catalogTime: CATALOG_TIME,
  models: [
    { id: "anthropic/claude-opus-5-5", title: "Anthropic/Claude Opus 5.5", options: [opencodeEffort()] },
    { id: "openai/gpt-6.2-sol", title: "OpenAI/GPT-6.2-Sol", options: [opencodeEffort()] },
    { id: "opencode/big-pickle", title: "OpenCode Zen/Big Pickle", options: [opencodeEffort()] },
  ],
  modes: [
    { id: "opencode_claude", title: "opencode_claude" },
    { id: "build", title: "build" },
    { id: "plan", title: "plan" },
  ],
});

export const copilot: Agent = create(AgentSchema, {
  id: "copilot",
  title: "GitHub Copilot",
  unavailableReason: "没有安装 copilot（PATH 里找不到）",
});

export const agents: Agent[] = [claude, codex, opencode, copilot];
