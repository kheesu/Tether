// "待办 3/7" / "已完成 7/7" above the composer: latest root-level todo list
// after the last real user message.

import { ListTodoIcon } from "lucide-react";
import { useMemo } from "react";

import type { Item } from "@tether/proto/node/v1/item";

import { TodoList } from "~/components/session/timeline/TodosCard";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { activeTodos } from "~/lib/workLog";

import { pillClass } from "./SubagentsDock";

export function TodosDock({ items }: { items: Item[] | undefined }) {
  const state = useMemo(() => activeTodos(items), [items]);
  if (!state) return null;
  return (
    <Popover>
      <PopoverTrigger className={pillClass}>
        <ListTodoIcon className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="font-medium text-foreground tabular-nums">{state.label}</span>
      </PopoverTrigger>
      <PopoverPopup side="top" align="start" className="w-80 max-w-[calc(100vw-2rem)] [&_[data-slot=popover-viewport]]:p-0">
        <div className="flex items-center gap-1.5 border-divider border-b px-3 py-2 font-medium text-xs tabular-nums">
          <ListTodoIcon className="size-3.5 shrink-0 text-muted-foreground" />
          <span>{state.label}</span>
        </div>
        <TodoList todos={state.todos} className="max-h-64 overflow-y-auto px-3 py-2.5" />
      </PopoverPopup>
    </Popover>
  );
}
