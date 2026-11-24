package versioning

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// Bump is a version increment strategy.
type Bump uint8

const (
	BumpNone Bump = iota
	BumpPatch
	BumpMinor
	BumpMajor
	BumpPremajor
	BumpPreminor
	BumpPrepatch
	BumpPrerelease
)

var bumpNames = []string{"none", "patch", "minor", "major", "premajor", "preminor", "prepatch", "prerelease"}

func (b Bump) String() string {
	if int(b) < len(bumpNames) && int(b) >= 0 {
		return bumpNames[b]
	}
	return "invalid"
}

// ParseBump maps a bump name to its Bump, reporting whether it is known.
func ParseBump(s string) (Bump, bool) {
	for i, name := range bumpNames {
		if s == name {
			return Bump(i), true
		}
	}
	if s == "pre" {
		return BumpPrerelease, true
	}
	return 0, false
}

// Next computes the version that follows cur under bump.
// An empty preid produces the default numeric prerelease ("0").
func Next(cur *semver.Version, bump Bump, preid string) (*semver.Version, error) {
	if cur == nil {
		return nil, fmt.Errorf("missing current version")
	}
	if err := validatePreid(preid); err != nil {
		return nil, err
	}

	switch bump {
	case BumpNone:
		return nil, fmt.Errorf("no version bump")
	case BumpPatch:
		return strip(cur.IncPatch()), nil
	case BumpMinor:
		return strip(cur.IncMinor()), nil
	case BumpMajor:
		return strip(cur.IncMajor()), nil
	case BumpPrepatch:
		return prereleaseOf(cur.IncPatch(), preid)
	case BumpPreminor:
		return prereleaseOf(cur.IncMinor(), preid)
	case BumpPremajor:
		return prereleaseOf(cur.IncMajor(), preid)
	case BumpPrerelease:
		if cur.Prerelease() == "" {
			return prereleaseOf(cur.IncPatch(), preid)
		}
		v, err := cur.SetPrerelease(nextPrerelease(cur.Prerelease(), preid))
		if err != nil {
			return nil, fmt.Errorf("set prerelease of %s: %w", cur, err)
		}
		v, err = v.SetMetadata("")
		if err != nil {
			return nil, fmt.Errorf("clear metadata of %s: %w", cur, err)
		}
		return &v, nil
	default:
		return nil, fmt.Errorf("unknown bump %d", bump)
	}
}

// strip drops the build metadata so that bumped versions stay canonical.
func strip(v semver.Version) *semver.Version {
	v, _ = v.SetMetadata("")
	return &v
}

func prereleaseOf(v semver.Version, preid string) (*semver.Version, error) {
	pre := "0"
	if preid != "" {
		pre = preid + ".0"
	}
	next, err := v.SetPrerelease(pre)
	if err != nil {
		return nil, fmt.Errorf("set prerelease of %s: %w", v, err)
	}
	next, err = next.SetMetadata("")
	if err != nil {
		return nil, fmt.Errorf("clear metadata of %s: %w", v, err)
	}
	return &next, nil
}

// nextPrerelease increments the trailing numeric identifier of a prerelease, restarting the sequence when preid names a different channel.
func nextPrerelease(pre, preid string) string {
	if preid != "" && pre != preid && !strings.HasPrefix(pre, preid+".") {
		return preid + ".0"
	}
	parts := strings.Split(pre, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		parts[i] = strconv.Itoa(n + 1)
		return strings.Join(parts, ".")
	}
	return pre + ".0"
}

func validatePreid(preid string) error {
	if preid == "" {
		return nil
	}
	for part := range strings.SplitSeq(preid, ".") {
		if part == "" {
			return fmt.Errorf("invalid prerelease id %q", preid)
		}
		for _, r := range part {
			switch {
			case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
			default:
				return fmt.Errorf("invalid prerelease id %q", preid)
			}
		}
	}
	return nil
}
