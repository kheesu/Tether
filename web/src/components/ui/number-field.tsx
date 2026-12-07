"use client";

import { NumberField as NumberFieldPrimitive } from "@base-ui/react/number-field";
import { MinusIcon, PlusIcon } from "lucide-react";

import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

const stepButton =
  "inline-flex size-8 shrink-0 cursor-pointer items-center justify-center text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none disabled:opacity-40 [&_svg]:size-3.5";

/** [−] 14 [+]: a whole number within min..max, reported once typing ends or a step is taken. */
function NumberField({
  value,
  onValueChange,
  min,
  max,
  step = 1,
  className,
  "aria-label": ariaLabel,
}: {
  value: number;
  onValueChange: (value: number) => void;
  min: number;
  max: number;
  step?: number;
  className?: string;
  "aria-label"?: string;
}) {
  return (
    <NumberFieldPrimitive.Root
      value={value}
      min={min}
      max={max}
      step={step}
      onValueCommitted={(next) => {
        if (next !== null && next !== value) onValueChange(next);
      }}
      data-slot="number-field"
    >
      <NumberFieldPrimitive.Group
        className={cn("inline-flex h-8 items-center rounded-lg border border-input bg-background", className)}
      >
        <NumberFieldPrimitive.Decrement className={stepButton} aria-label={tr("Decrease")}>
          <MinusIcon />
        </NumberFieldPrimitive.Decrement>
        <NumberFieldPrimitive.Input
          aria-label={ariaLabel}
          className="h-full w-10 bg-transparent text-center text-sm tabular-nums outline-none"
        />
        <NumberFieldPrimitive.Increment className={stepButton} aria-label={tr("Increase")}>
          <PlusIcon />
        </NumberFieldPrimitive.Increment>
      </NumberFieldPrimitive.Group>
    </NumberFieldPrimitive.Root>
  );
}

export { NumberField };
