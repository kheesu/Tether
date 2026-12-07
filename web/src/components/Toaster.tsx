import { XIcon } from "lucide-react";
import { createPortal } from "react-dom";

import { Button } from "~/components/ui/button";
import { cn } from "~/lib/utils";
import { dismissToast, useToastStore, type ToastTone } from "~/state/toast";
import { tr } from "~/lib/i18n";

const DOT: Record<ToastTone, string> = {
  info: "bg-info",
  success: "bg-success",
  warning: "bg-warning",
  error: "bg-destructive",
};

/**
 * Under the header's right end, as t3code places them: over the composer they
 * would hide the send button.
 * They render at the end of body above every layer, as dialogs, sheets and
 * the command palette portal there too and would cover them otherwise. The
 * container mounts only while toasts show: one added after a dialog opened is
 * not marked outside it, so clicking the toast leaves the dialog open.
 */
export function Toaster() {
  const toasts = useToastStore((s) => s.toasts);
  if (toasts.length === 0) return null;
  return createPortal(
    <div
      aria-live="polite"
      className="pointer-events-none fixed inset-x-4 top-[calc(env(safe-area-inset-top)+var(--workspace-topbar-height)+--spacing(2))] z-[100] mx-auto flex max-w-90 flex-col gap-2 sm:left-auto sm:w-80 md:right-(--toaster-right)"
    >
      {toasts.map((t) => (
        <div
          key={t.id}
          className="pointer-events-auto flex items-start gap-3 rounded-xl border border-border bg-popover px-4 py-3 text-popover-foreground shadow-lg/5"
          role="status"
        >
          <span className={cn("mt-1.5 size-2 shrink-0 rounded-full", DOT[t.tone])} />
          <div className="min-w-0 flex-1">
            <p className="font-medium text-sm">{t.title}</p>
            {t.description && <p className="mt-0.5 whitespace-pre-line break-words text-muted-foreground text-xs">{t.description}</p>}
            {t.actions.length > 1 && (
              <div className="mt-2 flex flex-wrap gap-1.5">
                {t.actions.map((a) => (
                  <ToastButton key={a.label} id={t.id} label={a.label} run={a.run} />
                ))}
              </div>
            )}
          </div>
          {t.actions.length === 1 && <ToastButton id={t.id} label={t.actions[0]!.label} run={t.actions[0]!.run} />}
          <button
            type="button"
            className="mt-0.5 text-muted-foreground hover:text-foreground"
            onClick={() => dismissToast(t.id)}
            aria-label={tr("Close")}
          >
            <XIcon className="size-3.5" />
          </button>
        </div>
      ))}
    </div>,
    document.body,
  );
}

function ToastButton({ id, label, run }: { id: number; label: string; run: () => void }) {
  return (
    <Button
      size="xs"
      variant="outline"
      onClick={() => {
        run();
        dismissToast(id);
      }}
    >
      {label}
    </Button>
  );
}
