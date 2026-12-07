// The archive the sidebar offers to undo: the newest one, for UNDO_MS, in the
// footer's bar or by Mod+Z (after t3code's SidebarThreadUndoNotice, MIT
// License, see web/LICENSE-t3code). It only holds the offer; undoing it is
// SessionActions' unarchive.

import { create } from "zustand";

import type { Session } from "@tether/proto/node/v1/session";

export const UNDO_MS = 3_000;

export interface ArchiveUndo {
  nodeId: string;
  session: Session;
  /** Tells offers apart, so an older one's timer leaves a newer one be. */
  id: number;
}

export const useArchiveUndo = create<{ pending: ArchiveUndo | null }>(() => ({ pending: null }));

let seq = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
/** How many footers show the bar now. */
let surfaces = 0;

export const archiveUndo = {
  /** Offers to undo archiving session, in place of any older offer; false when no footer is on screen to show it. */
  offer(nodeId: string, session: Session): boolean {
    clearTimeout(timer);
    const id = ++seq;
    useArchiveUndo.setState({ pending: { nodeId, session, id } });
    timer = setTimeout(() => archiveUndo.expire(id), UNDO_MS);
    return surfaces > 0;
  },
  expire(id: number) {
    if (useArchiveUndo.getState().pending?.id === id) useArchiveUndo.setState({ pending: null });
  },
  /** Takes the pending offer away, so it is undone once. */
  take(): ArchiveUndo | null {
    clearTimeout(timer);
    const { pending } = useArchiveUndo.getState();
    useArchiveUndo.setState({ pending: null });
    return pending;
  },
  /** A footer on screen shows the offers until the returned function is called. */
  show(): () => void {
    surfaces++;
    return () => void surfaces--;
  },
};
