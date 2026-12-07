import { CheckCircle2Icon, ChevronRightIcon, CircleIcon, ListTodoIcon } from "lucide-react";
import { useState } from "react";

import { TodoState, type Todo } from "@trizano/proto/node/v1/item";

import { Spinner } from "~/components/ui/spinner";
import { cn } from "~/lib/utils";

import { useDisclosureHold } from "./useDisclosureHold";
import { tr, trx } from "~/lib/i18n";

export function TodosCard({ todos }: { todos: Todo[] }) {
  const [open, setOpen] = useState(true);
  const hold = useDisclosureHold(() => setOpen((o) => !o));
  const done = todos.filter((t) => t.state === TodoState.COMPLETED).length;
  return (
    <div className="rounded-card border border-border bg-card">
      <button
        type="button"
        aria-expanded={open}
        onClick={hold}
        className="flex w-full cursor-pointer items-center gap-1.5 rounded-card px-3 py-2 text-left text-muted-foreground text-xs transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/70"
      >
        <ListTodoIcon className="size-3.5 shrink-0" />
        <span>{tr("Steps this turn")}</span>
        <span className="tabular-nums">{trx("{0}/{1} done", done, todos.length)}</span>
        <ChevronRightIcon className={cn("ms-auto size-3.5 shrink-0 transition-transform duration-150", open && "rotate-90")} />
      </button>
      {open && <TodoList todos={todos} className="max-h-64 overflow-y-auto border-divider/60 border-t px-3 py-2.5" />}
    </div>
  );
}

export function TodoList({ todos, className }: { todos: Todo[]; className?: string }) {
  return (
    <ul className={cn("flex flex-col gap-1.5", className)}>
      {todos.map((t, i) => (
        <li key={i} className="flex items-start gap-2 text-sm">
          <TodoMark state={t.state} />
          <span className={cn(t.state === TodoState.COMPLETED && "text-muted-foreground line-through")}>{t.text}</span>
        </li>
      ))}
    </ul>
  );
}

function TodoMark({ state }: { state: TodoState }) {
  switch (state) {
    case TodoState.COMPLETED:
      return <CheckCircle2Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />;
    case TodoState.IN_PROGRESS:
      return <Spinner className="mt-0.5 size-3.5 shrink-0 text-foreground" />;
    default:
      return <CircleIcon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />;
  }
}
