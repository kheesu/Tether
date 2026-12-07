// How numbers, durations and times read across the app.

import { getSetting } from "./settings";
import { language, locale, tr } from "~/lib/i18n";

/** 8948 → "8,948"; from 10,000 on with one decimal: "22.5K", "1.2M" (Chinese: "22.5万", "80万"). */
export function formatTokens(n: number | bigint): string {
  const v = Number(n);
  if (v < 10_000) return v.toLocaleString("en-US");
  if (language === "zh") return `${+(v / 10_000).toFixed(1)}万`; // i18n-ignore
  return v.toLocaleString("en-US", { notation: "compact", maximumFractionDigits: 1 });
}

/** A share in 0..1 as "28.1%". */
export function formatPercent(share: number): string {
  return `${(share * 100).toFixed(1)}%`;
}

/** "12 s", "1 min 05 s", "1 h 02 min". */
export function formatElapsed(totalSeconds: number): string {
  const s = Math.floor(totalSeconds);
  const m = Math.floor(s / 60);
  const h = Math.floor(m / 60);
  if (h > 0) return tr("{0} h {1} min", h, pad(m % 60));
  if (m > 0) return tr("{0} min {1} s", m, pad(s % 60));
  return tr("{0} s", s);
}

/** Compact live timer: "42s", "1m 05s", "2m 14s", "1h 02m". */
export function formatLiveDuration(totalSeconds: number): string {
  const s = Math.max(0, Math.floor(totalSeconds));
  const m = Math.floor(s / 60);
  const h = Math.floor(m / 60);
  if (h > 0) return `${h}h ${pad(m % 60)}m`;
  if (m > 0) return `${m}m ${pad(s % 60)}s`;
  return `${s}s`;
}

const pad = (n: number) => String(n).padStart(2, "0");

/** The time of day as the device settings say, the date ("Nov 28") before it when not today. */
export function formatClock(date: Date, now = new Date()): string {
  const time = clockOf(date);
  return date.toDateString() === now.toDateString() ? time : `${shortDate(date, false)} ${time}`;
}

/** "Nov 28", "Nov 28, 2025" (Chinese: "11月28日", "2025年11月28日"). */
function shortDate(date: Date, withYear: boolean): string {
  return date.toLocaleDateString(locale, { month: language === "zh" ? "long" : "short", day: "numeric", ...(withYear ? { year: "numeric" } : {}) });
}

/** Relative time for reply footers: "just now", "3 min ago", "2 h ago", "4 d ago", then the date. */
export function formatRelativeTime(date: Date, now = new Date()): string {
  const diffSec = Math.floor((now.getTime() - date.getTime()) / 1000);
  if (diffSec < 60) return tr("just now");
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return tr("{0} min ago", mins);
  const hours = Math.floor(mins / 60);
  if (hours < 24) return tr("{0} h ago", hours);
  const days = Math.floor(hours / 24);
  if (days < 30) return tr("{0} d ago", days);
  return shortDate(date, date.getFullYear() !== now.getFullYear());
}

function clockOf(date: Date): string {
  switch (getSetting("timeFormat")) {
    case "system":
      return date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
    case "12h":
      return date.toLocaleTimeString(locale, { hour: "numeric", minute: "2-digit", hour12: true });
    case "24h":
      return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }
}

const UNITS = ["B", "KB", "MB", "GB", "TB"];

/** 512 → "512 B", 1536 → "1.5 KB". */
export function formatBytes(n: number | bigint): string {
  let v = Number(n);
  let unit = 0;
  while (v >= 1024 && unit < UNITS.length - 1) {
    v /= 1024;
    unit++;
  }
  return `${unit === 0 ? v : +v.toFixed(1)} ${UNITS[unit]}`;
}
