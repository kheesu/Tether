import { Code, ConnectError } from "@connectrpc/connect";
import { create } from "zustand";

import type { Device } from "@tether/proto/hub/v1/auth";

import { hub } from "~/rpc/client";

interface AuthState {
  /** The signed-in device; null when signed out, undefined until known. */
  me: Device | null | undefined;
  /** Why the sign-in could not be checked, e.g. the hub is unreachable. */
  error?: string;
  /**
   * Counts the hubs the desktop client moved to while signed in, so the sync
   * starts over against the new one even when the device name is the same.
   */
  connection: number;
}

export const useAuth = create<AuthState>(() => ({ me: undefined, connection: 0 }));

/** Asks the hub which device this browser is signed in as. */
export async function checkSignIn() {
  useAuth.setState({ error: undefined });
  try {
    const { device } = await hub.auth.me({});
    useAuth.setState({ me: device! });
  } catch (err) {
    const e = ConnectError.from(err);
    if (e.code !== Code.Unauthenticated) useAuth.setState({ error: e.rawMessage });
  }
}

/** Signs in as device on the hub the desktop proxy now points at, restarting the sync. */
export function signedInAt(device: Device) {
  useAuth.setState((s) => ({ me: device, error: undefined, connection: s.connection + 1 }));
}
