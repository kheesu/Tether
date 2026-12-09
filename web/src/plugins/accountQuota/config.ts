import { isRecord } from "~/lib/safeStorage";
import { getBuiltinPluginConfig, updateBuiltinPluginConfig, useBuiltinPluginState } from "~/plugins/store";

export const ACCOUNT_QUOTA_BY_ACCOUNT_ID = "account-quota-by-account";
export const LEGACY_ACCOUNT_QUOTA_ID = "account-quota";

export interface AccountQuotaPluginConfig {
  /** Show sessions belonging to each account inside its panel. */
  showSessions: boolean;
  /**
   * When a CLI omits account identity (such as Antigravity) and has no
   * conflicting active reset windows, merge those machines into one account
   * per agent unless separated via machine overrides.
   */
  mergeUnidentifiedByAgent: boolean;
  /**
   * Explicit machine-to-account bindings keyed by `${nodeId}/${agent}`.
   * Value is the account group name/id (e.g. "Personal", "Work").
   */
  machineOverrides: Record<string, string>;
  /** Custom display labels keyed by `UnifiedAccount.identityKey`. */
  aliases: Record<string, string>;
}

export const DEFAULT_ACCOUNT_QUOTA_CONFIG: AccountQuotaPluginConfig = {
  showSessions: true,
  mergeUnidentifiedByAgent: true,
  machineOverrides: {},
  aliases: {},
};

function parseStringRecord(raw: unknown): Record<string, string> {
  if (!isRecord(raw)) return {};
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (typeof v === "string" && v.trim() !== "") out[k] = v.trim();
  }
  return out;
}

export function parseAccountQuotaConfig(raw: Record<string, unknown> | undefined): AccountQuotaPluginConfig {
  if (!raw) return DEFAULT_ACCOUNT_QUOTA_CONFIG;
  return {
    showSessions: typeof raw.showSessions === "boolean" ? raw.showSessions : DEFAULT_ACCOUNT_QUOTA_CONFIG.showSessions,
    mergeUnidentifiedByAgent:
      typeof raw.mergeUnidentifiedByAgent === "boolean"
        ? raw.mergeUnidentifiedByAgent
        : DEFAULT_ACCOUNT_QUOTA_CONFIG.mergeUnidentifiedByAgent,
    machineOverrides: parseStringRecord(raw.machineOverrides),
    aliases: parseStringRecord(raw.aliases),
  };
}

export function getAccountQuotaConfig(): AccountQuotaPluginConfig {
  return parseAccountQuotaConfig(getBuiltinPluginConfig(ACCOUNT_QUOTA_BY_ACCOUNT_ID));
}

export function useAccountQuotaConfig(): AccountQuotaPluginConfig {
  const state = useBuiltinPluginState();
  return parseAccountQuotaConfig(state.config[ACCOUNT_QUOTA_BY_ACCOUNT_ID]);
}

export function updateAccountQuotaConfig(patch: Partial<AccountQuotaPluginConfig>) {
  updateBuiltinPluginConfig(ACCOUNT_QUOTA_BY_ACCOUNT_ID, patch);
}

export function machineOverrideKey(nodeId: string, agent: string): string {
  return `${nodeId}/${agent}`;
}
