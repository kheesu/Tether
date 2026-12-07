// Package l10n gives the server's text in the language it runs in. The text
// is written in English in the code, as l10n.T("…"); Chinese comes from the
// catalog in zh.go.
//
// The language is TRIZANO_LANG ("en" or "zh"), English by default. Tests run
// in Chinese, the language upstream's tests were written in.
//
// The codemod in internal/l10n/wrap wraps new hard-coded Chinese text (from
// upstream merges) and regenerates zh.go.
package l10n

import (
	"os"
	"strings"
	"testing"
)

// Lang is "en" or "zh".
var Lang = func() string {
	switch v := strings.ToLower(os.Getenv("TRIZANO_LANG")); {
	case strings.HasPrefix(v, "zh"):
		return "zh"
	case v != "":
		return "en"
	case testing.Testing():
		return "zh"
	}
	return "en"
}()

// T returns s in the current language. s may be a format string; T keeps
// its verbs.
func T(s string) string {
	if Lang == "zh" {
		if z, ok := zh[s]; ok {
			return z
		}
	}
	return s
}
