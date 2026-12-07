import { CopyIcon, MoreHorizontalIcon, TerminalIcon } from "lucide-react";

import { ToolKind, type ToolCall } from "@trizano/proto/node/v1/item";

import { FileLink } from "~/components/panes/files/FileLink";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { useCopyToClipboard } from "~/hooks/useCopyToClipboard";
import { cn } from "~/lib/utils";
import { changesOf } from "~/lib/workLog";

import { useTimelineCtx } from "./context";
import { DiffView } from "./DiffView";
import { tr } from "~/lib/i18n";

const blockClass =
  "overflow-auto whitespace-pre-wrap break-all rounded-lg bg-code px-3 py-2 font-mono text-code-foreground text-xs leading-5";

/** The file a read or edit works on, and the line a read starts at. */
export function toolFileOf(call: ToolCall): { path: string; line?: number } | undefined {
  if (call.kind !== ToolKind.READ && call.kind !== ToolKind.EDIT) return undefined;
  const firstChange = changesOf(call)[0];
  if (firstChange?.path) return { path: firstChange.path };
  const input = call.input ?? {};
  const path = input.file_path ?? input.notebook_path ?? input.path;
  if (typeof path !== "string" || path === "") return undefined;
  return { path, line: typeof input.offset === "number" ? input.offset : undefined };
}

/** One tool call, expanded: the command and its output, the diffs, or input and output. */
export function ToolDetail({ call }: { call: ToolCall }) {
  if (call.kind === ToolKind.EDIT && changesOf(call).length > 0) {
    return (
      <div className="flex max-h-96 flex-col gap-2 overflow-auto py-1">
        {changesOf(call).map((c) => (
          <DiffView key={c.path} change={c} />
        ))}
      </div>
    );
  }
  if (call.detail.case === "shell") {
    return <ShellDetailBlock command={call.detail.value.command} output={call.output} exitCode={call.detail.value.exitCode} />;
  }
  const file = toolFileOf(call);
  return (
    <div className="flex max-h-96 flex-col gap-1.5 overflow-auto py-1 select-text">
      {file && (
        <div className="flex min-w-0 items-baseline gap-2 text-xs">
          <span className="shrink-0 text-muted-foreground">{tr("Files")}</span>
          <FileLink path={file.path} line={file.line} className="font-mono text-subtle" />
        </div>
      )}
      {call.input && Object.keys(call.input).length > 0 && (
        <>
          <span className="text-muted-foreground text-xs">{tr("Input")}</span>
          <pre className={blockClass}>{JSON.stringify(call.input, null, 2)}</pre>
        </>
      )}
      <span className="text-muted-foreground text-xs">{tr("Output")}</span>
      {call.output ? (
        <pre className={cn(blockClass, "max-h-80 text-subtle")}>{call.output}</pre>
      ) : (
        <span className="text-muted-foreground text-xs">{tr("No output")}</span>
      )}
    </div>
  );
}

function ShellDetailBlock({ command, output, exitCode }: { command: string; output: string; exitCode: number | undefined }) {
  const { onRunCommand } = useTimelineCtx();
  const { copyToClipboard } = useCopyToClipboard();
  return (
    <div className="py-1">
      <div className="relative rounded-lg border border-border/60 bg-code font-mono text-code-foreground text-xs leading-5">
        <div className="max-h-80 overflow-auto px-3 py-2.5 pe-9 select-text">
          <pre className="whitespace-pre-wrap break-all">$ {command}</pre>
          {output && <pre className="mt-1.5 whitespace-pre-wrap break-all text-muted-foreground">{output}</pre>}
          {exitCode !== undefined && exitCode !== 0 && (
            <div className="mt-1.5 text-destructive-foreground">exit {exitCode}</div>
          )}
        </div>
        <Menu>
          <MenuTrigger
            aria-label={tr("Command actions")}
            className="absolute top-1.5 right-1.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/70"
          >
            <MoreHorizontalIcon className="size-3.5" />
          </MenuTrigger>
          <MenuPopup align="end">
            <MenuItem onClick={() => copyToClipboard(command)}>
              <CopyIcon />{tr("Copy command")}</MenuItem>
            {output && (
              <MenuItem onClick={() => copyToClipboard(output)}>
                <CopyIcon />{tr("Copy output")}</MenuItem>
            )}
            {onRunCommand && (
              <MenuItem onClick={() => onRunCommand(command)}>
                <TerminalIcon />{tr("Run in terminal")}</MenuItem>
            )}
          </MenuPopup>
        </Menu>
      </div>
    </div>
  );
}
