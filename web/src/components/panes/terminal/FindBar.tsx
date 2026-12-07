import { ChevronDownIcon, ChevronUpIcon, XIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { PaneButton } from "~/components/panes/PaneFrame";
import type { XtermApi } from "~/components/panes/terminal/XtermView";
import { searchDecorations } from "~/components/panes/terminal/xtermTheme";
import { Input } from "~/components/ui/input";
import { isComposing } from "~/lib/utils";
import { tr } from "~/lib/i18n";

/** Find in a terminal's output, under the header of its pane or page. */
export function FindBar({ api, onClose }: { api: XtermApi; onClose: () => void }) {
  const input = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState({ resultIndex: -1, resultCount: 0 });

  useEffect(() => {
    const sub = api.search.onDidChangeResults(setResults);
    input.current!.focus();
    return () => {
      sub.dispose();
      api.search.clearDecorations();
    };
  }, [api]);

  const find = (backwards: boolean) => {
    if (backwards) api.search.findPrevious(query, { decorations: searchDecorations() });
    else api.search.findNext(query, { decorations: searchDecorations() });
  };
  const close = () => {
    onClose();
    api.focus();
  };

  return (
    <div className="flex h-9 shrink-0 items-center gap-1 border-divider border-b px-2">
      <Input
        ref={input}
        size="sm"
        value={query}
        placeholder={tr("Find in terminal")}
        aria-label={tr("Find in terminal")}
        className="h-7 flex-1"
        onChange={(e) => {
          setQuery(e.target.value);
          if (e.target.value) api.search.findNext(e.target.value, { incremental: true, decorations: searchDecorations() });
          else api.search.clearDecorations();
        }}
        onKeyDown={(e) => {
          if (isComposing(e.nativeEvent)) return;
          if (e.key === "Enter") find(e.shiftKey);
          if (e.key === "Escape") {
            e.preventDefault();
            close();
          }
        }}
      />
      {query && (
        <span className="px-1 text-muted-foreground text-xs tabular-nums">
          {results.resultCount === 0 ? tr("No results") : results.resultIndex < 0 ? results.resultCount : `${results.resultIndex + 1}/${results.resultCount}`}
        </span>
      )}
      <PaneButton icon={ChevronUpIcon} label={tr("Previous")} disabled={!query} onClick={() => find(true)} />
      <PaneButton icon={ChevronDownIcon} label={tr("Next")} disabled={!query} onClick={() => find(false)} />
      <PaneButton icon={XIcon} label={tr("Close find")} onClick={close} />
    </div>
  );
}
