"use client";

import { useEffect, useState } from "react";
import { create } from "zustand";

import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Button } from "~/components/ui/button";
import { tr } from "~/lib/i18n";

export interface ConfirmOption {
  label: string;
  description?: string;
  defaultChecked?: boolean;
}

export interface ConfirmRequest {
  title: string;
  description?: string;
  /** The confirming button's label, e.g. "删除". */
  action: string;
  destructive?: boolean;
  option?: ConfirmOption;
}

export interface ConfirmOutcome {
  confirmed: boolean;
  checked: boolean;
}

interface Pending extends ConfirmRequest {
  resolve: (outcome: ConfirmOutcome) => void;
}

const useConfirmStore = create<{ pending: Pending | undefined }>(() => ({ pending: undefined }));

/** Asks in a dialog; true once the person confirmed. A second question answers the first with false. */
export async function confirm(request: ConfirmRequest): Promise<boolean> {
  return (await confirmWithOption(request)).confirmed;
}

/** Asks in a dialog with an optional checkbox choice (e.g. clean up git worktree). */
export function confirmWithOption(request: ConfirmRequest): Promise<ConfirmOutcome> {
  return new Promise((resolve) => {
    useConfirmStore.getState().pending?.resolve({ confirmed: false, checked: false });
    useConfirmStore.setState({ pending: { ...request, resolve } });
  });
}

function answer(confirmed: boolean, checked: boolean) {
  useConfirmStore.getState().pending?.resolve({ confirmed, checked });
  useConfirmStore.setState({ pending: undefined });
}

/** Where confirm's dialogs show; mounted once by the root component. */
export function ConfirmHost() {
  const pending = useConfirmStore((s) => s.pending);
  const [checked, setChecked] = useState(false);

  useEffect(() => {
    setChecked(pending?.option?.defaultChecked ?? false);
  }, [pending]);

  return (
    <AlertDialog open={pending !== undefined} onOpenChange={(open) => !open && answer(false, false)}>
      {pending && (
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending.title}</AlertDialogTitle>
            {pending.description && <AlertDialogDescription>{pending.description}</AlertDialogDescription>}
            {pending.option && (
              <label className="mt-2 flex cursor-pointer items-start gap-2.5 rounded-xl border border-border bg-muted/45 px-3 py-2.5 text-left text-xs transition-colors hover:bg-muted/70">
                <input
                  type="checkbox"
                  checked={checked}
                  onChange={(e) => setChecked(e.target.checked)}
                  className="mt-0.5 size-4 shrink-0 accent-primary"
                />
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span className="font-medium text-foreground">{pending.option.label}</span>
                  {pending.option.description && (
                    <span className="text-muted-foreground">{pending.option.description}</span>
                  )}
                </span>
              </label>
            )}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="ghost" />}>{tr("Cancel")}</AlertDialogClose>
            <Button variant={pending.destructive ? "destructive" : "default"} onClick={() => answer(true, checked)}>
              {pending.action}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      )}
    </AlertDialog>
  );
}
