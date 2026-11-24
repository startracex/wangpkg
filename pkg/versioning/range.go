package versioning

import (
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/startracex/wangpkg/pkg/specifier"
)

// RangeKind classifies a declared dependency value.
type RangeKind uint8

const (
	RangeSemver RangeKind = iota
	RangeWorkspace
	RangeLocal
	RangeRemote
	RangeUnknown
)

// ClassifyRange inspects a declared dependency value.
func ClassifyRange(value string) RangeKind {
	if value == "" {
		// An empty value means "any version", just like "*".
		return RangeSemver
	}

	spec, err := specifier.Parse(value)
	if err != nil {
		return RangeUnknown
	}
	switch s := spec.(type) {
	case *specifier.WorkspaceSpecifier:
		return RangeWorkspace
	case *specifier.FileSpecifier, *specifier.LinkSpecifier:
		return RangeLocal
	case *specifier.GitSpecifier, *specifier.URLSpecifier:
		return RangeRemote
	case *specifier.RegistrySpecifier:
		if s.Name != value {
			return RangeRemote
		}
	}

	if _, err := semver.NewConstraint(value); err != nil {
		// A dist-tag such as "latest", or a value that is not a version range at all.
		return RangeUnknown
	}
	return RangeSemver
}

// SatisfiesRange reports whether version meets the declared semver range.
func SatisfiesRange(value string, version *semver.Version) bool {
	if version == nil {
		return false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return true
	}
	c, err := semver.NewConstraint(value)
	if err != nil {
		return false
	}
	return c.Check(version)
}

// RewriteRange returns the range to write when version no longer satisfies value.
func RewriteRange(value string, version *semver.Version) (string, bool) {
	if version == nil {
		return "", false
	}
	switch {
	case strings.HasPrefix(value, "^"):
		return "^" + version.String(), true
	case strings.HasPrefix(value, "~"):
		return "~" + version.String(), true
	case strings.HasPrefix(value, "="):
		return "=" + version.String(), true
	}
	if _, err := semver.NewVersion(value); err == nil {
		return "^" + version.String(), true
	}
	if _, err := semver.NewConstraint(value); err == nil {
		// Composite ranges are collapsed into a caret range.
		return "^" + version.String(), true
	}
	return "", false
}

// IsSimpleRange reports whether value is exactly one of ^x.y.z, ~x.y.z, =x.y.z or x.y.z.
func IsSimpleRange(value string) bool {
	v := strings.TrimSpace(value)
	for _, prefix := range []string{"^", "~", "="} {
		if after, ok := strings.CutPrefix(v, prefix); ok {
			_, err := semver.NewVersion(after)
			return err == nil
		}
	}
	_, err := semver.NewVersion(v)
	return err == nil
}

// RewriteWorkspaceResolution updates the range of a workspace resolution string such as
// "workspace:@scope/a@^" or "workspace:^" to value, which may be either a plain range or a
// full workspace value. ok is false when resolved is not a workspace specifier.
func RewriteWorkspaceResolution(resolved, value string) (string, bool) {
	newRange := value
	if spec, err := specifier.Parse(value); err == nil {
		if ws, ok := spec.(*specifier.WorkspaceSpecifier); ok {
			newRange = ws.Version
		}
	}

	spec, err := specifier.Parse(resolved)
	if err != nil {
		return "", false
	}
	ws, ok := spec.(*specifier.WorkspaceSpecifier)
	if !ok {
		return "", false
	}
	return ws.WithVersion(newRange).String(), true
}
