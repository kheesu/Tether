import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { AuthService, PairingState, type Device, type SignIn } from "@trizano/proto/hub/v1/auth";

import {
  autoApproveStandalonePairing,
  bytesToBase64Url,
  desktopDeviceTitle,
  desktopPublicKeyBytes,
  desktopSignBytes,
  setDesktopHubAuth,
  startDesktopStandalone,
  type DesktopState,
} from "~/lib/desktop";
import { tr } from "~/lib/i18n";

// The desktop's own sign-in calls go without the app's sign-out-on-refusal: a
// refusal while it starts or switches hubs is an answer for these flows, not a
// reason to swap the app for the sign-in page halfway through.
const auth = createClient(AuthService, createConnectTransport({ baseUrl: window.location.origin }));

/** A sign-in the desktop proxy keeps, with its state after keeping it. */
export interface DesktopSignedIn {
  state: DesktopState;
  device: Device;
}

async function keep(hubId: string, signIn: SignIn): Promise<DesktopSignedIn> {
  const state = await setDesktopHubAuth(hubId, signIn.token, signIn.device!.name);
  return { state, device: signIn.device! };
}

/** Signs into the currently proxied Hub using this desktop's P-256 DeviceKey. */
export async function desktopLoginWithDeviceKey(hubId: string, deviceName: string): Promise<DesktopSignedIn> {
  const start = await auth.startLogin({ credential: { case: "device", value: deviceName } });
  const challenge = start.proofRequest.case === "challenge" ? start.proofRequest.value : new Uint8Array();
  const msg = new TextEncoder().encode(`trizano-login-v1\n${start.login}\n${bytesToBase64Url(challenge)}`);
  const sig = await desktopSignBytes(msg);
  const { signIn } = await auth.finishLogin({ login: start.login, proof: { case: "signature", value: sig } });
  return keep(hubId, signIn!);
}

/** The device the proxied hub knows this desktop as; null when it asks for a sign-in. */
async function signedInDevice(): Promise<Device | null> {
  try {
    return (await auth.me({})).device!;
  } catch (err) {
    if (ConnectError.from(err).code === Code.Unauthenticated) return null;
    throw err;
  }
}

/** Signs in with the DeviceKey of an earlier pairing; null when the hub no longer takes it. */
async function signInAgain(hubId: string, deviceName: string): Promise<DesktopSignedIn | null> {
  try {
    return await desktopLoginWithDeviceKey(hubId, deviceName);
  } catch (err) {
    const code = ConnectError.from(err).code;
    if (code === Code.NotFound || code === Code.PermissionDenied) return null;
    throw err;
  }
}

/**
 * Signs into the remote hub the proxy points at: by its saved token, else by
 * the DeviceKey this desktop paired with before. Null means the device has to
 * pair; an unreachable hub throws.
 */
export async function connectDesktopHub(state: DesktopState): Promise<DesktopSignedIn | null> {
  const device = await signedInDevice();
  if (device) return { state, device };
  // The proxy falls back to the first hub as well when the active one is gone.
  const active = state.hubs.find((h) => h.id === state.activeId) ?? state.hubs[0]!;
  return active.deviceName ? signInAgain(active.id, active.deviceName) : null;
}

/** Throws when the hub the proxy points at does not answer; a refusal still counts as an answer. */
export async function probeDesktopHub(): Promise<void> {
  await signedInDevice();
}

/**
 * Starts the desktop-owned standalone local Hub (`127.0.0.1:<port>`) and
 * automatically authenticates (reusing saved token/DeviceKey, or running
 * one-time local admin-socket auto-approval on first setup).
 */
export async function bootAndConnectStandalone(opts?: {
  port?: number;
  listenAll?: boolean;
  deviceTitle?: string;
}): Promise<DesktopSignedIn> {
  const state = await startDesktopStandalone({ port: opts?.port, listenAll: opts?.listenAll });

  // 1. Existing persisted Bearer token may already be valid.
  const device = await signedInDevice();
  if (device) return { state, device };

  // 2. If already paired with this standalone Hub, re-sign in silently via DeviceKey.
  if (state.standalone.deviceName) {
    const again = await signInAgain("standalone", state.standalone.deviceName);
    if (again) return again;
  }

  // 3. First-time setup (or the device record was reset): pair with our P-256
  // DeviceKey and auto-approve via the local admin socket.
  const spki = await desktopPublicKeyBytes();
  const title = (opts?.deviceTitle ?? state.deviceTitle ?? desktopDeviceTitle()).trim() || tr("This desktop");
  const start = await auth.startPairing({ title, credential: { case: "deviceKey", value: spki } });
  const challenge = start.proofRequest.case === "challenge" ? start.proofRequest.value : new Uint8Array();
  const msg = new TextEncoder().encode(`trizano-pair-v1\n${start.pairing}\n${bytesToBase64Url(challenge)}`);
  const sig = await desktopSignBytes(msg);
  await auth.finishPairing({ pairing: start.pairing, proof: { case: "signature", value: sig } });
  await autoApproveStandalonePairing(start.code);

  const res = await auth.awaitPairing({ pairing: start.pairing });
  if (res.state !== PairingState.APPROVED) throw new Error(tr("The local endpoint didn't finish initializing; try again"));
  return keep("standalone", res.signIn!);
}
