import { useActiveSlotPlugin } from "./registry";

export type QuotaSurface = "sidebar" | "statusBar" | "usage";

/** Renders the currently enabled Account Quota plugin for the given UI surface. */
export function AccountQuotaSlot({ surface }: { surface: QuotaSurface }) {
  const plugin = useActiveSlotPlugin("account-quota");
  if (!plugin) return null;

  switch (surface) {
    case "sidebar":
      return <plugin.surfaces.SidebarSlot />;
    case "statusBar":
      return <plugin.surfaces.StatusBarSlot />;
    case "usage":
      return <plugin.surfaces.UsageSection />;
  }
}
