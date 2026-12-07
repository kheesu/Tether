import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { ContextUsageSchema } from "@tether/proto/node/v1/session";

import { formatTelemetry } from "./TelemetryBar";

describe("formatTelemetry", () => {
  it("computes cache hit rate from total input tokens", () => {
    const parts = formatTelemetry(
      create(ContextUsageSchema, {
        totalInputTokens: 100_000n,
        cacheReadTokens: 82_000n,
        cacheWriteTokens: 3_000n,
      }),
    );
    expect(parts.cacheHitPct).toBe("CH 82%");
  });

  it("normalizes legacy uncached-only input totals where cacheReadTokens > totalInputTokens", () => {
    const parts = formatTelemetry(
      create(ContextUsageSchema, {
        totalInputTokens: 3_000_000n,
        cacheReadTokens: 97_000_000n,
      }),
    );
    expect(parts.cacheHitPct).toBe("CH 97%");
  });
});
