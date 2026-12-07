import { PromptKind, type Item, type Prompt } from "@trizano/proto/node/v1/item";

import { cn } from "~/lib/utils";
import { entryLabel, refused } from "~/lib/workLog";

import { useGatedTool } from "./context";
import { PlanCard } from "./PlanCard";
import { LogRow, RowTime, WorkDetails } from "./WorkLog";
import { tr } from "~/lib/i18n";

/** A prompt someone answered, or the turn canceled: what was decided, and for questions the answers. */
export function AnsweredRow({ item, prompt }: { item: Item; prompt: Prompt }) {
  const label = entryLabel(item, useGatedTool(prompt.toolItem));
  const plan = prompt.kind === PromptKind.PLAN;
  const line = (
    <LogRow
      label={
        <>
          <span className={cn(refused(prompt) ? "text-destructive-foreground" : "text-subtle")}>{label.verb}</span>
          {label.target && <span className="text-muted-foreground"> {label.target}</span>}
        </>
      }
      trailing={<RowTime time={item.createTime} />}
      chevron={plan}
      details={
        plan ? (
          <WorkDetails className="max-h-none">
            <PlanCard text={prompt.body} />
          </WorkDetails>
        ) : undefined
      }
    />
  );
  if (prompt.kind !== PromptKind.QUESTION) return line;
  return (
    <div>
      {line}
      <dl className="flex flex-col gap-1 pb-1 text-xs">
        {prompt.questions.map((q) => (
          <div key={q.question}>
            <dt className="text-muted-foreground">{q.question}</dt>
            <dd className="text-foreground">{q.answer.length > 0 ? q.answer.join(tr(",")) : "—"}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
