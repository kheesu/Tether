# i18n codemods

The fork's text is written in English in the code; Chinese, upstream's
language, comes from catalogs. Upstream merges bring new hard-coded Chinese;
these move it behind the lookup:

| Part | Lookup | Catalog | Codemod |
|---|---|---|---|
| web | `tr("…", …)` / `trx(…)` in `web/src/lib/i18n.ts` | `web/src/locales/zh.ts` | `node scripts/i18n/web.mjs extract\|rewrite` |
| server | `l10n.T("…")` in `server/internal/l10n` | `server/internal/l10n/zh.go` | `go run ./internal/l10n/wrap extract\|rewrite` (from `server/`) |
| Android | `tr("…", …)` in `L10n.kt` | `L10nZh.kt` | `python3 scripts/i18n/kotlin.py extract\|rewrite` |

After a merge: `extract` lists the Chinese text in `<part>.zh.json`; add the
English for the new ones to `<part>.en.json` (Chinese → English; `{0}` and
`%s` must survive); `rewrite` puts the English in the code and adds the
Chinese to the catalog. A line marked `i18n-ignore` is left alone (text that
parses what agents write, for example).

Language: web and Android have a setting (English by default); the server
reads `TRIZANO_LANG` (`en` by default). Tests run in Chinese, the language
upstream's tests check.
