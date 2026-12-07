import { ChevronLeftIcon, XIcon, type LucideIcon } from "lucide-react";
import { createContext, use, type ComponentProps, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { PANES } from "~/components/panes/registry";
import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { cn } from "~/lib/utils";
import { panes, type PaneKind } from "~/state/panes";
import { tr } from "~/lib/i18n";

/**
 * Where PaneArea shows a pane: as a tab of a column beside the chat or of
 * one over it, the tab shown or one kept out of sight, with the column
 * header's place for the shown pane's actions; or alone in a sheet with a way back.
 */
export type PanePlacement =
  | { mode: "columns" | "overlay"; active: boolean; actions: HTMLElement | null }
  | { mode: "sheet"; onBack: () => void };

export const PanePlacementContext = createContext<PanePlacement>({ mode: "columns", active: true, actions: null });

/** A 28px icon button for pane headers and toolbars. */
export function PaneButton({
  icon: Icon,
  label,
  className,
  ...props
}: { icon: LucideIcon; label: string } & ComponentProps<typeof Button>) {
  return (
    <Hint label={label} side="bottom">
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={label}
        className={cn("size-7 shrink-0 rounded-lg text-subtle hover:bg-accent hover:text-foreground sm:size-7 [&_svg]:size-4", className)}
        {...props}
      >
        <Icon />
      </Button>
    </Hint>
  );
}

/**
 * What every pane draws. In a column, the column's header carries the pane's
 * tab, so the pane puts its actions there, beside it, and its own tabs (open
 * files, terminals) in a row of their own under it; then an optional toolbar
 * row and the content, flat on the page. In a phone's sheet it draws a header
 * of its own with a way back, the title or tabs, the actions and close.
 */
export function PaneFrame(p: {
  scope: string;
  kind: PaneKind;
  title?: ReactNode;
  tabs?: ReactNode;
  actions?: ReactNode;
  toolbar?: ReactNode;
  children: ReactNode;
}) {
  const placement = use(PanePlacementContext);
  const title = PANES[p.kind].title;
  const body = (
    <>
      {p.toolbar}
      <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">{p.children}</div>
    </>
  );

  if (placement.mode !== "sheet") {
    return (
      <section aria-label={title} data-pane={p.kind} className="flex min-h-0 min-w-0 flex-1 flex-col bg-background">
        {placement.active &&
          placement.actions &&
          p.actions &&
          createPortal(<div className="flex min-w-0 items-center justify-end gap-1 overflow-x-clip">{p.actions}</div>, placement.actions)}
        {p.tabs && <div className="hairline-b flex h-9 shrink-0 items-center border-divider border-b ps-1.5 pe-1">{p.tabs}</div>}
        {body}
      </section>
    );
  }

  // A sheet shows one pane: closing it goes back to the chat, not on to the next.
  const close = () => {
    panes.close(p.scope, p.kind);
    placement.onBack();
  };
  return (
    <section aria-label={title} data-pane={p.kind} className="flex min-h-0 min-w-0 flex-1 flex-col bg-background">
      <header className="hairline-b flex h-(--pane-header-height) shrink-0 items-center gap-1 border-divider border-b ps-3 pe-2">
        <PaneButton icon={ChevronLeftIcon} label={tr("Back")} className="-ms-1.5" onClick={placement.onBack} />
        {/* Whatever a pane puts here gives way before its actions do. */}
        {p.tabs ? (
          <div className="flex min-w-0 flex-1 items-center overflow-hidden">{p.tabs}</div>
        ) : (
          <h2 className="min-w-0 flex-1 truncate font-medium text-[15px]">{p.title ?? title}</h2>
        )}
        <div className="ms-auto flex min-w-0 items-center gap-1">
          {p.actions && <div className="flex min-w-0 items-center justify-end gap-1 overflow-x-clip">{p.actions}</div>}
          <PaneButton icon={XIcon} label={tr("Close pane")} onClick={close} />
        </div>
      </header>
      {body}
    </section>
  );
}
