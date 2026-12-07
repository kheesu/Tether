import { SettingInput, SettingNumber, SettingSegmented, SettingSelect, SettingSwitch } from "./controls";
import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function TerminalSettings() {
  return (
    <SettingsSection title={tr("Terminal")}>
      <SettingsRow
        id="terminal-font-size"
        title={tr("Font size")}
        description={tr("Changes apply to all open terminals immediately.")}
        setting="terminalFontSize"
        control={<SettingNumber setting="terminalFontSize" min={10} max={20} />}
      />
      <SettingsRow
        id="terminal-font-family"
        title={tr("Font")}
        description={tr("Name of a monospace font installed on this device; leave empty to use the code font.")}
        setting="terminalFontFamily"
        control={<SettingInput setting="terminalFontFamily" placeholder={tr("Default (code font)")} />}
      />
      <SettingsRow
        id="terminal-cursor-style"
        title={tr("Cursor style")}
        setting="terminalCursorStyle"
        control={
          <SettingSegmented
            setting="terminalCursorStyle"
            options={[
              { value: "block", label: tr("Block") },
              { value: "bar", label: tr("Bar") },
              { value: "underline", label: tr("Underline") },
            ]}
          />
        }
      />
      <SettingsRow
        id="terminal-cursor-blink"
        title={tr("Blinking cursor")}
        setting="terminalCursorBlink"
        control={<SettingSwitch setting="terminalCursorBlink" aria-label={tr("Blinking cursor")} />}
      />
      <SettingsRow
        id="terminal-scrollback"
        title={tr("Scrollback")}
        description={tr("Lines of history each terminal keeps.")}
        setting="terminalScrollback"
        control={
          <SettingSelect
            setting="terminalScrollback"
            options={([1000, 5000, 10000, 50000] as const).map((n) => ({ value: n, label: n.toLocaleString("en-US") }))}
          />
        }
      />
    </SettingsSection>
  );
}
