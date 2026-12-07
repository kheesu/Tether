// Adapted from t3code (MIT License, see web/LICENSE-t3code):
// apps/web/src/components/settings/SettingsSidebarNav.tsx.

import { SearchIcon } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";

import { Kbd } from "~/components/ui/kbd";
import { modalOpen } from "~/lib/keybindings";
import { cn, isComposing } from "~/lib/utils";

import { useOpenSettings } from "./navigation";
import { SECTION_GROUPS, SECTIONS, searchSettings, type SettingsEntry, type SettingsSectionId } from "./settingsIndex";
import { tr } from "~/lib/i18n";

const item =
  "flex h-8 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-sm text-sidebar-foreground/80 outline-none hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-ring data-[active]:bg-sidebar-selected data-[active]:text-sidebar-foreground [&_svg]:size-4 [&_svg]:shrink-0";
const groupTitle = "px-2.5 pt-4 pb-1 font-medium text-muted-foreground text-xs";

/** The pages by group, or, while searching, the matching rows by page. */
export function SettingsNav({ section }: { section: SettingsSectionId }) {
  const open = useOpenSettings();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const search = useRef<HTMLInputElement>(null);
  const results = query.trim() ? searchSettings(query) : undefined;

  // Captured before the sidebar's own "/" (under the dialog) sees it. Left alone while typing, with
  // ⌘/Ctrl (⌘/ lists the shortcuts), while the nav is hidden on a phone or under a dialog of its own.
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      const input = search.current!;
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || isComposing(e) || typing(e.target)) return;
      if (input.offsetParent === null || modalOpen(input)) return;
      e.preventDefault();
      e.stopPropagation();
      input.focus();
    };
    window.addEventListener("keydown", onKey, { capture: true });
    return () => window.removeEventListener("keydown", onKey, { capture: true });
  }, []);

  // The page follows the highlighted result; picking one then scrolls to its row.
  const previewed = results?.[active]?.section;
  useEffect(() => {
    if (previewed && previewed !== section) open(previewed);
  }, [previewed]);

  const pick = (e: SettingsEntry) => {
    setQuery("");
    open(e.section, e.id);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (!results?.length || isComposing(e.nativeEvent)) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => (i + (e.key === "ArrowDown" ? 1 : results.length - 1)) % results.length);
    } else if (e.key === "Enter") {
      pick(results[active]!);
    }
  };

  return (
    <aside className="flex w-64 shrink-0 flex-col border-divider border-r bg-sidebar max-md:hidden">
      <label className="mx-3 mt-3 flex h-9 shrink-0 items-center gap-2 rounded-lg border border-input bg-background px-2.5 text-sm">
        <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
        <input
          ref={search}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={onKeyDown}
          placeholder={tr("Search")}
          aria-label={tr("Search settings")}
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
        />
        <Kbd keys="/" />
      </label>
      <nav aria-label={tr("Settings")} className="min-h-0 flex-1 overflow-y-auto px-3 pb-3">
        {results ? (
          <Results query={query.trim()} results={results} active={active} onActive={setActive} onPick={pick} />
        ) : (
          SECTION_GROUPS.map((g, i) => (
            <div key={i} className={cn("flex flex-col gap-0.5", !g.title && "pt-3")}>
              {g.title && <h3 className={groupTitle}>{g.title}</h3>}
              {g.sections.map((s) => (
                <button
                  key={s.id}
                  type="button"
                  className={item}
                  data-active={s.id === section || undefined}
                  aria-current={s.id === section ? "page" : undefined}
                  onClick={() => open(s.id)}
                >
                  <s.icon />
                  {s.title}
                </button>
              ))}
            </div>
          ))
        )}
      </nav>
    </aside>
  );
}

function Results({
  query,
  results,
  active,
  onActive,
  onPick,
}: {
  query: string;
  results: SettingsEntry[];
  active: number;
  onActive: (i: number) => void;
  onPick: (e: SettingsEntry) => void;
}) {
  if (results.length === 0) return <p className="px-2 py-6 text-center text-muted-foreground text-xs">{tr("No matching settings")}</p>;
  return SECTIONS.filter((s) => results.some((r) => r.section === s.id)).map((s) => (
    <div key={s.id} className="flex flex-col gap-0.5">
      <h3 className={groupTitle}>{s.title}</h3>
      {results.map((r, i) =>
        r.section === s.id ? (
          <button
            key={r.id}
            type="button"
            className={item}
            data-active={i === active || undefined}
            onMouseMove={() => onActive(i)}
            onClick={() => onPick(r)}
          >
            <s.icon />
            <span className="truncate">
              <Highlight text={r.title} query={query} />
            </span>
          </button>
        ) : null,
      )}
    </div>
  ));
}

/** text with its first match of query in bold. */
function Highlight({ text, query }: { text: string; query: string }) {
  const at = text.toLowerCase().indexOf(query.toLowerCase());
  if (at === -1) return text;
  return (
    <>
      {text.slice(0, at)}
      <mark className="bg-transparent font-semibold text-foreground">{text.slice(at, at + query.length)}</mark>
      {text.slice(at + query.length)}
    </>
  );
}

function typing(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName));
}
