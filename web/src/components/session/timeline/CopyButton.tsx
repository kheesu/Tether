import { CheckIcon, CopyIcon } from "lucide-react";

import { Button } from "~/components/ui/button";
import { useCopyToClipboard } from "~/hooks/useCopyToClipboard";
import { tr } from "~/lib/i18n";

export function CopyButton({ text, label = tr("Copy") }: { text: string; label?: string }) {
  const { copyToClipboard, isCopied } = useCopyToClipboard();
  return (
    <Button variant="ghost" size="icon-xs" aria-label={isCopied ? tr("Copied") : label} onClick={() => copyToClipboard(text)}>
      {isCopied ? <CheckIcon className="size-3" /> : <CopyIcon className="size-3" />}
    </Button>
  );
}
