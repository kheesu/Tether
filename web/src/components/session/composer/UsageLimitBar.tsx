// Shown above the composer while the session's last turn failed on the
// agent account's usage limit, with when the limit resets.

import { GaugeIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { SessionState, type Session } from "@tether/proto/node/v1/session";

import { tr } from "~/lib/i18n";
import { formatResetsIn } from "~/lib/rateLimits";
import { timestampMs } from "@bufbuild/protobuf/wkt";

export function UsageLimitBar({ session }: { session: Session }) {
  const limit = session.state === SessionState.FAILED ? session.usageLimit : undefined;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!limit?.resetTime) return;
    const id = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(id);
  }, [limit?.resetTime]);
  if (!limit) return null;

  let text = tr("Usage limit reached");
  if (limit.resetTime) {
    const when = formatResetsIn(limit.resetTime, now);
    text =
      timestampMs(limit.resetTime) > now
        ? tr("Usage limit reached · resets in {0}", when)
        : tr("Usage limit reached · reset at {0}", when);
  }
  return (
    <div className="mb-1.5 flex items-center gap-1.5 text-[11px] text-warning-foreground" role="status">
      <GaugeIcon className="size-3.5 shrink-0" />
      <span>{text}</span>
    </div>
  );
}
