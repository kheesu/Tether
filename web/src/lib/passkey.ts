import { tr } from "~/lib/i18n";
/** An IP address as the URL gives its host: dotted IPv4, or IPv6 in brackets. */
function ipLiteral(hostname: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(hostname) || hostname.startsWith("[");
}

/**
 * Passkeys need a secure context: https, or http on localhost. WebAuthn takes
 * no IP address as the site, so 127.0.0.1 has to be opened as localhost and
 * a LAN address through a name.
 */
export function passkeyBlocker(): string | undefined {
  const { hostname, port, protocol } = window.location;
  if (hostname === "127.0.0.1" || hostname === "[::1]") {
    return tr("A passkey can't be bound to an IP address; open {0}//localhost{1} instead.", protocol, port ? `:${port}` : "");
  }
  if (ipLiteral(hostname)) return tr("A passkey can't be bound to an IP address; open it through a domain name (such as a Tailscale MagicDNS name).");
  if (!window.isSecureContext) return tr("Passkeys need an https connection (http://localhost works on this machine).");
  if (!("PublicKeyCredential" in window)) return tr("This browser doesn't support passkeys.");
  // The JSON helpers came with Safari 18.4 and Chrome 132.
  if (
    typeof PublicKeyCredential.parseCreationOptionsFromJSON !== "function" ||
    typeof PublicKeyCredential.parseRequestOptionsFromJSON !== "function" ||
    typeof PublicKeyCredential.prototype.toJSON !== "function"
  ) {
    return tr("This browser version is too old for passkeys. Update to Safari 18.4, Chrome 132 or newer.");
  }
  return undefined;
}

/** Creates a passkey from the hub's options and returns the credential as JSON. */
export async function createPasskey(optionsJSON: string): Promise<string> {
  const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(JSON.parse(optionsJSON));
  const credential = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
  if (!credential) throw new Error(tr("No passkey was created"));
  return JSON.stringify(credential.toJSON());
}

/** Signs the hub's challenge with a passkey and returns the assertion as JSON. */
export async function assertPasskey(optionsJSON: string): Promise<string> {
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(JSON.parse(optionsJSON));
  const credential = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!credential) throw new Error(tr("No passkey was chosen"));
  return JSON.stringify(credential.toJSON());
}

/** A name for this browser the owner recognizes, like "Chrome · macOS". */
export function guessDeviceTitle(): string {
  const ua = navigator.userAgent;
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Chrome\//.test(ua)
      ? "Chrome"
      : /Firefox\//.test(ua)
        ? "Firefox"
        : /Safari\//.test(ua)
          ? "Safari"
          : tr("Browser");
  const os = /iPhone|iPad/.test(ua)
    ? "iOS"
    : /Android/.test(ua)
      ? "Android"
      : /Mac OS X/.test(ua)
        ? "macOS"
        : /Windows/.test(ua)
          ? "Windows"
          : /Linux/.test(ua)
            ? "Linux"
            : "";
  return os ? `${browser} · ${os}` : browser;
}
