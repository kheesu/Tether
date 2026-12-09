import type { ComponentType } from "react";

import {
  SidebarRateLimits,
  StatusBarRateLimits,
  UsageRateLimitsSection,
} from "~/components/usage/RateLimits";
import { tr } from "~/lib/i18n";

import {
  UnifiedSidebarRateLimits,
  UnifiedStatusBarRateLimits,
  UnifiedUsageAccountsSection,
} from "./accountQuota/AccountQuotaPlugin";
import { AccountQuotaSettingsPanel } from "./accountQuota/AccountQuotaSettings";
import { ACCOUNT_QUOTA_BY_ACCOUNT_ID, LEGACY_ACCOUNT_QUOTA_ID } from "./accountQuota/config";
import {
  resolvePluginEnabled,
  setBuiltinPluginEnabled,
  useBuiltinPluginState,
  type BuiltinPluginState,
} from "./store";

export type BuiltinPluginSlot = "account-quota";

export interface AccountQuotaSurfaces {
  SidebarSlot: ComponentType;
  StatusBarSlot: ComponentType;
  UsageSection: ComponentType;
}

export interface BuiltinPlugin {
  id: string;
  title: string;
  description: string;
  version: string;
  slot: BuiltinPluginSlot;
  /** Plugins sharing an exclusive group automatically swap when another is enabled. */
  exclusiveGroup?: string;
  defaultEnabled: boolean;
  badges?: string[];
  surfaces: AccountQuotaSurfaces;
  SettingsPanel?: ComponentType;
}

/**
 * Built-in UI plugins managed in Settings → Plugins.
 * Keeping the original per-machine quota view registered as-is lets users
 * switch cleanly between it and the machine-independent account plugin.
 */
export const BUILTIN_PLUGINS: readonly BuiltinPlugin[] = [
  {
    id: LEGACY_ACCOUNT_QUOTA_ID,
    title: tr("Account quota"),
    description: tr("Displays rate-limit quota reported by each connected machine's signed-in agents."),
    version: "1.0.0",
    slot: "account-quota",
    exclusiveGroup: "account-quota",
    defaultEnabled: true,
    badges: [tr("Quota"), tr("Built-in")],
    surfaces: {
      SidebarSlot: SidebarRateLimits,
      StatusBarSlot: StatusBarRateLimits,
      UsageSection: UsageRateLimitsSection,
    },
  },
  {
    id: ACCOUNT_QUOTA_BY_ACCOUNT_ID,
    title: tr("Account quota (by account)"),
    description: tr("Displays one machine-independent panel per account across all machines, matching sessions to their account."),
    version: "1.0.0",
    slot: "account-quota",
    exclusiveGroup: "account-quota",
    defaultEnabled: false,
    badges: [tr("Quota"), tr("Built-in")],
    surfaces: {
      SidebarSlot: UnifiedSidebarRateLimits,
      StatusBarSlot: UnifiedStatusBarRateLimits,
      UsageSection: UnifiedUsageAccountsSection,
    },
    SettingsPanel: AccountQuotaSettingsPanel,
  },
];

export function isPluginActive(state: BuiltinPluginState, plugin: BuiltinPlugin): boolean {
  return resolvePluginEnabled(state, plugin.id, plugin.defaultEnabled);
}

export function toggleBuiltinPlugin(plugin: BuiltinPlugin, enabled: boolean) {
  const peers = plugin.exclusiveGroup
    ? BUILTIN_PLUGINS.filter((p) => p.exclusiveGroup === plugin.exclusiveGroup)
    : [];
  setBuiltinPluginEnabled(plugin.id, enabled, plugin.defaultEnabled, peers);
}

export function useActiveSlotPlugin(slot: BuiltinPluginSlot): BuiltinPlugin | undefined {
  const state = useBuiltinPluginState();
  return BUILTIN_PLUGINS.find((p) => p.slot === slot && isPluginActive(state, p));
}
