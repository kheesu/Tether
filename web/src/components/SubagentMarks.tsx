import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

/** The dot matrix that turns while a subagent runs. */
export function SubagentSpinner({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 12 12" role="status" aria-label={tr("Subagent running")} className={cn("size-3.5 shrink-0", className)} fill="currentColor">
      {[
        [4, 2.5],
        [8, 2.5],
        [8, 6],
        [8, 9.5],
        [4, 9.5],
        [4, 6],
      ].map(([cx, cy], i) => (
        <circle key={i} cx={cx} cy={cy} r="1.05" className="animate-pulse" style={{ animationDelay: `${i * 200}ms` }} />
      ))}
    </svg>
  );
}

/** The triangle a subagent link shows once the subagent ended. */
export function SubagentDoneMark({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 12 12"
      aria-hidden
      className={cn("size-3 shrink-0", className)}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.25"
      strokeLinejoin="round"
    >
      <path d="M2.25 3.25h7.5L6 9.5Z" />
    </svg>
  );
}
