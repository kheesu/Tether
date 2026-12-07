import { SettingSegmented, SettingSwitch } from "./controls";
import { SettingsRow, SettingsSection } from "./SettingsSection";
import { tr } from "~/lib/i18n";

export function DiffSettings() {
  return (
    <SettingsSection title={tr("Diff")}>
      <SettingsRow
        id="diff-layout"
        title={tr("Layout")}
        description={tr("How the Git pane shows diffs; always unified when the pane is narrower than 768px.")}
        setting="diffLayout"
        control={
          <SettingSegmented
            setting="diffLayout"
            options={[
              { value: "unified", label: tr("Unified") },
              { value: "split", label: tr("Side by side") },
            ]}
          />
        }
      />
      <SettingsRow
        id="diff-word-diff"
        title={tr("Word diff")}
        description={tr("Highlight the exact words added and removed within changed lines.")}
        setting="diffWordDiff"
        control={<SettingSwitch setting="diffWordDiff" aria-label={tr("Word diff")} />}
      />
      <SettingsRow
        id="diff-ignore-whitespace"
        title={tr("Ignore whitespace changes")}
        description={tr("Lines that only changed spaces, indentation or line breaks don't count as changes.")}
        setting="diffIgnoreWhitespace"
        control={<SettingSwitch setting="diffIgnoreWhitespace" aria-label={tr("Ignore whitespace changes")} />}
      />
      <SettingsRow
        id="diff-collapsed"
        title={tr("Collapse files by default")}
        description={tr("Each file in the Git pane starts collapsed, showing only its name and line counts.")}
        setting="diffCollapsed"
        control={<SettingSwitch setting="diffCollapsed" aria-label={tr("Collapse files by default")} />}
      />
    </SettingsSection>
  );
}
