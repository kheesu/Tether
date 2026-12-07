import { create } from "@bufbuild/protobuf";
import { describe, expect, it, vi } from "vitest";

import { GetUsageSummaryResponseSchema } from "@tether/proto/hub/v1/usage";

vi.mock("~/rpc/client", () => ({ hub: {} }));

import { barPercent, csvCell, customPricesOf, usageCsvName, usageToCsv, type EditablePrice } from "./UsageView";

describe("usageToCsv", () => {
  it("serializes agent, model, node and daily buckets to valid CSV", () => {
    const csv = usageToCsv(
      create(GetUsageSummaryResponseSchema, {
        byAgent: [
          {
            key: "claude",
            label: "Claude Code",
            turns: 4n,
            inputTokens: 10000n,
            outputTokens: 2000n,
            cacheReadTokens: 8000n,
            cacheWriteTokens: 500n,
            avgTokensPerSec: 65.4,
            costUsd: 0.123456,
          },
        ],
        byDay: [
          {
            date: "2026-11-29",
            turns: 4n,
            inputTokens: 10000n,
            outputTokens: 2000n,
            cacheReadTokens: 8000n,
            costUsd: 0.123456,
          },
        ],
      }),
    );
    expect(csv).toContain("agent,claude,Claude Code,4,10000,2000,8000,500,65.4,0.123456");
    expect(csv).toContain("day,2026-11-29,2026-11-29,4,10000,2000,8000,0,,0.123456");
  });
});

describe("csvCell", () => {
  it("quotes fields holding quotes, commas, CR or LF", () => {
    expect(csvCell("plain")).toBe("plain");
    expect(csvCell('say "hi"')).toBe('"say ""hi"""');
    expect(csvCell("a,b")).toBe('"a,b"');
    expect(csvCell("line\r")).toBe('"line\r"');
    expect(csvCell("two\nlines")).toBe('"two\nlines"');
  });

  it("defuses text a spreadsheet would run as a formula but keeps numbers", () => {
    expect(csvCell("=HYPERLINK(1)")).toBe("'=HYPERLINK(1)");
    expect(csvCell("+cmd")).toBe("'+cmd");
    expect(csvCell("-2+3+cmd|' /C calc'!A0")).toBe("'-2+3+cmd|' /C calc'!A0");
    expect(csvCell("@SUM(A1)")).toBe("'@SUM(A1)");
    expect(csvCell("\tx")).toBe("'\tx");
    expect(csvCell("=a,b")).toBe('"\'=a,b"');
    expect(csvCell("-1.5")).toBe("-1.5");
    expect(csvCell(-3)).toBe("-3");
    expect(csvCell(42n)).toBe("42");
  });
});

describe("usageCsvName", () => {
  it("dates the file in the local time zone", () => {
    // 00:30 local on 1 Dec is still 30 Nov in UTC for zones east of UTC.
    expect(usageCsvName("7d", new Date(2026, 11, 1, 0, 30))).toBe("tether-usage-7d-2026-12-01.csv");
    expect(usageCsvName("all", new Date(2026, 0, 9, 23, 59))).toBe("tether-usage-all-2026-01-09.csv");
  });
});

describe("barPercent", () => {
  it("draws no bar for no activity and a floor for a little", () => {
    expect(barPercent(0, 10, 8)).toBe(0);
    expect(barPercent(0.1, 10, 8)).toBe(8);
    expect(barPercent(5, 10, 8)).toBe(50);
    expect(barPercent(10, 10, 8)).toBe(100);
  });
});

describe("customPricesOf", () => {
  const row = (p: Partial<EditablePrice>): EditablePrice => ({
    modelPattern: "gpt-5",
    inputPerMillion: "1",
    outputPerMillion: "2",
    cacheReadPerMillion: "0.1",
    cacheWritePerMillion: "",
    ...p,
  });

  it("parses rows, treats blank prices as free and lets the last duplicate win", () => {
    expect(customPricesOf([row({}), row({ modelPattern: " GPT-5 ", inputPerMillion: "3" }), row({ modelPattern: " " })])).toEqual({
      prices: [
        {
          modelPattern: "GPT-5",
          inputPerMillion: 3,
          outputPerMillion: 2,
          cacheReadPerMillion: 0.1,
          cacheWritePerMillion: 0,
          custom: true,
        },
      ],
    });
  });

  it("rejects negative or malformed prices", () => {
    expect(customPricesOf([row({ outputPerMillion: "-1.5" })])).toEqual({ invalid: "gpt-5" });
    expect(customPricesOf([row({ modelPattern: "o3", cacheReadPerMillion: "abc" })])).toEqual({ invalid: "o3" });
  });
});
