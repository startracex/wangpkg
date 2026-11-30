package versioning

import (
	"fmt"
	"os"

	"github.com/startracex/wangpkg/pkg/fmtutil"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/osutil"
)

// Apply writes the planned versions and dependency ranges to the package manifests.
// Every manifest is formatted first, so a formatting error leaves the tree untouched.
// It returns the paths of the manifests the plan covers.
func (p *Plan) Apply() ([]string, error) {
	type pendingWrite struct {
		path    string
		content []byte
	}

	writes := make([]pendingWrite, 0, len(p.Changes))
	for _, c := range p.Changes {
		if c.VersionChanged() {
			if err := c.SetManifestVersion(); err != nil {
				return nil, err
			}
		}
		for alias, value := range c.RangeUpdates {
			c.SetDependencyVersion(alias, value)
		}
		filePath := c.Pkg.Manifest.FilePath
		content, err := fmtutil.FormatJSON(filePath, c.Pkg.Manifest)
		if err != nil {
			return nil, fmt.Errorf("format %s: %w", filePath, err)
		}
		writes = append(writes, pendingWrite{path: filePath, content: content})
	}

	paths := make([]string, 0, len(writes))
	for _, w := range writes {
		if err := osutil.WriteFileIfNotEqual(w.path, w.content, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", w.path, err)
		}
		paths = append(paths, w.path)
	}
	return paths, nil
}

// SyncLockfile rewrites the workspace resolutions affected by the plan.
// It reports whether the lockfile changed; a missing lockfile is not an error.
func (p *Plan) SyncLockfile(path string) (bool, error) {
	lf, err := lockfile.ReadLockfile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}

	changed := false
	for _, c := range p.Changes {
		lp, ok := lf.Workspaces.Get(c.Pkg.Rel)
		if !ok {
			continue
		}
		for alias, value := range c.RangeUpdates {
			res, ok := lp.Resolutions.Get(alias)
			if !ok {
				continue
			}
			resolved, ok := RewriteWorkspaceResolution(res.Resolved, value)
			if !ok || resolved == res.Resolved {
				continue
			}
			res.Resolved = resolved
			lp.Resolutions.Set(alias, res)
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	if err := lockfile.WriteLockfile(path, lf); err != nil {
		return false, err
	}
	return true, nil
}
