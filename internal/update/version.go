// Package update decides whether a newer devsweep exists and replaces the
// running executable with it. It talks to the outside world only through the
// Source, Replacer and Cache ports.
package update

import (
	"fmt"
	"strconv"
	"strings"
)

type semver struct {
	core [3]int
	pre  string
}

func parseVersion(v string) (semver, error) {
	orig := v
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("invalid version %q", orig)
	}
	out := semver{pre: pre}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, fmt.Errorf("invalid version %q", orig)
		}
		out.core[i] = n
	}
	return out, nil
}

// CompareVersions returns -1, 0 or 1 as a is older than, equal to or newer than
// b. Versions are MAJOR.MINOR.PATCH with an optional leading "v", pre-release
// suffix and build metadata. A pre-release is older than its release.
func CompareVersions(a, b string) (int, error) {
	va, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range va.core {
		if va.core[i] != vb.core[i] {
			if va.core[i] < vb.core[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	switch {
	case va.pre == vb.pre:
		return 0, nil
	case va.pre == "":
		return 1, nil
	case vb.pre == "":
		return -1, nil
	case va.pre < vb.pre:
		return -1, nil
	}
	return 1, nil
}
