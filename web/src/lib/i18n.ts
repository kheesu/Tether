// The client's text is written in English in the code, as tr("…"); Chinese
// comes from locales/zh.ts. The language is read once at start (switching
// reloads the page), so tr() also works at module level.
//
// scripts/i18n/web.mjs wraps new hard-coded Chinese text (from upstream) and
// regenerates locales/zh.ts.

import { createElement, Fragment, type ReactNode } from "react";

import zh from "~/locales/zh";

export type Language = "en" | "zh";

export const LANGUAGES: { value: Language; label: string }[] = [
  { value: "en", label: "English" },
  { value: "zh", label: "中文" },
];

// The device settings' key (lib/settings.ts); read here directly so this
// module needs nothing else at start.
const SETTINGS_KEY = "trizano:settings:v1";

function stored(): Language | undefined {
  try {
    const raw: unknown = JSON.parse(globalThis.localStorage?.getItem(SETTINGS_KEY) ?? "{}");
    const v = raw && typeof raw === "object" ? (raw as { language?: unknown }).language : undefined;
    return v === "en" || v === "zh" ? v : undefined;
  } catch {
    return undefined;
  }
}

/** Tests were written against the Chinese text, so they run in Chinese. */
export const language: Language = stored() ?? (import.meta.env?.MODE === "test" ? "zh" : "en");

/** The BCP 47 tag for Intl and <html lang>. */
export const locale = language === "zh" ? "zh-CN" : "en-US";

if (typeof document !== "undefined" && document.documentElement) document.documentElement.lang = locale;

function lookup(text: string): string {
  return language === "zh" ? (zh[text] ?? text) : text;
}

/** The text in the current language, with {0}, {1}… replaced by args. */
export function tr(text: string, ...args: unknown[]): string {
  const s = lookup(text);
  return args.length ? s.replace(/\{(\d+)\}/g, (m, i: string) => (Number(i) < args.length ? String(args[Number(i)]) : m)) : s;
}

/** Like tr, for JSX: the args may be React nodes. */
export function trx(text: string, ...args: ReactNode[]): ReactNode {
  const parts: ReactNode[] = [];
  let at = 0;
  const s = lookup(text);
  for (const m of s.matchAll(/\{(\d+)\}/g)) {
    const i = Number(m[1]);
    if (i >= args.length) continue;
    parts.push(s.slice(at, m.index), args[i]);
    at = m.index + m[0].length;
  }
  parts.push(s.slice(at));
  return createElement(Fragment, null, ...parts);
}
