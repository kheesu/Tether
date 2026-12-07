// Package version reports and compares build versions. Release versions are
// injected via -ldflags "-X github.com/kheesu/tether/server/internal/version.Version=…".
package version

import (
	"cmp"
	"regexp"
	"strconv"
)

var Version = "0.0.0-dev"

var release = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// IsRelease reports whether v is MAJOR.MINOR.PATCH; anything else is a
// development build.
func IsRelease(v string) bool { return release.MatchString(v) }

// Compare orders two release versions as -1, 0 or 1. Both must satisfy IsRelease.
func Compare(a, b string) int {
	pa, pb := release.FindStringSubmatch(a), release.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}
