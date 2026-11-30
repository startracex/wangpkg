package lockfile

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/constants"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/fmtutil"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/osutil"
	"github.com/startracex/wangpkg/pkg/workspace"
)

const (
	LockfileName    = constants.AppName + ".lock"
	LockfileVersion = 0
)

type Package struct {
	Resolutions concurrent.Map[string, Resolution] `json:"resolutions,omitempty"`
	Integrity   manifest.Integrity                 `json:"integrity,omitempty"`
	Bin         map[string]string                  `json:"bin,omitempty"`
	Engines     map[string]string                  `json:"engines,omitempty"`
	OS          []string                           `json:"os,omitempty"`
	CPU         []string                           `json:"cpu,omitempty"`
	Libc        []string                           `json:"libc,omitempty"`
}

func NewPackage(m *manifest.Manifest) *Package {
	return &Package{
		Integrity: m.Dist.Integrity,
		Bin:       m.Bin(),
		Engines:   m.Engines,
		CPU:       m.CPU,
		OS:        m.OS,
		Libc:      m.Libc,
	}
}

// Clone returns a deep copy of the package entry.
func (p *Package) Clone() *Package {
	if p == nil {
		return nil
	}
	clone := &Package{
		Integrity: p.Integrity,
		Bin:       maps.Clone(p.Bin),
		Engines:   maps.Clone(p.Engines),
		OS:        slices.Clone(p.OS),
		CPU:       slices.Clone(p.CPU),
		Libc:      slices.Clone(p.Libc),
	}
	for alias, resolution := range p.Resolutions.Iterator() {
		clone.Resolutions.Set(alias, resolution)
	}
	return clone
}

type Lockfile struct {
	LockfileVersion int                              `json:"lockfileVersion"`
	Workspaces      concurrent.Map[string, *Package] `json:"workspaces"`
	Packages        concurrent.Map[string, *Package] `json:"packages"`
}

func New(w *workspace.Workspace) *Lockfile {
	l := &Lockfile{LockfileVersion: LockfileVersion}
	if w != nil {
		l.BindWorkspace(w)
	}
	return l
}

func (l *Lockfile) BindWorkspace(w *workspace.Workspace) {
	l.Workspaces.Clear()
	for _, pkg := range w.Packages() {
		l.Workspaces.Set(pkg.Rel, &Package{})
	}
}

func Load(w *workspace.Workspace) (*Lockfile, error) {
	path := filepath.Join(w.Root().Dir, LockfileName)
	l, err := ReadLockfile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return New(w), nil
		}
		return nil, err
	}
	if l.LockfileVersion != LockfileVersion {
		return nil, fmt.Errorf("lockfile version mismatch: %d != %d", l.LockfileVersion, LockfileVersion)
	}
	return l, nil
}

func (l *Lockfile) LookupResolvedPackage(p *Package, alias string) (*Package, bool) {
	if p == nil {
		return nil, false
	}
	r, ok := p.Resolutions.Get(alias)
	if !ok {
		return nil, false
	}
	return l.Packages.Get(r.Resolved)
}

func (l *Lockfile) Prune(keys []string, preserve map[string]struct{}) bool {
	if len(keys) == 0 {
		return false
	}

	g := deps.NewGraph[string]()

	for from, pkg := range l.Packages.Iterator() {
		if _, ok := preserve[from]; ok {
			continue
		}

		for _, r := range pkg.Resolutions.Iterator() {
			to := r.Resolved

			if _, ok := preserve[to]; ok {
				continue
			}

			if _, ok := l.Packages.Get(to); !ok {
				continue
			}

			g.AddEdge(from, to)
		}
	}

	deleteKeys := g.Prune(keys, preserve)
	initLen := l.Packages.Len()

	for k := range deleteKeys {
		l.Packages.Delete(k)
	}

	return l.Packages.Len() < initLen
}

func (l *Lockfile) Clone() *Lockfile {
	clone := &Lockfile{LockfileVersion: l.LockfileVersion}
	for key, pkg := range l.Workspaces.Iterator() {
		clone.Workspaces.Set(key, pkg.Clone())
	}
	for key, pkg := range l.Packages.Iterator() {
		clone.Packages.Set(key, pkg.Clone())
	}
	return clone
}

func WriteLockfile(path string, l *Lockfile) error {
	content, err := fmtutil.FormatJSON(path, l, json.Deterministic(true))
	if err != nil {
		return err
	}
	return osutil.WriteFileIfNotEqual(path, content, 0o644)
}

func ReadLockfile(path string) (*Lockfile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	l := new(Lockfile)
	if err = json.UnmarshalRead(file, l); err != nil {
		return nil, err
	}
	return l, nil
}
