// Package l10n gives the desktop shell's text in the language it runs in,
// the way server/internal/l10n does for the hub and node: English in the
// code, as l10n.T("…"), with Chinese from the catalog in zh.go. The language
// is TETHER_LANG ("en" or "zh"), English by default. Tests run in Chinese.
package l10n

import (
	"os"
	"strings"
	"testing"
)

// Lang is "en" or "zh".
var Lang = func() string {
	switch v := strings.ToLower(os.Getenv("TETHER_LANG")); {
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
		return Chinese(s)
	}
	return s
}

// Chinese returns the Chinese for s, or s when the catalog has none.
func Chinese(s string) string {
	if z, ok := zh[s]; ok {
		return z
	}
	return s
}
