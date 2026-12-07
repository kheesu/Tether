import { Kbd } from "~/components/ui/kbd";
import { BINDINGS, type Binding } from "~/lib/keybindings";

import { SettingsGroup } from "./SettingsSection";
import { tr } from "~/lib/i18n";

const GROUPS: Binding["group"][] = [tr("General"), tr("Sessions"), tr("Pane"), tr("Input box"), tr("Terminal")];
const WHEN: Record<Binding["when"], string> = { always: tr("Anytime"), notTerminal: tr("Outside terminal"), terminal: tr("In terminal") };

/** The shortcut table, read-only. */
export function KeybindingSettings() {
  return (
    <div id="keybindings" className="flex scroll-my-6 flex-col gap-8">
      <p className="px-3 text-muted-foreground text-xs sm:px-4">{tr("The browser keeps Ctrl+N, Ctrl+T, Ctrl+W and, on Mac, ⌘⇧[ and ⌘⇧] for itself, so they aren't used here.")}</p>
      {GROUPS.map((group) => (
        <section key={group}>
          <h2 className="mb-3 px-3 font-semibold text-base sm:px-4">{group}</h2>
          <SettingsGroup>
            {BINDINGS.filter((b) => b.group === group).map((b) => (
              <div
                key={b.command}
                data-keys={b.keys}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-4 border-border/50 border-t px-3 py-2.5 text-sm first:border-t-0 sm:grid-cols-[minmax(0,1fr)_9rem_6rem] sm:px-4"
              >
                <span className="truncate">{b.title}</span>
                <Kbd keys={b.keys} />
                <span className="text-muted-foreground text-xs max-sm:hidden">{WHEN[b.when]}</span>
              </div>
            ))}
          </SettingsGroup>
        </section>
      ))}
    </div>
  );
}
